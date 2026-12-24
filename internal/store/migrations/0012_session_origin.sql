-- Where each session was started from, so its owner can recognize it in the
-- list in Settings. Empty for sessions older than this.
ALTER TABLE sessions ADD COLUMN ip TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN user_agent TEXT NOT NULL DEFAULT '';
