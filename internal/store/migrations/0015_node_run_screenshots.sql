-- What the game showed when a service failed: at most one JPEG per failed
-- service of a run. Kept for a shorter time than the run itself.
CREATE TABLE node_run_screenshots (
    run_id     BIGINT NOT NULL REFERENCES node_runs(id) ON DELETE CASCADE,
    service    TEXT NOT NULL,
    image      BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (run_id, service)
);

CREATE INDEX node_run_screenshots_created_at_idx ON node_run_screenshots (created_at);
