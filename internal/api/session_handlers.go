package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ashokhin/am4bot/internal/store"
)

// maxUserAgentLength bounds the User-Agent kept with a session, in characters.
const maxUserAgentLength = 300

// sessionUserAgent returns the request's User-Agent, made fit for storing.
func sessionUserAgent(r *http.Request) string {
	ua := []rune(strings.ToValidUTF8(r.UserAgent(), "?"))

	return string(ua[:min(len(ua), maxUserAgentLength)])
}

// sessionResponse is one entry of GET /api/me/sessions. ID only names the
// session: signing in with it would take the signed cookie.
type sessionResponse struct {
	ID        uuid.UUID `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"user_agent"`
	// Current marks the session the request itself was made with.
	Current bool `json:"current"`
}

// handleListMySessions returns the browsers the caller is signed in on,
// newest first.
func (s *Server) handleListMySessions(w http.ResponseWriter, r *http.Request) {
	current := sessionFromContext(r.Context())

	sessions, err := s.store.ListActiveSessions(r.Context(), current.UserID)
	if err != nil {
		slog.Error("listing sessions", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to list sessions")

		return
	}

	resp := make([]sessionResponse, len(sessions))
	for i, sess := range sessions {
		resp[i] = sessionResponse{
			ID: sess.ID, CreatedAt: sess.CreatedAt, IP: sess.IP, UserAgent: sess.UserAgent, Current: sess.ID == current.ID,
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

// handleEndMySession signs one of the caller's browsers out.
func (s *Server) handleEndMySession(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid session id")

		return
	}

	if err := s.store.DeleteUserSession(r.Context(), sessionFromContext(r.Context()).UserID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found")

			return
		}

		slog.Error("ending session", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to end the session")

		return
	}

	s.audit(r, "end_session", id.String())
	w.WriteHeader(http.StatusNoContent)
}
