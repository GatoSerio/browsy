-- Reminders set for later, such as the steps of a bread's schedule, sent
-- through the alert channels (ntfy, Telegram, email) when their time comes.
-- A reminder is deleted once sent.
CREATE TABLE reminders (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    grp        TEXT NOT NULL DEFAULT '', -- set together (one recipe's schedule), replaced together
    at         INTEGER NOT NULL,         -- unix seconds
    title      TEXT NOT NULL,
    body       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX reminders_at ON reminders(at);
CREATE INDEX reminders_user ON reminders(user_id, grp);
