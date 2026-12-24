package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// ErrUpdateRunning is returned by StartUpdate while the previous update of
// all nodes hasn't ended.
var ErrUpdateRunning = errors.New("store: an update of all nodes is already running")

// UpdateOperationPayload is NodeOperation.Payload's shape for OpUpdate: how
// far the update has come and which nodes are left after this one.
type UpdateOperationPayload struct {
	// Position is this node's place among Total, counting from 1.
	Position  int     `json:"position"`
	Total     int     `json:"total"`
	Remaining []int64 `json:"remaining"`
}

// UpdateStatus describes the latest update of all nodes.
type UpdateStatus struct {
	// Status is the current step's: StatusSucceeded only once every node
	// is done.
	Status   string
	Position int
	Total    int
	// NodeID and NodeName are nil if that node has been deleted since.
	NodeID    *int64
	NodeName  *string
	Error     *string
	UpdatedAt time.Time
}

// updateLockID serializes StartUpdate calls, as a Postgres advisory lock.
const updateLockID = 0x616d3475 // "am4u"

// StartUpdate queues updating every enabled node one after another and
// returns how many there are.
func (s *Store) StartUpdate(ctx context.Context) (int, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op if Commit already ran

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, updateLockID); err != nil {
		return 0, fmt.Errorf("locking updates: %w", err)
	}

	var running bool
	if err := tx.GetContext(ctx, &running,
		`SELECT EXISTS(SELECT 1 FROM node_operations WHERE op_type = $1 AND status IN ($2, $3))`,
		OpUpdate, StatusPending, StatusRunning); err != nil {
		return 0, fmt.Errorf("checking for a running update: %w", err)
	}

	if running {
		return 0, ErrUpdateRunning
	}

	var ids []int64
	if err := tx.SelectContext(ctx, &ids, `SELECT id FROM nodes WHERE enabled ORDER BY id`); err != nil {
		return 0, fmt.Errorf("listing enabled nodes: %w", err)
	}

	if err := queueUpdateStep(ctx, tx, UpdateOperationPayload{Total: len(ids), Remaining: ids}); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing: %w", err)
	}

	return len(ids), nil
}

// FinishUpdateStep records that the node operation id was about is updated
// and queues the next one, if any is left.
func (s *Store) FinishUpdateStep(ctx context.Context, id int64, step UpdateOperationPayload) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op if Commit already ran

	res, err := tx.ExecContext(ctx,
		`UPDATE node_operations SET status = $2, error_message = NULL, updated_at = now() WHERE id = $1`, id, StatusSucceeded)
	if err != nil {
		return fmt.Errorf("finishing operation %d: %w", id, err)
	}

	if err := checkRowsAffected(res, "node operation"); err != nil {
		return err
	}

	if err := queueUpdateStep(ctx, tx, step); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing: %w", err)
	}

	return nil
}

// queueUpdateStep queues the first of after's remaining nodes that still
// exists and is still enabled. It does nothing if there is none.
func queueUpdateStep(ctx context.Context, tx *sqlx.Tx, after UpdateOperationPayload) error {
	for i, nodeID := range after.Remaining {
		payload, err := json.Marshal(UpdateOperationPayload{
			Position: after.Position + i + 1, Total: after.Total, Remaining: after.Remaining[i+1:],
		})
		if err != nil {
			return fmt.Errorf("encoding update step: %w", err)
		}

		res, err := tx.ExecContext(ctx, `
			INSERT INTO node_operations (node_id, op_type, payload)
			SELECT id, $2, $3 FROM nodes WHERE id = $1 AND enabled
		`, nodeID, OpUpdate, json.RawMessage(payload))
		if err != nil {
			return fmt.Errorf("enqueueing update of node %d: %w", nodeID, err)
		}

		queued, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("enqueueing update of node %d: %w", nodeID, err)
		}

		if queued > 0 {
			return nil
		}
	}

	return nil
}

// LatestUpdate returns the state of the latest update of all nodes,
// ErrNotFound if there hasn't been one (or it is past the retention).
func (s *Store) LatestUpdate(ctx context.Context) (*UpdateStatus, error) {
	var row struct {
		Status    string          `db:"status"`
		Payload   json.RawMessage `db:"payload"`
		NodeID    *int64          `db:"node_id"`
		NodeName  *string         `db:"name"`
		Error     *string         `db:"error_message"`
		UpdatedAt time.Time       `db:"updated_at"`
	}

	if err := s.db.GetContext(ctx, &row, `
		SELECT o.status, o.payload, o.node_id, n.name, o.error_message, o.updated_at
		FROM node_operations o
		LEFT JOIN nodes n ON n.id = o.node_id
		WHERE o.op_type = $1
		ORDER BY o.id DESC
		LIMIT 1
	`, OpUpdate); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}

		return nil, fmt.Errorf("getting the latest update: %w", err)
	}

	var step UpdateOperationPayload
	if err := json.Unmarshal(row.Payload, &step); err != nil {
		return nil, fmt.Errorf("decoding update step: %w", err)
	}

	return &UpdateStatus{
		Status: row.Status, Position: step.Position, Total: step.Total,
		NodeID: row.NodeID, NodeName: row.NodeName, Error: row.Error, UpdatedAt: row.UpdatedAt,
	}, nil
}
