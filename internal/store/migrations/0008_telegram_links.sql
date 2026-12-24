-- The Telegram chat a user asked to get notifications about their nodes in.
-- A row exists only after that user pressed Start in the chat themselves.
CREATE TABLE telegram_links (
    user_id    BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    chat_id    BIGINT NOT NULL,
    language   TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX telegram_links_chat_id ON telegram_links (chat_id);
