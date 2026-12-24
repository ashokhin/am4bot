//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ashokhin/am4bot/internal/runreport"
	"github.com/ashokhin/am4bot/internal/secrets"
	"github.com/ashokhin/am4bot/internal/store"
)

// postRun reports a run as the node's container does.
func postRun(t *testing.T, baseURL string, nodeID int64, token string, body any) int {
	t.Helper()

	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/internal/nodes/%d/runs", baseURL, nodeID), bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	return resp.StatusCode
}

// mustSignInNewUser creates an ordinary user through admin's session and returns
// a client signed in as them, past the forced password change.
func mustSignInNewUser(t *testing.T, baseURL string, admin *client, login string) *client {
	t.Helper()

	admin.do(t, http.MethodPost, "/api/admin/users", map[string]any{"login": login, "password": "userpass1234"})

	c := &client{base: baseURL, jar: map[string]string{}}
	loginUser(t, c, login, "userpass1234")

	if resp, body := c.do(t, http.MethodPut, "/api/me/password", map[string]any{
		"current_password": "userpass1234", "new_password": "userpass5678",
	}); resp.StatusCode >= 300 {
		t.Fatalf("changing password: %d %v", resp.StatusCode, body)
	}

	return c
}

// mustGiveFirstNodeToken sets the config token of login's first node, as
// provisioning does, and returns the node's id.
func mustGiveFirstNodeToken(t *testing.T, st *store.Store, enc *secrets.Encryptor, login, token string) int64 {
	t.Helper()

	owner, err := st.GetUserByLogin(context.Background(), login)
	if err != nil {
		t.Fatal(err)
	}

	nodes, err := st.ListNodesByUser(context.Background(), owner.ID)
	if err != nil || len(nodes) == 0 {
		t.Fatalf("%s's nodes = %v, %v; want the default ones", login, nodes, err)
	}

	tokenEnc, err := enc.Encrypt(token)
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SetNodeConfigToken(context.Background(), nodes[0].ID, tokenEnc); err != nil {
		t.Fatal(err)
	}

	return nodes[0].ID
}

