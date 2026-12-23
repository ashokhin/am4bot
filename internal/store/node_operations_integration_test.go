//go:build integration

package store

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"
)

func mustCreateNodeForOps(t *testing.T, s *Store) *Node {
	t.Helper()

	ctx := context.Background()

	u, err := s.CreateUser(ctx, "user@example.com", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	n, err := s.CreateNode(ctx, NewNodeParams{
		UserID:       u.ID,
		Name:         "departure",
		GameURL:      "https://www.airlinemanager.com/",
		GameUsername: "player1",
	})
	if err != nil {
		t.Fatalf("CreateNode() error = %v", err)
	}

	return n
}

func TestEnqueueAndClaimOperation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	n := mustCreateNodeForOps(t, s)

	op, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil)
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}
	if op.Status != StatusPending {
		t.Fatalf("EnqueueOperation() status = %q, want %q", op.Status, StatusPending)
	}

	claimed, err := s.ClaimPendingOperations(ctx, 10)
	if err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}
	if len(claimed) != 1 {
		t.Fatalf("ClaimPendingOperations() returned %d ops, want 1", len(claimed))
	}
	if claimed[0].Status != StatusRunning {
		t.Fatalf("claimed operation status = %q, want %q", claimed[0].Status, StatusRunning)
	}

	// a second claim must not see the same (now-running) row again
	claimedAgain, err := s.ClaimPendingOperations(ctx, 10)
	if err != nil {
		t.Fatalf("second ClaimPendingOperations() error = %v", err)
	}
	if len(claimedAgain) != 0 {
		t.Fatalf("second ClaimPendingOperations() returned %d ops, want 0 (already running)", len(claimedAgain))
	}

	if err := s.FinishOperation(ctx, op.ID, true, nil); err != nil {
		t.Fatalf("FinishOperation() error = %v", err)
	}
}

func TestFinishOperationRecordsFailure(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	n := mustCreateNodeForOps(t, s)

	op, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil)
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}

	if _, err := s.ClaimPendingOperations(ctx, 10); err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}

	errMsg := "ansible-playbook exited 1"
	if err := s.FinishOperation(ctx, op.ID, false, &errMsg); err != nil {
		t.Fatalf("FinishOperation() error = %v", err)
	}

	var stored NodeOperation
	if err := s.db.Get(&stored, `SELECT id, node_id, op_type, payload, status, error_message, created_at, updated_at FROM node_operations WHERE id = $1`, op.ID); err != nil {
		t.Fatalf("re-reading operation: %v", err)
	}

	if stored.Status != StatusFailed {
		t.Fatalf("stored status = %q, want %q", stored.Status, StatusFailed)
	}
	if stored.ErrorMessage == nil || *stored.ErrorMessage != errMsg {
		t.Fatalf("stored error_message = %v, want %q", stored.ErrorMessage, errMsg)
	}
}

func TestNodeOperationSurvivesNodeDeletion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	n := mustCreateNodeForOps(t, s)

	op, err := s.EnqueueOperation(ctx, n.ID, OpDelete, []byte(`{"container_name":"ambot-departure"}`))
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}

	// n isn't the default node, so a direct delete (bypassing the HTTP
	// layer's own enqueue-then-delete flow, deliberately, to isolate what
	// this test is checking) is enough here.
	if _, err := s.db.Exec(`DELETE FROM nodes WHERE id = $1`, n.ID); err != nil {
		t.Fatalf("deleting node: %v", err)
	}

	claimed, err := s.ClaimPendingOperations(ctx, 10)
	if err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}
	if len(claimed) != 1 {
		t.Fatalf("ClaimPendingOperations() returned %d ops after node deletion, want 1 (payload-only op must survive)", len(claimed))
	}
	if claimed[0].ID != op.ID {
		t.Fatalf("claimed operation id = %d, want %d", claimed[0].ID, op.ID)
	}
	if claimed[0].NodeID != nil {
		t.Fatalf("claimed operation NodeID = %v, want nil (ON DELETE SET NULL)", claimed[0].NodeID)
	}
	// compare parsed, not raw bytes: JSONB round-trips through Postgres'
	// own canonical text form (e.g. adds a space after ":"), which is a
	// storage-format detail, not a change to the payload's actual content.
	var got, want map[string]any
	if err := json.Unmarshal(claimed[0].Payload, &got); err != nil {
		t.Fatalf("unmarshaling claimed payload: %v", err)
	}
	if err := json.Unmarshal([]byte(`{"container_name":"ambot-departure"}`), &want); err != nil {
		t.Fatalf("unmarshaling expected payload: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("claimed operation Payload = %v, want %v", got, want)
	}
}

func TestClaimPendingOperationsIsConcurrencySafe(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	n := mustCreateNodeForOps(t, s)

	const totalOps = 20
	for range totalOps {
		if _, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil); err != nil {
			t.Fatalf("EnqueueOperation() error = %v", err)
		}
	}

	// Two "orchestrators" racing to claim work concurrently must never
	// see the same row (FOR UPDATE SKIP LOCKED) and must together claim
	// every row exactly once.
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		claimed = map[int64]int{} // op id -> number of times it was claimed
	)

	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()

			ops, err := s.ClaimPendingOperations(ctx, totalOps)
			if err != nil {
				t.Errorf("ClaimPendingOperations() error = %v", err)
				return
			}

			mu.Lock()
			defer mu.Unlock()
			for _, op := range ops {
				claimed[op.ID]++
			}
		}()
	}
	wg.Wait()

	if len(claimed) != totalOps {
		t.Fatalf("claimed %d distinct operations, want %d", len(claimed), totalOps)
	}
	for id, count := range claimed {
		if count != 1 {
			t.Fatalf("operation %d claimed %d times, want exactly 1", id, count)
		}
	}
}

