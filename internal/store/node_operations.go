package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// NodeOperation is one queued unit of work for the orchestrator: "make
// this node's containers match its current row" (OpReconcile) or "tear
// down what payload describes, the node row may already be gone"
// (OpDelete). apiserver only ever inserts these; only the orchestrator
// reads and updates them - see migrations/0001_init.sql's
// design notes for why the two never call each other directly.
type NodeOperation struct {
	ID           int64           `db:"id"`
	NodeID       *int64          `db:"node_id"`
	OpType       string          `db:"op_type"`
	Payload      json.RawMessage `db:"payload"`
	Status       string          `db:"status"`
	ErrorMessage *string         `db:"error_message"`
	CreatedAt    time.Time       `db:"created_at"`
	UpdatedAt    time.Time       `db:"updated_at"`
}

const (
	OpReconcile = "reconcile"
	OpDelete    = "delete"
	// OpRun starts a run of an enabled node outside its schedule.
	OpRun = "run"
	// OpUpdate is one node's turn in an update of all nodes, see StartUpdate.
	OpUpdate = "update"
)

const (
	StatusPending   = "pending"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
)

// DeleteOperationPayload is NodeOperation.Payload's shape for OpDelete --
// a snapshot of what the orchestrator needs to tear down a node's
// containers, taken by apiserver's handleDeleteNode before the node row
// itself is deleted (see EnqueueOperation's doc comment on why node_id
// alone can't be relied on afterward).
type DeleteOperationPayload struct {
	ContainerName    string  `json:"container_name"`
	VPNContainerName string  `json:"vpn_container_name"`
	TargetHost       *string `json:"target_host"`
}

// EnqueueOperation inserts a new pending operation. payload should be
// nil for OpReconcile (the orchestrator re-reads the node row itself,
// which still exists) and a snapshot of whatever teardown needs for
// OpDelete (the node row is gone by the time this runs).
func (s *Store) EnqueueOperation(ctx context.Context, nodeID int64, opType string, payload json.RawMessage) (*NodeOperation, error) {
	if payload == nil {
		payload = json.RawMessage(`{}`)
	}

	var op NodeOperation

	err := s.db.GetContext(ctx, &op, `
		INSERT INTO node_operations (node_id, op_type, payload)
		VALUES ($1, $2, $3)
		RETURNING id, node_id, op_type, payload, status, error_message, created_at, updated_at
	`, nodeID, opType, payload)
	if err != nil {
		return nil, fmt.Errorf("enqueueing %s operation for node %d: %w", opType, nodeID, err)
	}

	return &op, nil
}

// EnqueueRun queues an OpRun for nodeID, unless one is already waiting:
// pressing the button twice must not make two runs.
func (s *Store) EnqueueRun(ctx context.Context, nodeID int64) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO node_operations (node_id, op_type)
		SELECT $1, $2
		WHERE NOT EXISTS (
			SELECT 1 FROM node_operations WHERE node_id = $1 AND op_type = $2 AND status IN ($3, $4)
		)
	`, nodeID, OpRun, StatusPending, StatusRunning); err != nil {
		return fmt.Errorf("enqueueing a run of node %d: %w", nodeID, err)
	}

	return nil
}

// ClaimPendingOperations atomically marks up to limit pending operations
// as running and returns them, oldest first. Uses
// "FOR UPDATE SKIP LOCKED" so it's safe to run more than one orchestrator
// process concurrently - each claims a disjoint set of rows instead of
// blocking on or double-processing the same one.
func (s *Store) ClaimPendingOperations(ctx context.Context, limit int) ([]NodeOperation, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op if Commit already ran

	var ops []NodeOperation

	if err := tx.SelectContext(ctx, &ops, `
		SELECT id, node_id, op_type, payload, status, error_message, created_at, updated_at
		FROM node_operations
		WHERE status = $1
		ORDER BY created_at
		LIMIT $2
		FOR UPDATE SKIP LOCKED
	`, StatusPending, limit); err != nil {
		return nil, fmt.Errorf("selecting pending operations: %w", err)
	}

	if len(ops) > 0 {
		ids := make([]int64, len(ops))
		for i, op := range ops {
			ids[i] = op.ID
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE node_operations SET status = $1, attempts = attempts + 1, updated_at = now() WHERE id = ANY($2)`,
			StatusRunning, ids,
		); err != nil {
			return nil, fmt.Errorf("marking operations running: %w", err)
		}

		for i := range ops {
			ops[i].Status = StatusRunning
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing claim: %w", err)
	}

	return ops, nil
}

