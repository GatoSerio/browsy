-- App passwords: per-device passwords for the WebDAV network drive (and,
-- later, the sync apps). Only a SHA-256 of each random password is kept.
CREATE TABLE app_passwords (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    hash       TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL,
    last_used  INTEGER
);
CREATE INDEX app_passwords_user ON app_passwords(user_id);