func TestReleaseOperationsMakesThemClaimableAgain(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	n := mustCreateNodeForOps(t, s)

	released, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil)
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}
	finished, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil)
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}

	if _, err := s.ClaimPendingOperations(ctx, 10); err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}
	if err := s.FinishOperation(ctx, finished.ID, true, nil); err != nil {
		t.Fatalf("FinishOperation() error = %v", err)
	}

	// Releasing an already-finished operation must not resurrect it.
	if err := s.ReleaseOperations(ctx, []int64{released.ID, finished.ID}); err != nil {
		t.Fatalf("ReleaseOperations() error = %v", err)
	}

	reclaimed, err := s.ClaimPendingOperations(ctx, 10)
	if err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0].ID != released.ID {
		t.Fatalf("reclaimed = %+v, want only operation %d", reclaimed, released.ID)
	}

	if err := s.ReleaseOperations(ctx, nil); err != nil {
		t.Fatalf("ReleaseOperations(nil) error = %v", err)
	}
}

func TestRequeueStaleOperationsOnlyTouchesOldRunningOnes(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	n := mustCreateNodeForOps(t, s)

	stale, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil)
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}
	fresh, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil)
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}
	oldFailed, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil)
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}

	if _, err := s.ClaimPendingOperations(ctx, 10); err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}
	if err := s.FinishOperation(ctx, oldFailed.ID, false, nil); err != nil {
		t.Fatalf("FinishOperation() error = %v", err)
	}

	// Backdate two rows as if an orchestrator claimed them an hour ago and
	// then died: one still running (orphaned), one that did finish.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE node_operations SET updated_at = now() - interval '1 hour' WHERE id = ANY($1)`,
		[]int64{stale.ID, oldFailed.ID},
	); err != nil {
		t.Fatalf("backdating operations: %v", err)
	}

	requeued, abandoned, err := s.RequeueStaleOperations(ctx, 30*time.Minute)
	if err != nil {
		t.Fatalf("RequeueStaleOperations() error = %v", err)
	}
	if requeued != 1 || abandoned != 0 {
		t.Fatalf("RequeueStaleOperations() = %d requeued, %d abandoned; want 1, 0", requeued, abandoned)
	}

	reclaimed, err := s.ClaimPendingOperations(ctx, 10)
	if err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0].ID != stale.ID {
		t.Fatalf("reclaimed = %+v, want only the stale operation %d (fresh one is %d)", reclaimed, stale.ID, fresh.ID)
	}
}

// An operation whose orchestrator keeps dying on it is failed once it has
// been claimed MaxOperationAttempts times, while claims handed back by a
// graceful shutdown don't count toward that limit.
func TestRequeueStaleOperationsAbandonsRepeatedlyOrphanedOnes(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	n := mustCreateNodeForOps(t, s)

	op, err := s.EnqueueOperation(ctx, n.ID, OpReconcile, nil)
	if err != nil {
		t.Fatalf("EnqueueOperation() error = %v", err)
	}

	orphan := func() {
		t.Helper()

		if _, err := s.ClaimPendingOperations(ctx, 10); err != nil {
			t.Fatalf("ClaimPendingOperations() error = %v", err)
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE node_operations SET updated_at = now() - interval '1 hour' WHERE id = $1`, op.ID,
		); err != nil {
			t.Fatalf("backdating operation: %v", err)
		}
	}

	// A shutdown-interrupted claim, given back: must not count.
	if _, err := s.ClaimPendingOperations(ctx, 10); err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}
	if err := s.ReleaseOperations(ctx, []int64{op.ID}); err != nil {
		t.Fatalf("ReleaseOperations() error = %v", err)
	}

	for attempt := 1; attempt < MaxOperationAttempts; attempt++ {
		orphan()

		requeued, abandoned, err := s.RequeueStaleOperations(ctx, 30*time.Minute)
		if err != nil {
			t.Fatalf("RequeueStaleOperations() error = %v", err)
		}
		if requeued != 1 || abandoned != 0 {
			t.Fatalf("attempt %d: %d requeued, %d abandoned; want 1, 0", attempt, requeued, abandoned)
		}
	}

	orphan()

	requeued, abandoned, err := s.RequeueStaleOperations(ctx, 30*time.Minute)
	if err != nil {
		t.Fatalf("RequeueStaleOperations() error = %v", err)
	}
	if requeued != 0 || abandoned != 1 {
		t.Fatalf("final attempt: %d requeued, %d abandoned; want 0, 1", requeued, abandoned)
	}

	var status string
	var errMsg *string
	if err := s.db.QueryRowContext(ctx,
		`SELECT status, error_message FROM node_operations WHERE id = $1`, op.ID,
	).Scan(&status, &errMsg); err != nil {
		t.Fatalf("reading operation: %v", err)
	}
	if status != StatusFailed || errMsg == nil || *errMsg != abandonedOperationMessage {
		t.Fatalf("abandoned operation = status %q, error %v; want failed with the abandonment message", status, errMsg)
	}
}
