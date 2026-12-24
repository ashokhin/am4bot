-- A run that didn't take place: it was due while the node's previous one was
-- still going on. started_at is when it was due, the other columns are empty.
ALTER TABLE node_runs ADD COLUMN skipped BOOLEAN NOT NULL DEFAULT false;
