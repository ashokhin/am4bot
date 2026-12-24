package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Session is one signed-in browser: the server-side half of a session
// cookie, whose JWT carries ID as its jti claim. A session exists until
// it expires or is deleted (logout, password change or reset, the account
// being disabled or deleted), and a cookie is only honored while its
// session row exists.
type Session struct {
	ID        uuid.UUID `db:"id"`
	UserID    int64     `db:"user_id"`
	CreatedAt time.Time `db:"created_at"`
	ExpiresAt time.Time `db:"expires_at"`
	// IP and UserAgent are where the session was started from, empty if
	// that wasn't recorded.
	IP        string `db:"ip"`
	UserAgent string `db:"user_agent"`
}

// CreateSession starts a session for userID lasting ttl, from the browser
// ip and userAgent describe. Expired sessions
// are deleted by PruneHistory, not here.
func (s *Store) CreateSession(ctx context.Context, userID int64, ttl time.Duration, ip, userAgent string) (*Session, error) {
	var sess Session

	if err := s.db.GetContext(ctx, &sess, `
		INSERT INTO sessions (id, user_id, expires_at, ip, user_agent)
		VALUES ($1, $2, now() + make_interval(secs => $3), $4, $5)
		RETURNING id, user_id, created_at, expires_at, ip, user_agent
	`, uuid.New(), userID, ttl.Seconds(), ip, userAgent); err != nil {
		return nil, fmt.Errorf("creating session: %w", err)
	}

	return &sess, nil
}

// GetActiveSession returns the unexpired session with this id, or
// ErrNotFound if it doesn't exist (never created, logged out, revoked) or
// has expired.
func (s *Store) GetActiveSession(ctx context.Context, id uuid.UUID) (*Session, error) {
	var sess Session

	if err := s.db.GetContext(ctx, &sess, `
		SELECT id, user_id, created_at, expires_at, ip, user_agent FROM sessions
		WHERE id = $1 AND expires_at > now()
	`, id); err != nil {
		return nil, wrapNotFound(err, "session")
	}

	return &sess, nil
}

// DeleteSession ends one session. Deleting a session that no longer
// exists is not an error: logging out twice is harmless.
func (s *Store) DeleteSession(ctx context.Context, id uuid.UUID) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = $1`, id); err != nil {
		return fmt.Errorf("deleting session: %w", err)
	}

	return nil
}

// ListActiveSessions returns userID's unexpired sessions, newest first.
func (s *Store) ListActiveSessions(ctx context.Context, userID int64) ([]Session, error) {
	var sessions []Session

	if err := s.db.SelectContext(ctx, &sessions, `
		SELECT id, user_id, created_at, expires_at, ip, user_agent FROM sessions
		WHERE user_id = $1 AND expires_at > now()
		ORDER BY created_at DESC, id
	`, userID); err != nil {
		return nil, fmt.Errorf("listing sessions of user %d: %w", userID, err)
	}

	return sessions, nil
}

// DeleteUserSession ends one session of userID's, or returns ErrNotFound if
// they have none with this id.
func (s *Store) DeleteUserSession(ctx context.Context, userID int64, id uuid.UUID) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("deleting session: %w", err)
	}

	return checkRowsAffected(res, "session")
}
