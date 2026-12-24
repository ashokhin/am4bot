-- The orchestrator's last sign of life. One row: there is one orchestrator.
CREATE TABLE orchestrator_heartbeat (
    only_row BOOLEAN PRIMARY KEY DEFAULT true CHECK (only_row),
    seen_at  TIMESTAMPTZ NOT NULL,
    version  TEXT NOT NULL
);
