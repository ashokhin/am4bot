package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// AuditEvent is one recorded mutating action. See internal/api's audit()
// for what Action and Target hold.
type AuditEvent struct {
	ID         int64     `db:"id" json:"id"`
	CreatedAt  time.Time `db:"created_at" json:"created_at"`
	ActorUUID  uuid.UUID `db:"actor_uuid" json:"actor_uuid"`
	ActorLogin string    `db:"actor_login" json:"actor_login"`
	ActorRole  string    `db:"actor_role" json:"actor_role"`
	Action     string    `db:"action" json:"action"`
	Target     string    `db:"target" json:"target"`
	IP         string    `db:"ip" json:"ip"`
	// TargetLogin is the login of the account Target names, captured
	// when the event was recorded; empty when Target isn't an account.
	TargetLogin string `db:"target_login" json:"target_login"`
	// TargetExists reports whether that account still exists.
	TargetExists bool `db:"target_exists" json:"target_exists"`
}

// RecordAuditEvent appends e. ID and CreatedAt are assigned here. An empty
// TargetLogin is looked up from Target; callers set it themselves only
// when the account is already gone (deleting it is the action).
func (s *Store) RecordAuditEvent(ctx context.Context, e AuditEvent) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_events (actor_uuid, actor_login, actor_role, action, target, ip, target_login)
		VALUES ($1, $2, $3, $4, $5, $6, COALESCE(NULLIF($7, ''), (SELECT login FROM users WHERE uuid::text = $5), ''))
	`, e.ActorUUID, e.ActorLogin, e.ActorRole, e.Action, e.Target, e.IP, e.TargetLogin); err != nil {
		return fmt.Errorf("recording audit event: %w", err)
	}

	return nil
}

// ListAuditEvents returns up to limit events, newest first, older than
// the event with id beforeID (0 starts from the newest). Pass the last
// returned ID as the next beforeID to page further back.
func (s *Store) ListAuditEvents(ctx context.Context, beforeID int64, limit int) ([]AuditEvent, error) {
	events := []AuditEvent{}

	if err := s.db.SelectContext(ctx, &events, `
		SELECT a.id, a.created_at, a.actor_uuid, a.actor_login, a.actor_role, a.action, a.target, a.ip,
		       a.target_login, u.uuid IS NOT NULL AS target_exists
		FROM audit_events a
		LEFT JOIN users u ON u.uuid::text = a.target
		WHERE $1 = 0 OR a.id < $1
		ORDER BY a.id DESC
		LIMIT $2
	`, beforeID, limit); err != nil {
		return nil, fmt.Errorf("listing audit events: %w", err)
	}

	return events, nil
}
