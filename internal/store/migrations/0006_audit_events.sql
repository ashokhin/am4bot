-- Every mutating action, as audit() in internal/api logs it, kept in the
-- database too so admins can read the trail in the UI. actor_uuid has no
-- foreign key on purpose: an event must survive its actor's deletion.
CREATE TABLE audit_events (
    id          BIGSERIAL PRIMARY KEY,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_uuid  UUID NOT NULL,
    actor_login TEXT NOT NULL,
    actor_role  TEXT NOT NULL CHECK (actor_role IN ('admin', 'user')),
    action      TEXT NOT NULL,
    target      TEXT NOT NULL,
    -- login of the account target names, captured when the event is
    -- recorded so it stays readable after that account is deleted.
    target_login TEXT NOT NULL DEFAULT '',
    ip          TEXT NOT NULL
);

CREATE INDEX audit_events_created_at ON audit_events (created_at);