// FinishOperation records the outcome of a claimed operation. errMsg
// should be nil on success; on failure it's a short, safe-to-store
// description - never raw command output, which could contain the
// decrypted secrets the orchestrator handled transiently while running
// this operation.
func (s *Store) FinishOperation(ctx context.Context, id int64, succeeded bool, errMsg *string) error {
	status := StatusSucceeded
	if !succeeded {
		status = StatusFailed
	}

	res, err := s.db.ExecContext(ctx,
		`UPDATE node_operations SET status = $2, error_message = $3, updated_at = now() WHERE id = $1`,
		id, status, errMsg,
	)
	if err != nil {
		return fmt.Errorf("finishing operation %d: %w", id, err)
	}

	return checkRowsAffected(res, "node operation")
}

// ReleaseOperations puts claimed operations back to pending so the next
// ClaimPendingOperations call (by this or any other orchestrator process)
// picks them up again. For operations an orchestrator claimed but was
// interrupted before finishing, e.g. by a shutdown signal: they never
// failed, so recording them as failed would silently drop the change
// they carry. The claim is given back too, so the interruption doesn't
// count toward MaxOperationAttempts. Only rows still marked running are
// touched, so releasing an operation that has already finished is a
// no-op.
func (s *Store) ReleaseOperations(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}

	if _, err := s.db.ExecContext(ctx,
		`UPDATE node_operations SET status = $1, attempts = GREATEST(attempts - 1, 0), updated_at = now()
		 WHERE id = ANY($2) AND status = $3`,
		StatusPending, ids, StatusRunning,
	); err != nil {
		return fmt.Errorf("releasing operations %v: %w", ids, err)
	}

	return nil
}

// MaxOperationAttempts is how many times an operation may be claimed
// before RequeueStaleOperations gives up on it. Each orphaned claim means
// an orchestrator process died mid-operation; three in a row points at
// the operation itself, not bad luck.
const MaxOperationAttempts = 3

// abandonedOperationMessage is the error_message RequeueStaleOperations
// records on an operation it gives up on.
var abandonedOperationMessage = fmt.Sprintf(
	"abandoned: the orchestrator processing it stopped without finishing %d times in a row", MaxOperationAttempts)

// RequeueStaleOperations recovers operations orphaned by an orchestrator
// process that died without a chance to finish or release them (a crash,
// SIGKILL, host reboot): every operation running for longer than
// olderThan goes back to pending, or is marked failed if it has already
// been claimed MaxOperationAttempts times. It returns how many it
// requeued and how many it failed. olderThan must comfortably exceed the
// longest time a healthy orchestrator can spend on one operation, or a
// slow but live operation would be handed to a second process while the
// first is still on it.
func (s *Store) RequeueStaleOperations(ctx context.Context, olderThan time.Duration) (requeued, abandoned int64, err error) {
	var counts struct {
		Requeued  int64 `db:"requeued"`
		Abandoned int64 `db:"abandoned"`
	}

	if err := s.db.GetContext(ctx, &counts, `
		WITH stale AS (
			UPDATE node_operations
			SET status        = CASE WHEN attempts >= $4 THEN $5 ELSE $1 END,
			    error_message = CASE WHEN attempts >= $4 THEN $6 ELSE error_message END,
			    updated_at    = now()
			WHERE status = $2 AND updated_at < now() - make_interval(secs => $3)
			RETURNING status
		)
		SELECT count(*) FILTER (WHERE status = $1) AS requeued,
		       count(*) FILTER (WHERE status = $5) AS abandoned
		FROM stale
	`, StatusPending, StatusRunning, olderThan.Seconds(), MaxOperationAttempts, StatusFailed, abandonedOperationMessage); err != nil {
		return 0, 0, fmt.Errorf("requeueing stale operations: %w", err)
	}

	return counts.Requeued, counts.Abandoned, nil
}
