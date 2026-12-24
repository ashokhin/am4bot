package store

import (
	"context"
	"fmt"
	"time"
)

// RetentionPolicy says how long history rows are kept. A zero duration
// keeps that history forever.
type RetentionPolicy struct {
	// LoginHistory bounds login_attempts and login_ban_events, the
	// admin-facing sign-in history. Ban events whose ban is still in
	// force are kept regardless of age.
	LoginHistory time.Duration
	// FinishedOperations bounds node_operations rows that succeeded or
	// failed. Pending and running operations are never pruned: they are
	// the orchestrator's work queue.
	FinishedOperations time.Duration
	// AuditLog bounds audit_events, the admin-facing trail of every
	// change made through the API.
	AuditLog time.Duration
	// Runs bounds node_runs, each node's run history.
	Runs time.Duration
	// Screenshots bounds node_run_screenshots. A screenshot never outlives
	// its run.
	Screenshots time.Duration
}

// PruneResult counts the rows one PruneHistory call deleted, per table.
type PruneResult struct {
	LoginAttempts      int64
	LoginBanEvents     int64
	ExpiredLoginBans   int64
	FinishedOperations int64
	ExpiredSessions    int64
	AuditEvents        int64
	NodeRuns           int64
	Screenshots        int64
}

// Total is the number of rows deleted across every table.
func (r PruneResult) Total() int64 {
	return r.LoginAttempts + r.LoginBanEvents + r.ExpiredLoginBans + r.FinishedOperations + r.ExpiredSessions + r.AuditEvents + r.NodeRuns + r.Screenshots
}

// PruneHistory deletes history older than policy allows, plus login bans
// and sessions that have already expired (those are dead weight at any
// age: nothing reads an expired ban or session). Without it these tables
// grow with every sign-in and every node change for as long as the
// deployment runs.
func (s *Store) PruneHistory(ctx context.Context, policy RetentionPolicy) (PruneResult, error) {
	var res PruneResult

	if policy.LoginHistory > 0 {
		if err := s.prune(ctx, &res.LoginAttempts, "login attempts",
			`DELETE FROM login_attempts WHERE created_at < now() - make_interval(secs => $1)`,
			policy.LoginHistory.Seconds()); err != nil {
			return res, err
		}

		if err := s.prune(ctx, &res.LoginBanEvents, "login ban events",
			`DELETE FROM login_ban_events WHERE created_at < now() - make_interval(secs => $1) AND unban_at < now()`,
			policy.LoginHistory.Seconds()); err != nil {
			return res, err
		}
	}

	if policy.FinishedOperations > 0 {
		if err := s.prune(ctx, &res.FinishedOperations, "finished node operations",
			`DELETE FROM node_operations WHERE status IN ('succeeded', 'failed') AND updated_at < now() - make_interval(secs => $1)`,
			policy.FinishedOperations.Seconds()); err != nil {
			return res, err
		}
	}

	if policy.AuditLog > 0 {
		if err := s.prune(ctx, &res.AuditEvents, "audit events",
			`DELETE FROM audit_events WHERE created_at < now() - make_interval(secs => $1)`,
			policy.AuditLog.Seconds()); err != nil {
			return res, err
		}
	}

	if policy.Runs > 0 {
		if err := s.prune(ctx, &res.NodeRuns, "node runs",
			`DELETE FROM node_runs WHERE created_at < now() - make_interval(secs => $1)`,
			policy.Runs.Seconds()); err != nil {
			return res, err
		}
	}

	if policy.Screenshots > 0 {
		if err := s.prune(ctx, &res.Screenshots, "screenshots of failures",
			`DELETE FROM node_run_screenshots WHERE created_at < now() - make_interval(secs => $1)`,
			policy.Screenshots.Seconds()); err != nil {
			return res, err
		}
	}

	if err := s.prune(ctx, &res.ExpiredLoginBans, "expired login bans",
		`DELETE FROM login_bans WHERE unban_at < now()`); err != nil {
		return res, err
	}

	if err := s.prune(ctx, &res.ExpiredSessions, "expired sessions",
		`DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return res, err
	}

	return res, nil
}

// prune runs one DELETE and stores how many rows it removed in count.
func (s *Store) prune(ctx context.Context, count *int64, what, query string, args ...any) error {
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("pruning %s: %w", what, err)
	}

	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("counting pruned %s: %w", what, err)
	}

	*count = n

	return nil
}
