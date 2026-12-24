package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ashokhin/am4bot/internal/runreport"
)

// NodeRun is one finished run of a node, as the node reported it.
type NodeRun struct {
	ID int64 `json:"id"`
	runreport.Report
}

// nodeRunRow is NodeRun as the database holds it.
type nodeRunRow struct {
	ID              int64           `db:"id"`
	StartedAt       time.Time       `db:"started_at"`
	DurationSeconds float64         `db:"duration_seconds"`
	Failures        json.RawMessage `db:"failures"`
	NotRun          json.RawMessage `db:"not_run"`
	Skipped         bool            `db:"skipped"`
}

// RecordNodeRun appends report to nodeID's history.
func (s *Store) RecordNodeRun(ctx context.Context, nodeID int64, report runreport.Report) error {
	// never NULL: a nil slice encodes as "null"
	failures, err := json.Marshal(append([]runreport.Failure{}, report.Failures...))
	if err != nil {
		return fmt.Errorf("encoding run failures: %w", err)
	}

	notRun, err := json.Marshal(append([]string{}, report.NotRun...))
	if err != nil {
		return fmt.Errorf("encoding services not run: %w", err)
	}

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO node_runs (node_id, started_at, duration_seconds, failures, not_run, skipped)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, nodeID, report.StartedAt, report.DurationSeconds, json.RawMessage(failures), json.RawMessage(notRun), report.Skipped); err != nil {
		return fmt.Errorf("recording run of node %d: %w", nodeID, err)
	}

	return nil
}

// ListNodeRuns returns up to limit runs of nodeID, newest first, older than
// the run with id beforeID (0 starts from the newest).
func (s *Store) ListNodeRuns(ctx context.Context, nodeID, beforeID int64, limit int) ([]NodeRun, error) {
	var rows []nodeRunRow

	if err := s.db.SelectContext(ctx, &rows, `
		SELECT id, started_at, duration_seconds, failures, not_run, skipped
		FROM node_runs
		WHERE node_id = $1 AND ($2 = 0 OR id < $2)
		ORDER BY id DESC
		LIMIT $3
	`, nodeID, beforeID, limit); err != nil {
		return nil, fmt.Errorf("listing runs of node %d: %w", nodeID, err)
	}

	runs := make([]NodeRun, len(rows))

	for i, row := range rows {
		runs[i] = NodeRun{ID: row.ID, Report: runreport.Report{
			StartedAt: row.StartedAt, DurationSeconds: row.DurationSeconds, Skipped: row.Skipped,
		}}

		if err := json.Unmarshal(row.Failures, &runs[i].Failures); err != nil {
			return nil, fmt.Errorf("decoding failures of run %d: %w", row.ID, err)
		}

		if err := json.Unmarshal(row.NotRun, &runs[i].NotRun); err != nil {
			return nil, fmt.Errorf("decoding services not run in run %d: %w", row.ID, err)
		}
	}

	return runs, nil
}
