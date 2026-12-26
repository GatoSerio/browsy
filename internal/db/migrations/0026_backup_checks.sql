-- Backup checks: does each scheduled copy still match its original? A sample
-- of files is compared byte for byte (SHA-256), on demand and every week.
CREATE TABLE copy_checks (
    id          INTEGER PRIMARY KEY,
    job_id      INTEGER NOT NULL REFERENCES copy_jobs(id) ON DELETE CASCADE,
    started_at  INTEGER NOT NULL,              -- unix seconds
    finished_at INTEGER,
    status      TEXT NOT NULL,                 -- running, ok, problems, unavailable, failed
    scheduled   INTEGER NOT NULL DEFAULT 0,    -- 1 for the weekly check
    report      TEXT NOT NULL DEFAULT ''       -- JSON checkReport
);
CREATE INDEX copy_checks_job ON copy_checks(job_id, started_at);
