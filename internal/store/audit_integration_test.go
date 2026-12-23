//go:build integration

package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAuditEventsArePagedNewestFirstAndPruned(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	target, err := s.CreateUser(ctx, "user1", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	actor := uuid.New()
	for _, action := range []string{"create_user", "disable_user", "enable_user"} {
		if err := s.RecordAuditEvent(ctx, AuditEvent{
			ActorUUID: actor, ActorLogin: "admin", ActorRole: "admin",
			Action: action, Target: target.UUID.String(), IP: "10.0.0.1",
		}); err != nil {
			t.Fatalf("RecordAuditEvent(%s) error = %v", action, err)
		}
	}

	first, err := s.ListAuditEvents(ctx, 0, 2)
	if err != nil {
		t.Fatalf("ListAuditEvents() error = %v", err)
	}

	if len(first) != 2 || first[0].Action != "enable_user" || first[1].Action != "disable_user" {
		t.Fatalf("first page = %+v, want enable_user then disable_user", first)
	}

	if first[0].TargetLogin != "user1" || first[0].ActorLogin != "admin" || first[0].IP != "10.0.0.1" {
		t.Fatalf("first event = %+v, want target_login user1, actor admin, ip 10.0.0.1", first[0])
	}

	if !first[0].TargetExists {
		t.Fatalf("first event = %+v, want target_exists while user1 exists", first[0])
	}

	// The trail stays readable after the account it names is deleted.
	if err := s.DeleteUser(ctx, target.UUID); err != nil {
		t.Fatalf("DeleteUser() error = %v", err)
	}

	afterDelete, err := s.ListAuditEvents(ctx, 0, 1)
	if err != nil || afterDelete[0].TargetLogin != "user1" || afterDelete[0].TargetExists {
		t.Fatalf("after deleting user1 = %+v, %v; want target_login user1, target_exists false", afterDelete, err)
	}

	rest, err := s.ListAuditEvents(ctx, first[1].ID, 2)
	if err != nil || len(rest) != 1 || rest[0].Action != "create_user" {
		t.Fatalf("second page = %+v, %v; want only create_user", rest, err)
	}

	if _, err := s.db.ExecContext(ctx, `UPDATE audit_events SET created_at = now() - interval '400 days' WHERE action = 'create_user'`); err != nil {
		t.Fatal(err)
	}

	res, err := s.PruneHistory(ctx, RetentionPolicy{AuditLog: 365 * 24 * time.Hour})
	if err != nil || res.AuditEvents != 1 {
		t.Fatalf("PruneHistory() = %+v, %v; want 1 audit event pruned", res, err)
	}

	all, err := s.ListAuditEvents(ctx, 0, 10)
	if err != nil || len(all) != 2 {
		t.Fatalf("after pruning = %d events, %v; want 2", len(all), err)
	}
}
