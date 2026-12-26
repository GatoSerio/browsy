-- Duplicates and similar images stay up to date on their own: after a scan,
-- the same disks are checked again in the background whenever files change
-- (api/autocheck.go). One row per kind ('dupes', 'similar').
CREATE TABLE auto_checks (
    kind       TEXT PRIMARY KEY,
    disks      TEXT NOT NULL,           -- JSON array
    min_size   INTEGER NOT NULL DEFAULT 1,
    enabled    INTEGER NOT NULL DEFAULT 1,
    checked_at TIMESTAMP                -- last time the results were brought up to date
);
