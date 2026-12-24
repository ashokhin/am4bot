package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// maxNodeScreenshots is how many screenshots one node may have, the newest
// ones, so that a node failing at every run can't fill the disk.
const maxNodeScreenshots = 50

// SaveRunScreenshot stores what the game showed when service failed in the run
// of nodeID that began at startedAt. It returns ErrNotFound if there is no such
// run, or service didn't fail in it.
func (s *Store) SaveRunScreenshot(ctx context.Context, nodeID int64, startedAt time.Time, service string, jpeg []byte) error {
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO node_run_screenshots (run_id, service, image)
		SELECT id, $3::text, $4
		FROM node_runs
		WHERE node_id = $1 AND started_at = $2
			AND failures @> jsonb_build_array(jsonb_build_object('service', $3::text))
		ORDER BY id DESC
		LIMIT 1
		ON CONFLICT (run_id, service) DO UPDATE SET image = EXCLUDED.image
	`, nodeID, startedAt, service, jpeg)
	if err != nil {
		return fmt.Errorf("saving a screenshot of node %d: %w", nodeID, err)
	}

	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("counting saved screenshots: %w", err)
	}

	if n == 0 {
		return ErrNotFound
	}

	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM node_run_screenshots
		WHERE (run_id, service) IN (
			SELECT p.run_id, p.service
			FROM node_run_screenshots p
			JOIN node_runs r ON r.id = p.run_id
			WHERE r.node_id = $1
			ORDER BY p.run_id DESC, p.created_at DESC, p.service
			OFFSET $2
		)
	`, nodeID, maxNodeScreenshots); err != nil {
		return fmt.Errorf("deleting old screenshots of node %d: %w", nodeID, err)
	}

	return nil
}

// RunScreenshot returns the JPEG saved for service in the run runID of nodeID,
// or ErrNotFound.
func (s *Store) RunScreenshot(ctx context.Context, nodeID, runID int64, service string) ([]byte, error) {
	var image []byte

	err := s.db.GetContext(ctx, &image, `
		SELECT p.image
		FROM node_run_screenshots p
		JOIN node_runs r ON r.id = p.run_id
		WHERE r.node_id = $1 AND r.id = $2 AND p.service = $3
	`, nodeID, runID, service)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("getting a screenshot of run %d: %w", runID, err)
	}

	return image, nil
}