func TestRunHistory(t *testing.T) {
	srv, admin, st, enc := testServerWithDeps(t)
	node := mustCreateNodeWithToken(t, st, enc, "node-token")

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	// two ordinary users: the node's owner and somebody else
	users := map[string]*client{
		"owner1": mustSignInNewUser(t, srv.URL, admin, "owner1"),
		"other1": mustSignInNewUser(t, srv.URL, admin, "other1"),
	}

	id := mustGiveFirstNodeToken(t, st, enc, "owner1", "owner-node-token")

	start := time.Now().UTC().Truncate(time.Second)
	good := runreport.Report{StartedAt: start, DurationSeconds: 61.5}
	bad := runreport.Report{
		StartedAt: start.Add(time.Minute), DurationSeconds: 180,
		Failures: []runreport.Failure{{Service: "hubs", Error: "timed\nout"}},
		NotRun:   []string{"depart"},
	}

	for _, r := range []runreport.Report{good, bad} {
		if status := postRun(t, srv.URL, id, "owner-node-token", r); status != http.StatusNoContent {
			t.Fatalf("reporting a run = %d, want 204", status)
		}
	}

	if status := postRun(t, srv.URL, id, "node-token", good); status != http.StatusUnauthorized {
		t.Errorf("another node's token = %d, want 401", status)
	}

	if status := postRun(t, srv.URL, node.ID, "owner-node-token", good); status != http.StatusUnauthorized {
		t.Errorf("reporting for another node = %d, want 401", status)
	}

	for name, r := range map[string]runreport.Report{
		"no start":        {DurationSeconds: 1},
		"skipped, ran":    {StartedAt: start, DurationSeconds: 1, Skipped: true},
		"endless run":     {StartedAt: start, DurationSeconds: 1e9},
		"strange service": {StartedAt: start, Failures: []runreport.Failure{{Service: "<b>"}}},
		"strange not run": {StartedAt: start, NotRun: []string{"A B"}},
		"too many":        {StartedAt: start, NotRun: strings.Split(strings.Repeat("a,", 100)+"a", ",")},
	} {
		if status := postRun(t, srv.URL, id, "owner-node-token", r); status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, status)
		}
	}

	path := fmt.Sprintf("/api/nodes/%d/runs", id)

	for name, tt := range map[string]struct {
		c    *client
		path string
	}{
		"owner": {users["owner1"], path},
		"admin": {admin, fmt.Sprintf("/api/admin/nodes/%d/runs", id)},
	} {
		resp, body := tt.c.do(t, http.MethodGet, tt.path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d", name, resp.StatusCode)
		}

		runs := body["runs"].([]any)
		if len(runs) != 2 || body["next_before"] != float64(0) {
			t.Fatalf("%s: page = %v, want both runs and no next page", name, body)
		}

		newest := runs[0].(map[string]any)
		failure := newest["failures"].([]any)[0].(map[string]any)

		if failure["service"] != "hubs" || failure["error"] != "timed out" || newest["not_run"].([]any)[0] != "depart" {
			t.Errorf("%s: newest run = %v", name, newest)
		}

		oldest := runs[1].(map[string]any)
		if len(oldest["failures"].([]any)) != 0 || oldest["duration_seconds"] != 61.5 {
			t.Errorf("%s: oldest run = %v", name, oldest)
		}
	}

	_, page := users["owner1"].do(t, http.MethodGet, path+"?limit=1", nil)
	next := int64(page["next_before"].(float64))

	_, page = users["owner1"].do(t, http.MethodGet, fmt.Sprintf("%s?limit=1&before=%d", path, next), nil)
	if runs := page["runs"].([]any); len(runs) != 1 || runs[0].(map[string]any)["duration_seconds"] != 61.5 {
		t.Errorf("second page = %v, want the older run", page)
	}

	due := start.Add(2 * time.Minute)
	if status := postRun(t, srv.URL, id, "owner-node-token", runreport.Report{StartedAt: due, Skipped: true}); status != http.StatusNoContent {
		t.Fatalf("reporting a skipped run = %d, want 204", status)
	}

	_, page = users["owner1"].do(t, http.MethodGet, path, nil)
	if runs := page["runs"].([]any); len(runs) != 3 || runs[0].(map[string]any)["skipped"] != true || runs[1].(map[string]any)["skipped"] != nil {
		t.Errorf("runs = %v, want only the newest one marked skipped", page)
	}

	// the skipped run says nothing about how the node is doing
	for name, list := range map[string][]map[string]any{
		"owner": users["owner1"].doList(t, http.MethodGet, "/api/nodes"),
		"admin": admin.doList(t, http.MethodGet, "/api/admin/nodes"),
	} {
		seen := 0

		for _, n := range list {
			last, ok := n["last_run"].(map[string]any)
			if !ok {
				continue
			}

			seen++

			ended, err := time.Parse(time.RFC3339, last["ended_at"].(string))
			if err != nil {
				t.Fatal(err)
			}

			if n["id"] != float64(id) || last["ok"] != false || last["failed"].([]any)[0] != "hubs" ||
				!ended.Equal(start.Add(4*time.Minute)) {
				t.Errorf("%s: node %v has last run %v", name, n["id"], last)
			}
		}

		if seen != 1 {
			t.Errorf("%s: %d nodes have a last run, want one", name, seen)
		}
	}

	if resp, _ := users["other1"].do(t, http.MethodGet, path, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("another user's request = %d, want 404", resp.StatusCode)
	}

	if resp, _ := users["other1"].do(t, http.MethodGet, "/api/admin"+strings.TrimPrefix(path, "/api"), nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a user on the admin route = %d, want 403", resp.StatusCode)
	}

	anonymous := &client{base: srv.URL, jar: map[string]string{}}
	if resp, _ := anonymous.do(t, http.MethodGet, path, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session = %d, want 401", resp.StatusCode)
	}
}

func TestRunNow(t *testing.T) {
	srv, admin, st, enc := testServerWithDeps(t)

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	owner := mustSignInNewUser(t, srv.URL, admin, "owner1")
	other := mustSignInNewUser(t, srv.URL, admin, "other1")
	id := mustGiveFirstNodeToken(t, st, enc, "owner1", "node-token")
	path := fmt.Sprintf("/api/nodes/%d", id)

	run := func(c *client, want int) {
		t.Helper()

		if resp, body := c.do(t, http.MethodPost, path+"/runs", nil); resp.StatusCode != want {
			t.Errorf("run now = %d %v, want %d", resp.StatusCode, body, want)
		}
	}

	run(owner, http.StatusConflict) // new nodes are disabled

	if resp, body := owner.do(t, http.MethodPatch, path, map[string]any{
		"game_username": "player1", "game_password": "secret1", "enabled": true,
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("enabling the node: %d %v", resp.StatusCode, body)
	}

	run(other, http.StatusNotFound)
	run(admin, http.StatusForbidden)
	run(&client{base: srv.URL, jar: map[string]string{}}, http.StatusUnauthorized)
	run(owner, http.StatusAccepted)
	run(owner, http.StatusAccepted)

	runs := func() (count int, last int64) {
		t.Helper()

		ops, err := st.ClaimPendingOperations(context.Background(), 100)
		if err != nil {
			t.Fatal(err)
		}

		for _, op := range ops {
			if op.OpType == store.OpRun && op.NodeID != nil && *op.NodeID == id {
				count, last = count+1, op.ID
			}
		}

		return count, last
	}

	count, opID := runs()
	if count != 1 {
		t.Fatalf("%d runs queued after pressing twice, want 1", count)
	}

	if err := st.FinishOperation(context.Background(), opID, true, nil); err != nil {
		t.Fatal(err)
	}

	run(owner, http.StatusAccepted)

	if count, _ := runs(); count != 1 {
		t.Errorf("%d runs queued after the first one finished, want 1", count)
	}
}
