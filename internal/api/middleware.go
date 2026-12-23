package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/ashokhin/am4bot/internal/auth"
	"github.com/ashokhin/am4bot/internal/store"
)

type contextKey int

const (
	claimsContextKey contextKey = iota
	sessionContextKey
)

// requireAuth verifies the session cookie and, on success, calls next with
// the request's context carrying the token's claims (claimsFromContext)
// and its server-side session (sessionFromContext). Responds 401 without
// calling next otherwise.
//
// A valid JWT signature isn't enough: the session it names must still
// exist (logout, a password change or reset, and disabling or deleting
// the account all delete sessions) and its account must still be
// enabled. That costs two primary-key lookups per request, which is what
// makes revocation immediate instead of waiting out TokenTTL. The claims'
// IsAdmin is replaced with the account's current value, so a role change
// applies at once too.
//
// An account whose password was set for it (must_change_password) may
// only read its own profile and change that password until it does; see
// allowedWhilePasswordChangeRequired.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			slog.Debug("rejected request: no session cookie", "path", r.URL.Path, "ip", maskIP(s.clientIP(r)), "user_agent", r.UserAgent())
			writeError(w, http.StatusUnauthorized, "not authenticated")

			return
		}

		claims, err := s.tokens.Verify(cookie.Value)
		if err != nil {
			slog.Warn("rejected request: invalid or expired session token", "path", r.URL.Path, "ip", maskIP(s.clientIP(r)), "user_agent", r.UserAgent(), "error", err)
			s.clearSessionCookie(w)
			writeError(w, http.StatusUnauthorized, "not authenticated")

			return
		}

		sess, u, err := s.loadSession(r, claims)

		switch {
		case errors.Is(err, store.ErrNotFound):
			slog.Info("rejected request: session revoked, expired or account gone", "path", r.URL.Path, "user_uuid", claims.UserUUID)
			s.clearSessionCookie(w)
			writeError(w, http.StatusUnauthorized, "not authenticated")

			return
		case err != nil:
			// A genuine DB error, not a "this session is gone" one: fail
			// closed on this request, but keep the cookie, since a
			// transient hiccup says nothing about the session itself.
			slog.Error("checking session", "user_uuid", claims.UserUUID, "error", err)
			writeError(w, http.StatusInternalServerError, "internal server error")

			return
		case u.DisabledAt != nil:
			slog.Warn("force-logging-out a disabled account", "user_uuid", claims.UserUUID)
			s.clearSessionCookie(w)
			writeError(w, http.StatusUnauthorized, "not authenticated")

			return
		case u.MustChangePassword && !allowedWhilePasswordChangeRequired(r):
			writeError(w, http.StatusForbidden, "password change required")

			return
		}

		claims.IsAdmin = u.IsAdmin
		claims.Login = u.Login

		ctx := context.WithValue(r.Context(), claimsContextKey, claims)
		ctx = context.WithValue(ctx, sessionContextKey, sess)
		next(w, r.WithContext(ctx))
	}
}

// loadSession returns the session claims names and its account, or an
// error wrapping store.ErrNotFound when the session doesn't exist, has
// expired, or belongs to a different account than claims say.
func (s *Server) loadSession(r *http.Request, claims *auth.Claims) (*store.Session, *store.User, error) {
	sessionID, err := claims.SessionID()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: session id", store.ErrNotFound)
	}

	sess, err := s.store.GetActiveSession(r.Context(), sessionID)
	if err != nil {
		return nil, nil, err
	}

	u, err := s.store.GetUserByID(r.Context(), sess.UserID)
	if err != nil {
		return nil, nil, err
	}

	if u.UUID != claims.UserUUID {
		return nil, nil, fmt.Errorf("%w: session belongs to another account", store.ErrNotFound)
	}

	return sess, u, nil
}

// allowedWhilePasswordChangeRequired lists the only routes an account
// with must_change_password may use: reading its own profile (the UI
// needs it to know to show the change-password screen) and changing the
// password. Without this the flag would only be enforced by the UI, and
// an admin-issued or bootstrap password would keep working through the
// API forever.
func allowedWhilePasswordChangeRequired(r *http.Request) bool {
	switch r.Pattern {
	case "GET /api/me", "PUT /api/me/password":
		return true
	default:
		return false
	}
}

// requireAdmin is requireAuth plus an is_admin check. Responds 403 (not
// 404) on a non-admin caller - these endpoints' existence isn't a secret,
// only their data is.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		claims := claimsFromContext(r.Context())

		if !claims.IsAdmin {
			writeError(w, http.StatusForbidden, "admin access required")

			return
		}

		next(w, r)
	})
}

// requireNonAdminUser is requireAuth plus a NOT-admin check - the mirror
// of requireAdmin. Admin accounts have no nodes and no VPN region of
// their own (see decision in the project notes: an admin only curates
// the VPN region catalog/provider account and can see every user's
// nodes, never their own) - routes gated by this reject an admin caller
// the same way requireAdmin rejects a non-admin one.
func (s *Server) requireNonAdminUser(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		claims := claimsFromContext(r.Context())

		if claims.IsAdmin {
			writeError(w, http.StatusForbidden, "admin accounts don't have their own nodes or VPN region")

			return
		}

		next(w, r)
	})
}

// sessionFromContext retrieves the session requireAuth stored. Panics
// outside a requireAuth-wrapped handler, like claimsFromContext.
func sessionFromContext(ctx context.Context) *store.Session {
	return ctx.Value(sessionContextKey).(*store.Session)
}

// claimsFromContext retrieves the claims requireAuth stored. Panics if
// called outside a requireAuth-wrapped handler - that's a programming
// error (a route registered without the middleware), not a runtime
// condition to handle gracefully.
func claimsFromContext(ctx context.Context) *auth.Claims {
	return ctx.Value(claimsContextKey).(*auth.Claims)
}

// requireOrchestrator guards a route with the single shared
// ServerOptions.OrchestratorToken instead of a user session or a node's
// own per-node config token - for the one caller that is the
// orchestrator service itself, acting on behalf of the whole system
// rather than one user or one node.
func (s *Server) requireOrchestrator(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		presented, ok := bearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing bearer token")

			return
		}

		if subtle.ConstantTimeCompare([]byte(presented), []byte(s.opts.OrchestratorToken)) != 1 {
			writeError(w, http.StatusUnauthorized, "invalid token")

			return
		}

		next(w, r)
	}
}
