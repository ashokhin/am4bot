-- Every finished run a node reported, shown to its owner as the run history.
-- failures is an array of {"service", "error"}, not_run an array of the names
-- of services the run ended without reaching; a run with neither succeeded.
CREATE TABLE node_runs (
    id               BIGSERIAL PRIMARY KEY,
    node_id          BIGINT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    started_at       TIMESTAMPTZ NOT NULL,
    duration_seconds DOUBLE PRECISION NOT NULL,
    failures         JSONB NOT NULL DEFAULT '[]',
    not_run          JSONB NOT NULL DEFAULT '[]',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX node_runs_node_id_id ON node_runs (node_id, id DESC);
CREATE INDEX node_runs_created_at ON node_runs (created_at);
