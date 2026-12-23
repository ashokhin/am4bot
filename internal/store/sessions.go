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
}

// CreateSession starts a session for userID lasting ttl, and deletes
// every already-expired session of any user on the way (cheap with the
// expires_at index, and keeps the table from growing without a separate
// cleanup job).
func (s *Store) CreateSession(ctx context.Context, userID int64, ttl time.Duration) (*Session, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return nil, fmt.Errorf("deleting expired sessions: %w", err)
	}

	var sess Session

	if err := s.db.GetContext(ctx, &sess, `
		INSERT INTO sessions (id, user_id, expires_at)
		VALUES ($1, $2, now() + make_interval(secs => $3))
		RETURNING id, user_id, created_at, expires_at
	`, uuid.New(), userID, ttl.Seconds()); err != nil {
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
		SELECT id, user_id, created_at, expires_at FROM sessions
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
