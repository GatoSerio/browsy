-- Share links: a public URL for one file or folder, read-only.
CREATE TABLE shares (
    id          INTEGER PRIMARY KEY,
    token       TEXT NOT NULL UNIQUE,       -- random, in the URL
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk        TEXT NOT NULL,
    path        TEXT NOT NULL,
    is_dir      INTEGER NOT NULL,
    pw_hash     TEXT,                       -- optional password
    expires_at  INTEGER,                    -- unix seconds, NULL = never
    downloads   INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    revoked     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX shares_user ON shares(user_id);

-- Passkeys (WebAuthn credentials).
CREATE TABLE passkeys (
    id          BLOB PRIMARY KEY,           -- credential ID
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    data        TEXT NOT NULL,              -- webauthn.Credential as JSON
    created_at  INTEGER NOT NULL,
    last_used   INTEGER
);
CREATE INDEX passkeys_user ON passkeys(user_id);
-- WebAuthn wants a random, stable user handle instead of the database id.
ALTER TABLE users ADD COLUMN webauthn_id BLOB;

-- Content search: text extracted from text files, PDFs and Office documents
-- (the first 256 KB of text per file), keyed by files.id. size and mtime
-- record which version of the file was read.
CREATE TABLE content_files (
    file_id INTEGER PRIMARY KEY,
    size    INTEGER NOT NULL,
    mtime   INTEGER NOT NULL,
    body    TEXT NOT NULL DEFAULT ''
);
CREATE VIRTUAL TABLE content_fts USING fts5(
    body,
    content = 'content_files', content_rowid = 'file_id',
    tokenize = "unicode61 remove_diacritics 2"
);
CREATE TRIGGER content_ai AFTER INSERT ON content_files BEGIN
    INSERT INTO content_fts(rowid, body) VALUES (new.file_id, new.body);
END;
CREATE TRIGGER content_ad AFTER DELETE ON content_files BEGIN
    INSERT INTO content_fts(content_fts, rowid, body) VALUES ('delete', old.file_id, old.body);
END;
CREATE TRIGGER content_au AFTER UPDATE OF body ON content_files BEGIN
    INSERT INTO content_fts(content_fts, rowid, body) VALUES ('delete', old.file_id, old.body);
    INSERT INTO content_fts(rowid, body) VALUES (new.file_id, new.body);
END;
CREATE TRIGGER files_ad_content AFTER DELETE ON files BEGIN
    DELETE FROM content_files WHERE file_id = old.id;
END;

-- Similar images: a 64-bit difference hash per image version.
CREATE TABLE image_hashes (
    disk  TEXT NOT NULL,
    path  TEXT NOT NULL,
    size  INTEGER NOT NULL,
    mtime INTEGER NOT NULL,
    dhash INTEGER,                          -- NULL when the image could not be read
    PRIMARY KEY (disk, path)
);

CREATE INDEX audit_log_action ON audit_log(action);
CREATE INDEX audit_log_user ON audit_log(user_id);
