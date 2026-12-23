package api

import (
	"context"
	"testing"
	"time"
)

// Logins and IPs are attacker-chosen keys, so counters for ones that stop
// failing must eventually be dropped instead of accumulating forever.
func TestLoginGuardForgetsIdleCounters(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	g := NewLoginGuard(nil)
	g.now = func() time.Time { return now }
	ctx := context.Background()

	// Below every ban threshold, so the nil store is never touched.
	g.RecordFailure(ctx, "192.0.2.1", "stale-login")

	now = now.Add(failureCounterTTL / 2)
	g.RecordFailure(ctx, "192.0.2.2", "recent-login")

	now = now.Add(failureCounterTTL/2 + time.Minute)
	g.RecordFailure(ctx, "192.0.2.3", "newest-login")

	if _, ok := g.loginFailures["stale-login"]; ok {
		t.Error("stale login's counter survived past failureCounterTTL")
	}
	if _, ok := g.ipTotalFailures["192.0.2.1"]; ok {
		t.Error("stale IP's counter survived past failureCounterTTL")
	}
	if _, ok := g.ipFailedLogins["192.0.2.1"]; ok {
		t.Error("stale IP's distinct-login set survived past failureCounterTTL")
	}

	for _, login := range []string{"recent-login", "newest-login"} {
		if g.loginFailures[login] != 1 {
			t.Errorf("loginFailures[%q] = %d, want 1 (still inside the TTL)", login, g.loginFailures[login])
		}
	}

	if len(g.loginLastFailure) != len(g.loginFailures) || len(g.ipLastFailure) != len(g.ipTotalFailures) {
		t.Errorf("timestamp maps out of step with counters: %d/%d logins, %d/%d IPs",
			len(g.loginLastFailure), len(g.loginFailures), len(g.ipLastFailure), len(g.ipTotalFailures))
	}
}

func TestLoginGuardRecordSuccessForgetsEverything(t *testing.T) {
	g := NewLoginGuard(nil)
	ctx := context.Background()

	g.RecordFailure(ctx, "192.0.2.1", "user")
	g.RecordSuccess("192.0.2.1", "user")

	if len(g.loginFailures)+len(g.loginLastFailure)+len(g.ipFailedLogins)+len(g.ipTotalFailures)+len(g.ipLastFailure) != 0 {
		t.Fatal("RecordSuccess left counters behind")
	}
}
