-- Scheduled copies: keep a folder copied to another disk (a backup).
CREATE TABLE copy_jobs (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL,
    src_disk    TEXT NOT NULL,
    src_path    TEXT NOT NULL DEFAULT '',
    dst_disk    TEXT NOT NULL,
    dst_path    TEXT NOT NULL DEFAULT '',
    mode        TEXT NOT NULL CHECK (mode IN ('copy', 'mirror')),
    at_minute   INTEGER NOT NULL DEFAULT 180,   -- minutes after midnight, local time
    days        INTEGER NOT NULL DEFAULT 127,   -- weekdays it runs on: bit 0 = Sunday
    verify      INTEGER NOT NULL DEFAULT 0,     -- read every copied file back
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    next_run    INTEGER,                        -- unix seconds
    last_start  INTEGER,
    last_end    INTEGER,
    last_status TEXT NOT NULL DEFAULT '',       -- '', running, ok, partial, failed
    last_report TEXT NOT NULL DEFAULT ''        -- JSON copyReport
);
