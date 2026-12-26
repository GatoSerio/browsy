-- Content hashes for duplicate finding and folder compare (phase 4).
-- A row is valid while the file's size and mtime still match the index.
CREATE TABLE hashes (
    disk    TEXT NOT NULL,
    path    TEXT NOT NULL,
    size    INTEGER NOT NULL,
    mtime   INTEGER NOT NULL,
    partial TEXT,                     -- hash of the first and last 64 KB
    full    TEXT,                     -- SHA-256 of the whole file
    PRIMARY KEY (disk, path)
);
CREATE INDEX hashes_full ON hashes(full) WHERE full IS NOT NULL;

-- The last duplicate scan, for the summary on the duplicates page.
CREATE TABLE dupe_scans (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER,
    job_id      TEXT,
    disks       TEXT NOT NULL,        -- JSON array
    min_size    INTEGER NOT NULL,
    status      TEXT NOT NULL,        -- running|done|failed|cancelled
    started_at  TIMESTAMP NOT NULL,
    finished_at TIMESTAMP,
    hashed      INTEGER NOT NULL DEFAULT 0,  -- files read this time
    errors      INTEGER NOT NULL DEFAULT 0,
    error       TEXT
);
