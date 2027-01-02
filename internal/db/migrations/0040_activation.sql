-- The first login, and a lost phone: an account is made ready with a link that
-- works once (internal/api/activation.go). 'enroll' is such a link for an
-- account already in use: it sets a new password and a new second factor.
CREATE TABLE account_links_new (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('invite', 'reset', 'enroll')),
    token_hash TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    emailed_to TEXT NOT NULL DEFAULT ''
);
INSERT INTO account_links_new(id, user_id, kind, token_hash, created_at, expires_at, created_by, emailed_to)
    SELECT id, user_id, kind, token_hash, created_at, expires_at, created_by, emailed_to FROM account_links;
DROP TABLE account_links;
ALTER TABLE account_links_new RENAME TO account_links;
CREATE INDEX account_links_user ON account_links(user_id);

-- When and from where an account was last made ready with a link, so that an
-- admin can see that it was them (0 = never, or before this).
ALTER TABLE users ADD COLUMN activated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN activated_ip TEXT NOT NULL DEFAULT '';

-- Recovery codes: each logs in once in place of the authenticator app or the
-- passkey. Only hashes are kept, and a code's row goes when it is used.
CREATE TABLE recovery_codes (
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    PRIMARY KEY (user_id, code_hash)
) WITHOUT ROWID;
