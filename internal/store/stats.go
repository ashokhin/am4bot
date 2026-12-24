package store

import (
	"context"
	"errors"
	"fmt"
)

// ControlPlaneStats is a point-in-time summary of the control plane's
// own state, exported as Prometheus gauges by apiserver's /metrics.
type ControlPlaneStats struct {
	// OperationsByStatus counts node_operations rows per status
	// (pending, running, succeeded, failed). Finished ones only cover
	// the retention window, see RetentionPolicy.
	OperationsByStatus map[string]int64
	// OldestPendingOperationSeconds is how long the oldest pending
	// operation has been waiting, or 0 when none is. A value that keeps
	// growing means no orchestrator is draining the queue.
	OldestPendingOperationSeconds float64
	// Users and DisabledUsers count regular (non-admin) accounts.
	Users         int64
	DisabledUsers int64
	// Nodes and EnabledNodes count every user's nodes.
	Nodes        int64
	EnabledNodes int64
	// ActiveLoginBansByKeyType counts bans currently in force, per key
	// type ("ip" or "login").
	ActiveLoginBansByKeyType map[string]int64
	// OrchestratorAgeSeconds is how long ago the orchestrator last said it
	// was alive, nil if it never has.
	OrchestratorAgeSeconds *float64
}

// GetControlPlaneStats reads ControlPlaneStats in a handful of small
// aggregate queries.
func (s *Store) GetControlPlaneStats(ctx context.Context) (*ControlPlaneStats, error) {
	stats := &ControlPlaneStats{
		OperationsByStatus:       map[string]int64{"pending": 0, "running": 0, "succeeded": 0, "failed": 0},
		ActiveLoginBansByKeyType: map[string]int64{"ip": 0, "login": 0},
	}

	var counts []struct {
		Key   string `db:"key"`
		Count int64  `db:"count"`
	}

	if err := s.db.SelectContext(ctx, &counts, `SELECT status AS key, count(*) AS count FROM node_operations GROUP BY status`); err != nil {
		return nil, fmt.Errorf("counting node operations: %w", err)
	}

	for _, c := range counts {
		stats.OperationsByStatus[c.Key] = c.Count
	}

	if err := s.db.GetContext(ctx, &stats.OldestPendingOperationSeconds, `
		SELECT COALESCE(EXTRACT(EPOCH FROM now() - min(created_at)), 0)::float8
		FROM node_operations WHERE status = 'pending'
	`); err != nil {
		return nil, fmt.Errorf("finding oldest pending operation: %w", err)
	}

	if err := s.db.QueryRowxContext(ctx, `
		SELECT count(*), count(*) FILTER (WHERE disabled_at IS NOT NULL)
		FROM users WHERE NOT is_admin
	`).Scan(&stats.Users, &stats.DisabledUsers); err != nil {
		return nil, fmt.Errorf("counting users: %w", err)
	}

	if err := s.db.QueryRowxContext(ctx, `
		SELECT count(*), count(*) FILTER (WHERE enabled) FROM nodes
	`).Scan(&stats.Nodes, &stats.EnabledNodes); err != nil {
		return nil, fmt.Errorf("counting nodes: %w", err)
	}

	counts = nil
	if err := s.db.SelectContext(ctx, &counts, `
		SELECT key_type AS key, count(*) AS count FROM login_bans WHERE unban_at > now() GROUP BY key_type
	`); err != nil {
		return nil, fmt.Errorf("counting active login bans: %w", err)
	}

	for _, c := range counts {
		stats.ActiveLoginBansByKeyType[c.Key] = c.Count
	}

	h, err := s.GetOrchestratorHeartbeat(ctx)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	if h != nil {
		stats.OrchestratorAgeSeconds = &h.AgeSeconds
	}

	return stats, nil
}
