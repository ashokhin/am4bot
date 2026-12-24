//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ashokhin/am4bot/internal/store"
)

func TestUpdateAllNodesGoesOneByOne(t *testing.T) {
	_, admin, st, enc := testServerWithDeps(t)
	ctx := context.Background()

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	start := func(want int) {
		t.Helper()

		if resp, body := admin.do(t, http.MethodPost, "/api/admin/nodes/update-all", nil); resp.StatusCode != want {
			t.Fatalf("update all = %d %v, want %d", resp.StatusCode, body, want)
		}
	}

	status := func(state string, position, total int) map[string]any {
		t.Helper()

		_, body := admin.do(t, http.MethodGet, "/api/admin/nodes/update-all", nil)
		if body["state"] != state || body["position"] != float64(position) || body["total"] != float64(total) {
			t.Fatalf("status = %v, want %s at %d of %d", body, state, position, total)
		}

		return body
	}

	status("none", 0, 0)
	start(http.StatusAccepted) // no nodes: nothing to do, nothing left running
	status("none", 0, 0)

	u, err := st.CreateUser(ctx, "user1", "hash", false)
	if err != nil {
		t.Fatal(err)
	}

	password, err := enc.Encrypt("game")
	if err != nil {
		t.Fatal(err)
	}

	var ids []int64

	for _, name := range []string{"n1", "n2", "n3", "n4"} {
		n, err := st.CreateNode(ctx, store.NewNodeParams{
			UserID: u.ID, Name: name, GameUsername: "p", GamePasswordEnc: password,
			CronSchedules: []string{"0 * * * *"}, Timezone: "UTC", Enabled: name != "n3",
		})
		if err != nil {
			t.Fatal(err)
		}

		ids = append(ids, n.ID)
	}

	next := func(wantNode int64) (int64, store.UpdateOperationPayload) {
		t.Helper()

		ops, err := st.ClaimPendingOperations(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}

		if len(ops) != 1 || ops[0].OpType != store.OpUpdate || *ops[0].NodeID != wantNode {
			t.Fatalf("queue = %+v, want only the update of node %d", ops, wantNode)
		}

		var step store.UpdateOperationPayload
		if err := json.Unmarshal(ops[0].Payload, &step); err != nil {
			t.Fatal(err)
		}

		return ops[0].ID, step
	}

	start(http.StatusAccepted)
	start(http.StatusConflict)

	if body := status("running", 1, 3); body["node_name"] != "n1" {
		t.Errorf("status = %v, want n1 first", body)
	}

	opID, step := next(ids[0])
	if err := st.FinishUpdateStep(ctx, opID, step); err != nil {
		t.Fatal(err)
	}

	status("running", 2, 3)

	// the second one fails: the update ends and the fourth node is left alone
	opID, _ = next(ids[1])
	reason := "container is unhealthy"

	if err := st.FinishOperation(ctx, opID, false, &reason); err != nil {
		t.Fatal(err)
	}

	if body := status("failed", 2, 3); body["error"] != reason || body["node_name"] != "n2" {
		t.Errorf("status = %v, want n2 with the reason", body)
	}

	if ops, err := st.ClaimPendingOperations(ctx, 10); err != nil || len(ops) != 0 {
		t.Fatalf("queue after a failure = %+v, %v; want nothing", ops, err)
	}

	// again, with the last node deleted halfway
	start(http.StatusAccepted)

	opID, step = next(ids[0])

	if err := st.DeleteNode(ctx, u.ID, ids[3]); err != nil {
		t.Fatal(err)
	}

	if err := st.FinishUpdateStep(ctx, opID, step); err != nil {
		t.Fatal(err)
	}

	opID, step = next(ids[1])
	if err := st.FinishUpdateStep(ctx, opID, step); err != nil {
		t.Fatal(err)
	}

	status("done", 2, 3)
}
