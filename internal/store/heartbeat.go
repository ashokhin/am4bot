package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// OrchestratorHeartbeat is the orchestrator's last sign of life.
type OrchestratorHeartbeat struct {
	SeenAt time.Time `db:"seen_at"`
	// AgeSeconds is how long ago that was, by the database's clock.
	AgeSeconds float64 `db:"age_seconds"`
	// Version is empty for a build that wasn't given one.
	Version string `db:"version"`
}

// RecordOrchestratorHeartbeat notes that the orchestrator is alive now.
func (s *Store) RecordOrchestratorHeartbeat(ctx context.Context, version string) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO orchestrator_heartbeat (seen_at, version) VALUES (now(), $1)
		ON CONFLICT (only_row) DO UPDATE SET seen_at = EXCLUDED.seen_at, version = EXCLUDED.version
	`, version); err != nil {
		return fmt.Errorf("recording orchestrator heartbeat: %w", err)
	}

	return nil
}

// GetOrchestratorHeartbeat returns the last heartbeat, or ErrNotFound if there
// has never been one.
func (s *Store) GetOrchestratorHeartbeat(ctx context.Context) (*OrchestratorHeartbeat, error) {
	var h OrchestratorHeartbeat

	err := s.db.GetContext(ctx, &h, `
		SELECT seen_at, version, GREATEST(EXTRACT(EPOCH FROM now() - seen_at), 0)::float8 AS age_seconds
		FROM orchestrator_heartbeat
	`)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("reading orchestrator heartbeat: %w", err)
	}

	return &h, nil
}
