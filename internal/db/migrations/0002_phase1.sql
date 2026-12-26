CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,          -- sha256 of the cookie value
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMP NOT NULL,
    user_agent TEXT,
    ip         TEXT
);
CREATE INDEX sessions_user ON sessions(user_id);

CREATE TABLE jobs (
    id           TEXT PRIMARY KEY,
    user_id      INTEGER REFERENCES users(id) ON DELETE SET NULL,
    type         TEXT NOT NULL,
    status       TEXT NOT NULL,             -- queued|running|done|failed|cancelled
    title        TEXT NOT NULL,
    bytes_total  INTEGER NOT NULL DEFAULT 0,
    bytes_done   INTEGER NOT NULL DEFAULT 0,
    files_total  INTEGER NOT NULL DEFAULT 0,
    files_done   INTEGER NOT NULL DEFAULT 0,
    error        TEXT,
    created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    finished_at  TIMESTAMP
);
CREATE INDEX jobs_created ON jobs(created_at);

CREATE TABLE trash (
    id             TEXT PRIMARY KEY,         -- also the folder name inside .browsy-trash
    disk           TEXT NOT NULL,
    original_path  TEXT NOT NULL,            -- relative to the disk root
    name           TEXT NOT NULL,
    is_dir         INTEGER NOT NULL,
    size           INTEGER NOT NULL DEFAULT 0,
    deleted_by     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    deleted_at     TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX trash_disk ON trash(disk);

CREATE TABLE uploads (
    id         TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk       TEXT NOT NULL,
    dir        TEXT NOT NULL,
    name       TEXT NOT NULL,                -- may contain "/" for folder uploads
    size       INTEGER NOT NULL,
    received   INTEGER NOT NULL DEFAULT 0,
    conflict   TEXT NOT NULL DEFAULT 'rename',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
