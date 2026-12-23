package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/ashokhin/am4bot/internal/store"
)

// audit logs one mutating action with a consistent field schema --
// actor_role, actor_login, actor_uuid, action, target - so these lines
// are easy to find/filter later in whatever log aggregation (Elasticsearch,
// Loki, ...) this deployment ends up using, regardless of which handler
// wrote them. Called from every handler that actually CHANGES something
// (create/update/delete/disable/reset/...), both admin AND regular-user
// actions alike - not just admin ones, and never from a read-only GET/LIST
// handler (nothing to audit there).
//
// action is a short, fixed, snake_case verb (e.g. "disable_user",
// "create_node") - see each call site for the exact vocabulary in use.
// target identifies WHAT the action was taken on (a uuid, a numeric node
// id as a string, or "" for something that has no id of its own, e.g. the
// one singleton VPN provider account) - NOT who did it, that's
// actor_uuid/actor_login, always the CALLER, even for an admin action on
// someone else's account (the affected account is the target, not a
// second actor).
//
// Always logged at Info, not Debug - an audit trail that only shows up
// with verbose logging enabled defeats the point of having one. Also
// stored in audit_events for the admin's Audit log page; a failure to
// store it is logged but never fails the action itself, which has
// already happened by the time this runs.
func (s *Server) audit(r *http.Request, action, target string) {
	s.auditNamed(r, action, target, "")
}

// auditNamed is audit for an action on an account that no longer exists
// once the action is done (deleting it): targetLogin names the account in
// the stored event, since it can't be looked up from target any more.
func (s *Server) auditNamed(r *http.Request, action, target, targetLogin string) {
	claims := claimsFromContext(r.Context())

	role := "user"
	if claims.IsAdmin {
		role = "admin"
	}

	slog.Info("audit",
		"actor_role", role,
		"actor_login", claims.Login,
		"actor_uuid", claims.UserUUID,
		"action", action,
		"target", target,
	)

	if err := s.store.RecordAuditEvent(r.Context(), store.AuditEvent{
		ActorUUID:   claims.UserUUID,
		ActorLogin:  claims.Login,
		ActorRole:   role,
		Action:      action,
		Target:      target,
		TargetLogin: targetLogin,
		IP:          s.clientIP(r),
	}); err != nil {
		slog.Error("storing audit event", "action", action, "error", err)
	}
}

// Page sizes for GET /api/admin/audit.
const (
	defaultAuditPageSize = 50
	maxAuditPageSize     = 200
)

// auditPage is GET /api/admin/audit's response. NextBefore is the
// "before" value for the next (older) page, 0 when there is none.
type auditPage struct {
	Events     []store.AuditEvent `json:"events"`
	NextBefore int64              `json:"next_before"`
}

// handleListAuditEvents is admin-only: the audit trail, newest first,
// paged with ?before=<id>&limit=<n>.
func (s *Server) handleListAuditEvents(w http.ResponseWriter, r *http.Request) {
	before, limit := int64(0), defaultAuditPageSize

	if v := r.URL.Query().Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "before must be a non-negative event id")

			return
		}

		before = n
	}

	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxAuditPageSize {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", maxAuditPageSize))

			return
		}

		limit = n
	}

	events, err := s.store.ListAuditEvents(r.Context(), before, limit)
	if err != nil {
		slog.Error("listing audit events", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to list audit events")

		return
	}

	page := auditPage{Events: events}
	if len(events) == limit {
		page.NextBefore = events[len(events)-1].ID
	}

	writeJSON(w, http.StatusOK, page)
}
