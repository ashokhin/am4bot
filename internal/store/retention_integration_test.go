//go:build integration

package store

import (
	"context"
	"testing"
	"time"
)

func TestPruneHistoryDeletesOnlyWhatPolicyAllows(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, "user1", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	exec := func(query string, args ...any) {
		t.Helper()

		if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}

	exec(`INSERT INTO login_attempts (login, success, ip, user_agent, created_at) VALUES
		('old', false, '1.1.1.1', 'ua', now() - interval '100 days'),
		('new', true, '1.1.1.1', 'ua', now() - interval '1 day')`)
	exec(`INSERT INTO login_ban_events (key_type, key, ip, reason, banned_at, unban_at, created_at) VALUES
		('login', 'old', '', 'r', now() - interval '100 days', now() - interval '99 days', now() - interval '100 days'),
		('login', 'old-but-active', '', 'r', now() - interval '100 days', now() + interval '1 day', now() - interval '100 days'),
		('login', 'new', '', 'r', now() - interval '1 day', now() - interval '1 hour', now() - interval '1 day')`)
	exec(`INSERT INTO login_bans (key_type, key, ip, reason, banned_at, unban_at) VALUES
		('login', 'expired', '', 'r', now() - interval '2 hours', now() - interval '1 hour'),
		('login', 'active', '', 'r', now(), now() + interval '1 hour')`)
	exec(`INSERT INTO node_operations (op_type, status, created_at, updated_at) VALUES
		('reconcile', 'succeeded', now() - interval '40 days', now() - interval '40 days'),
		('reconcile', 'failed', now() - interval '40 days', now() - interval '40 days'),
		('reconcile', 'pending', now() - interval '40 days', now() - interval '40 days'),
		('reconcile', 'running', now() - interval '40 days', now() - interval '40 days'),
		('reconcile', 'succeeded', now() - interval '1 day', now() - interval '1 day')`)
	exec(`INSERT INTO sessions (id, user_id, created_at, expires_at) VALUES
		(gen_random_uuid(), $1, now() - interval '2 days', now() - interval '1 day'),
		(gen_random_uuid(), $1, now(), now() + interval '1 day')`, u.ID)

	n, err := s.CreateNode(ctx, NewNodeParams{UserID: u.ID, Name: "node1"})
	if err != nil {
		t.Fatalf("CreateNode() error = %v", err)
	}

	exec(`INSERT INTO node_runs (node_id, started_at, duration_seconds, created_at) VALUES
		($1, now() - interval '40 days', 1, now() - interval '40 days'),
		($1, now(), 1, now())`, n.ID)

	// two of the run that stays, one of them old
	exec(`INSERT INTO node_run_screenshots (run_id, service, image, created_at)
		SELECT max(id), 'hubs', 'x'::bytea, now() - interval '8 days' FROM node_runs
		UNION ALL
		SELECT max(id), 'depart', 'x'::bytea, now() FROM node_runs`)

	policy := RetentionPolicy{
		LoginHistory: 90 * 24 * time.Hour, FinishedOperations: 30 * 24 * time.Hour, Runs: 30 * 24 * time.Hour,
		Screenshots: 7 * 24 * time.Hour,
	}

	res, err := s.PruneHistory(ctx, policy)
	if err != nil {
		t.Fatalf("PruneHistory() error = %v", err)
	}

	want := PruneResult{LoginAttempts: 1, LoginBanEvents: 1, ExpiredLoginBans: 1, FinishedOperations: 2, ExpiredSessions: 1, NodeRuns: 1, Screenshots: 1}
	if res != want {
		t.Fatalf("PruneHistory() = %+v, want %+v", res, want)
	}

	remaining := map[string]int{
		`SELECT count(*) FROM login_attempts`:   1,
		`SELECT count(*) FROM login_ban_events`: 2,
		`SELECT count(*) FROM login_bans`:       1,
		`SELECT count(*) FROM node_operations`:  3,
		`SELECT count(*) FROM sessions`:         1,
		`SELECT count(*) FROM node_runs`:        1,

		`SELECT count(*) FROM node_run_screenshots WHERE service = 'depart'`: 1,
	}
	for query, wantCount := range remaining {
		var n int
		if err := s.db.GetContext(ctx, &n, query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}

		if n != wantCount {
			t.Errorf("%s = %d after pruning, want %d", query, n, wantCount)
		}
	}

	res, err = s.PruneHistory(ctx, policy)
	if err != nil || res.Total() != 0 {
		t.Fatalf("second PruneHistory() = %+v, %v; want nothing left to delete", res, err)
	}
}

func TestPruneHistoryZeroPolicyKeepsHistoryForever(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO login_attempts (login, success, ip, user_agent, created_at)
		VALUES ('ancient', false, '1.1.1.1', 'ua', now() - interval '10 years')`); err != nil {
		t.Fatal(err)
	}

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO node_operations (op_type, status, created_at, updated_at)
		VALUES ('reconcile', 'succeeded', now() - interval '10 years', now() - interval '10 years')`); err != nil {
		t.Fatal(err)
	}

	res, err := s.PruneHistory(ctx, RetentionPolicy{})
	if err != nil || res.LoginAttempts != 0 || res.FinishedOperations != 0 {
		t.Fatalf("PruneHistory(zero policy) = %+v, %v; want no history deleted", res, err)
	}
}
