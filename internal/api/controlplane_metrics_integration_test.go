//go:build integration

package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// scrapeMetrics fetches /metrics and returns its body.
func scrapeMetrics(t *testing.T, base string) string {
	t.Helper()

	resp, err := http.Get(base + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading /metrics: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", resp.StatusCode)
	}

	return string(body)
}

func TestControlPlaneMetrics(t *testing.T) {
	f := newSecurityFixture(t, func(*ServerOptions) {})

	// newSecurityFixture signed in admin and user1 with passwords (plus
	// one more sign-in each to clear the forced password change). Add a
	// failed attempt and a node change that queues an operation.
	if resp, _ := (&client{base: f.base, jar: map[string]string{}}).do(t, "POST", "/api/auth/login", loginRequest{Login: "user1", Password: "wrong-password"}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong-password login status = %d, want 401", resp.StatusCode)
	}

	if resp, _ := f.admin.do(t, "POST", "/api/admin/users/"+f.userUUID+"/disable", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("disabling user1 status = %d, want 204", resp.StatusCode)
	}

	body := scrapeMetrics(t, f.base)

	if strings.Contains(body, "am4bot_controlplane_orchestrator_last_seen_age_seconds ") {
		t.Error("/metrics has an age for an orchestrator that was never seen")
	}

	for _, v := range []string{"2.13", "2.14"} {
		if err := f.st.RecordOrchestratorHeartbeat(context.Background(), v); err != nil {
			t.Fatal(err)
		}
	}

	body = scrapeMetrics(t, f.base)

	for _, want := range []string{
		`am4bot_controlplane_logins_total{method="password",result="failure"} 1`,
		`am4bot_controlplane_logins_total{method="passkey",result="success"} 0`,
		`am4bot_controlplane_users{state="disabled"} 1`,
		`am4bot_controlplane_users{state="active"} 0`,
		`am4bot_controlplane_active_login_bans{key_type="login"} 0`,
		`am4bot_controlplane_stats_scrape_success 1`,
		`am4bot_controlplane_node_operations{status="failed"} 0`,
		`am4bot_controlplane_oldest_pending_operation_age_seconds `,
		`am4bot_controlplane_orchestrator_last_seen_age_seconds 0.`,
		`go_goroutines `,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics is missing %q", want)
		}
	}

	if !strings.Contains(body, `am4bot_controlplane_logins_total{method="password",result="success"}`) ||
		strings.Contains(body, `am4bot_controlplane_logins_total{method="password",result="success"} 0`) {
		t.Errorf("/metrics has no successful password logins counted")
	}
}
