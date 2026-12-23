-- Server-side sessions. Every session cookie's JWT carries its session's
-- id (the jti claim), and every authenticated request looks the session
-- up here: deleting a row is what logs a session out, so logout, a
-- password change or reset, and disabling an account take effect
-- immediately instead of when the JWT expires.
CREATE TABLE sessions (
    id         UUID PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

-- A login ban now blocks one login from one IP (the IP its failures came
-- from) instead of that login from everywhere, so nobody can lock another
-- user out just by knowing their login. ip is '' for IP-wide bans and for
-- login bans created before this migration (those expire within an hour).
ALTER TABLE login_bans ADD COLUMN ip TEXT NOT NULL DEFAULT '';
ALTER TABLE login_bans DROP CONSTRAINT login_bans_pkey;
ALTER TABLE login_bans ADD PRIMARY KEY (key_type, key, ip);

ALTER TABLE login_ban_events ADD COLUMN ip TEXT NOT NULL DEFAULT '';
