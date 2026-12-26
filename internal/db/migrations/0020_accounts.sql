-- Avatars, limits, account end dates, email addresses, invite and reset links.
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';
-- Limits (space, largest file, speed, sharing) as JSON; a field left out
-- comes from their groups (limits.go). Groups hold defaults for members.
ALTER TABLE users ADD COLUMN limits TEXT NOT NULL DEFAULT '{}';
ALTER TABLE groups ADD COLUMN limits TEXT NOT NULL DEFAULT '{}';
ALTER TABLE users ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0; -- unix seconds the account stops working; 0 = never
ALTER TABLE users ADD COLUMN avatar INTEGER NOT NULL DEFAULT 0; -- when their picture was set (unix seconds); 0 = none

-- A link that lets someone choose a password: to start using a new account
-- (invite) or to replace a forgotten one (reset). Only the hash is kept.
CREATE TABLE account_links (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('invite', 'reset')),
    token_hash TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    emailed_to TEXT NOT NULL DEFAULT ''
);
CREATE INDEX account_links_user ON account_links(user_id);
