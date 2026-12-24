//go:build integration

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSessionLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, "user1", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	sess, err := s.CreateSession(ctx, u.ID, time.Hour, "192.0.2.1", "browser")
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	got, err := s.GetActiveSession(ctx, sess.ID)
	if err != nil || got.UserID != u.ID {
		t.Fatalf("GetActiveSession() = %+v, %v; want user %d's session", got, err, u.ID)
	}

	if err := s.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatalf("DeleteSession() error = %v", err)
	}
	if err := s.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatalf("second DeleteSession() error = %v, want nil (idempotent)", err)
	}

	if _, err := s.GetActiveSession(ctx, sess.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetActiveSession() after delete error = %v, want ErrNotFound", err)
	}
}

func TestExpiredSessionsAreInactiveAndPruned(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, "user1", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	old, err := s.CreateSession(ctx, u.ID, time.Hour, "192.0.2.1", "browser")
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}

	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET expires_at = now() - interval '1 second' WHERE id = $1`, old.ID); err != nil {
		t.Fatalf("expiring session: %v", err)
	}

	if _, err := s.GetActiveSession(ctx, old.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetActiveSession() of an expired session error = %v, want ErrNotFound", err)
	}

	if _, err := s.PruneHistory(ctx, RetentionPolicy{}); err != nil {
		t.Fatalf("PruneHistory() error = %v", err)
	}

	var left int
	if err := s.db.GetContext(ctx, &left, `SELECT count(*) FROM sessions WHERE id = $1`, old.ID); err != nil {
		t.Fatalf("counting sessions: %v", err)
	}
	if left != 0 {
		t.Fatal("expired session row still present after PruneHistory")
	}
}

func TestPasswordChangeAndDisableRevokeSessions(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, "user1", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	other, err := s.CreateUser(ctx, "user2", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	newSession := func(userID int64) uuid.UUID {
		t.Helper()

		sess, err := s.CreateSession(ctx, userID, time.Hour, "192.0.2.1", "browser")
		if err != nil {
			t.Fatalf("CreateSession() error = %v", err)
		}

		return sess.ID
	}

	kept, dropped, bystander := newSession(u.ID), newSession(u.ID), newSession(other.ID)

	if err := s.SetUserPasswordHash(ctx, u.UUID, "new-hash", false, kept); err != nil {
		t.Fatalf("SetUserPasswordHash() error = %v", err)
	}

	active := func(id uuid.UUID) bool {
		_, err := s.GetActiveSession(ctx, id)
		return err == nil
	}

	if !active(kept) || active(dropped) || !active(bystander) {
		t.Fatalf("after password change: kept=%v dropped=%v bystander=%v; want true false true",
			active(kept), active(dropped), active(bystander))
	}

	if err := s.SetUserDisabled(ctx, u.UUID, true); err != nil {
		t.Fatalf("SetUserDisabled() error = %v", err)
	}

	if active(kept) || !active(bystander) {
		t.Fatalf("after disable: kept=%v bystander=%v; want false true", active(kept), active(bystander))
	}

	if err := s.SetUserDisabled(ctx, uuid.New(), true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetUserDisabled() of an unknown user error = %v, want ErrNotFound", err)
	}
	if err := s.SetUserPasswordHash(ctx, uuid.New(), "h", false, uuid.Nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetUserPasswordHash() of an unknown user error = %v, want ErrNotFound", err)
	}
}
