//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/secrets"
	"github.com/ashokhin/am4bot/internal/store"
)

// mustCreateNodeWithToken creates a user + node directly through the store
// (bypassing HTTP, since this test is about the internal endpoint, not the
// public API) and mints a config token for it the way the orchestrator
// eventually will: generate a random value, encrypt it, store it, hand
// back the plaintext for the test to present as a bearer token.
func mustCreateNodeWithToken(t *testing.T, st *store.Store, enc *secrets.Encryptor, plainToken string) *store.Node {
	t.Helper()

	ctx := context.Background()

	u, err := st.CreateUser(ctx, "user@example.com", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	gamePasswordEnc, err := enc.Encrypt("gamepass1")
	if err != nil {
		t.Fatalf("Encrypt(game password) error = %v", err)
	}

	n, err := st.CreateNode(ctx, store.NewNodeParams{
		UserID:          u.ID,
		Name:            "departure",
		GameURL:         "https://www.airlinemanager.com/",
		GameUsername:    "player1",
		GamePasswordEnc: gamePasswordEnc,
		Services:        []string{"buy_fuel", "marketing", "depart"},
		CronSchedules:   []string{"0 8 * * 1-5"},
	})
	if err != nil {
		t.Fatalf("CreateNode() error = %v", err)
	}

	tokenEnc, err := enc.Encrypt(plainToken)
	if err != nil {
		t.Fatalf("Encrypt(token) error = %v", err)
	}

	if err := st.SetNodeConfigToken(ctx, n.ID, tokenEnc); err != nil {
		t.Fatalf("SetNodeConfigToken() error = %v", err)
	}

	n.ConfigTokenEnc = &tokenEnc

	return n
}

func getInternalConfigByID(t *testing.T, baseURL string, nodeID int64, token string) *http.Response {
	t.Helper()

	req, err := http.NewRequest("GET", baseURL+"/internal/nodes/"+strconv.FormatInt(nodeID, 10)+"/config", nil)
	if err != nil {
		t.Fatalf("building request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /internal/nodes/%d/config: %v", nodeID, err)
	}

	return resp
}

func TestInternalConfigEndpointReturnsUsableConfig(t *testing.T) {
	srv, _, st, enc := testServerWithDeps(t)

	n := mustCreateNodeWithToken(t, st, enc, "node-secret-token")

	resp := getInternalConfigByID(t, srv.URL, n.ID, "node-secret-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var cfg config.Config
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		t.Fatalf("decoding config: %v", err)
	}

	if cfg.User != "player1" {
		t.Fatalf("User = %q, want player1", cfg.User)
	}
	if cfg.Password != "gamepass1" {
		t.Fatalf("Password = %q, want the decrypted game password", cfg.Password)
	}
	if len(cfg.Services) != 3 || cfg.Services[0] != "buy_fuel" || cfg.Services[2] != "depart" {
		t.Fatalf("Services = %v, want order preserved [buy_fuel marketing depart]", cfg.Services)
	}
	// a field never set on the node, must come from config's own defaults
	if cfg.TimeoutSeconds != 180 {
		t.Fatalf("TimeoutSeconds = %d, want the package default 180", cfg.TimeoutSeconds)
	}
}

func TestInternalConfigEndpointRejectsWrongToken(t *testing.T) {
	srv, _, st, enc := testServerWithDeps(t)

	n := mustCreateNodeWithToken(t, st, enc, "node-secret-token")

	resp := getInternalConfigByID(t, srv.URL, n.ID, "wrong-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestInternalConfigEndpointRejectsMissingToken(t *testing.T) {
	srv, _, st, enc := testServerWithDeps(t)

	n := mustCreateNodeWithToken(t, st, enc, "node-secret-token")

	resp := getInternalConfigByID(t, srv.URL, n.ID, "")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestInternalConfigEndpointRejectsNodeWithNoToken(t *testing.T) {
	srv, _, st, _ := testServerWithDeps(t)

	ctx := context.Background()
	u, err := st.CreateUser(ctx, "user@example.com", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	n, err := st.CreateNode(ctx, store.NewNodeParams{
		UserID:       u.ID,
		Name:         "departure",
		GameURL:      "https://www.airlinemanager.com/",
		GameUsername: "player1",
	})
	if err != nil {
		t.Fatalf("CreateNode() error = %v", err)
	}

	// no SetNodeConfigToken call: ConfigTokenEnc stays nil, as if the
	// orchestrator has never provisioned this node yet.
	resp := getInternalConfigByID(t, srv.URL, n.ID, "anything")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

// Rows written before validateExtraConfig rejected reserved keys may still
// carry them; the node's own columns and the fixed metrics address must
// win over whatever such a row's extra_config says.
func TestInternalConfigColumnsOverrideExtraConfig(t *testing.T) {
	srv, _, st, enc := testServerWithDeps(t)

	n := mustCreateNodeWithToken(t, st, enc, "node-secret-token")

	legacy := json.RawMessage(`{"username":"someone-else","URL":"https://attacker.example/","cron_schedules":["bogus"],"prometheus_address":":1","fuel_critical_percent":7}`)
	if _, err := st.UpdateNode(context.Background(), n.UserID, n.ID, store.UpdateNodeParams{ExtraConfig: &legacy}); err != nil {
		t.Fatalf("UpdateNode() error = %v", err)
	}

	resp := getInternalConfigByID(t, srv.URL, n.ID, "node-secret-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var cfg config.Config
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		t.Fatalf("decoding config: %v", err)
	}

	if cfg.User != "player1" || cfg.Url != "https://www.airlinemanager.com/" {
		t.Fatalf("User/Url = %q/%q, want the node's own columns", cfg.User, cfg.Url)
	}
	if len(cfg.CronSchedules) != 1 || cfg.CronSchedules[0] != "0 8 * * 1-5" {
		t.Fatalf("CronSchedules = %v, want the node's own column", cfg.CronSchedules)
	}
	if cfg.PrometheusAddress != nodeMetricsAddress {
		t.Fatalf("PrometheusAddress = %q, want %q", cfg.PrometheusAddress, nodeMetricsAddress)
	}
	// Non-reserved tuning keys still apply.
	if cfg.FuelCriticalPercent != 7 {
		t.Fatalf("FuelCriticalPercent = %v, want 7 from extra_config", cfg.FuelCriticalPercent)
	}
}

func TestNodeVersionIsShownToTheAdmin(t *testing.T) {
	srv, admin, st, enc := testServerWithDeps(t)
	n := mustCreateNodeWithToken(t, st, enc, "node-secret-token")

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	path := "/api/admin/nodes/" + strconv.FormatInt(n.ID, 10)

	for _, tt := range []struct {
		userAgent string
		want      any
	}{
		{"Go-http-client/1.1", nil},
		{"ambot/2.14", "2.14"},
		{"ambot/2.15-3-gabc", "2.15-3-gabc"},
		{"ambot/<script>", nil},
	} {
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/internal/nodes/"+strconv.FormatInt(n.ID, 10)+"/config", nil)
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer node-secret-token")
		req.Header.Set("User-Agent", tt.userAgent)

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: config = %d, want 200", tt.userAgent, resp.StatusCode)
		}

		if _, body := admin.do(t, http.MethodGet, path, nil); body["ambot_version"] != tt.want {
			t.Errorf("%s: ambot_version = %v, want %v", tt.userAgent, body["ambot_version"], tt.want)
		}
	}

	if resp, body := admin.do(t, http.MethodGet, "/api/admin/version", nil); resp.StatusCode != http.StatusOK || body["version"] == nil || body["orchestrator"] != nil {
		t.Errorf("version = %d %v, want no orchestrator yet", resp.StatusCode, body)
	}

	if err := st.RecordOrchestratorHeartbeat(context.Background(), "2.14"); err != nil {
		t.Fatal(err)
	}

	_, body := admin.do(t, http.MethodGet, "/api/admin/version", nil)
	if o, ok := body["orchestrator"].(map[string]any); !ok || o["version"] != "2.14" || o["online"] != true {
		t.Errorf("orchestrator = %v, want 2.14 online", body["orchestrator"])
	}
}
