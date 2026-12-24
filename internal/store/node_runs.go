package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"

	"github.com/ashokhin/am4bot/internal/runreport"
)

// NodeRun is one finished run of a node, as the node reported it.
type NodeRun struct {
	ID int64 `json:"id"`
	runreport.Report
	// Screenshots lists the failed services a screenshot is kept of.
	Screenshots []string `json:"screenshots,omitempty"`
}

// nodeRunRow is NodeRun as the database holds it.
type nodeRunRow struct {
	ID              int64           `db:"id"`
	StartedAt       time.Time       `db:"started_at"`
	DurationSeconds float64         `db:"duration_seconds"`
	Failures        json.RawMessage `db:"failures"`
	NotRun          json.RawMessage `db:"not_run"`
	Skipped         bool            `db:"skipped"`
	Screenshots     pq.StringArray  `db:"screenshots"`
}

// nodeRun decodes the row.
func (row nodeRunRow) nodeRun() (NodeRun, error) {
	run := NodeRun{ID: row.ID, Report: runreport.Report{
		StartedAt: row.StartedAt, DurationSeconds: row.DurationSeconds, Skipped: row.Skipped,
	}, Screenshots: row.Screenshots}

	if err := json.Unmarshal(row.Failures, &run.Failures); err != nil {
		return NodeRun{}, fmt.Errorf("decoding failures of run %d: %w", row.ID, err)
	}

	if err := json.Unmarshal(row.NotRun, &run.NotRun); err != nil {
		return NodeRun{}, fmt.Errorf("decoding services not run in run %d: %w", row.ID, err)
	}

	return run, nil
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
		SELECT id, started_at, duration_seconds, failures, not_run, skipped,
			ARRAY(SELECT service FROM node_run_screenshots WHERE run_id = node_runs.id ORDER BY service) AS screenshots
		FROM node_runs
		WHERE node_id = $1 AND ($2 = 0 OR id < $2)
		ORDER BY id DESC
		LIMIT $3
	`, nodeID, beforeID, limit); err != nil {
		return nil, fmt.Errorf("listing runs of node %d: %w", nodeID, err)
	}

	runs := make([]NodeRun, len(rows))

	for i, row := range rows {
		run, err := row.nodeRun()
		if err != nil {
			return nil, err
		}

		runs[i] = run
	}

	return runs, nil
}

// LatestNodeRuns returns the newest run of each of the nodes, by node id.
// Skipped ones don't count, and a node without runs is missing.
func (s *Store) LatestNodeRuns(ctx context.Context, nodeIDs []int64) (map[int64]NodeRun, error) {
	var rows []struct {
		NodeID int64 `db:"node_id"`
		nodeRunRow
	}

	if err := s.db.SelectContext(ctx, &rows, `
		SELECT n.id AS node_id, r.*
		FROM unnest($1::bigint[]) AS n(id)
		CROSS JOIN LATERAL (
			SELECT id, started_at, duration_seconds, failures, not_run, skipped
			FROM node_runs
			WHERE node_id = n.id AND NOT skipped
			ORDER BY id DESC
			LIMIT 1
		) r
	`, pq.Array(nodeIDs)); err != nil {
		return nil, fmt.Errorf("listing the latest runs: %w", err)
	}

	runs := make(map[int64]NodeRun, len(rows))

	for _, row := range rows {
		run, err := row.nodeRun()
		if err != nil {
			return nil, err
		}

		runs[row.NodeID] = run
	}

	return runs, nil
}
