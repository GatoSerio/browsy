-- File index for search (phase 2) and, later, disk usage and duplicates.
CREATE TABLE files (
    id     INTEGER PRIMARY KEY,
    disk   TEXT NOT NULL,
    path   TEXT NOT NULL,              -- relative to the disk root, "/" separated
    parent TEXT NOT NULL,              -- folder path ("" for the disk root)
    name   TEXT NOT NULL,
    is_dir INTEGER NOT NULL,
    size   INTEGER NOT NULL,
    mtime  INTEGER NOT NULL,           -- unix seconds
    kind   TEXT NOT NULL,              -- folder|image|video|audio|pdf|text|archive|other
    seen   INTEGER NOT NULL,           -- generation of the scan that last saw it
    UNIQUE (disk, path)
);
CREATE INDEX files_parent ON files(disk, parent);
CREATE INDEX files_size ON files(size);
CREATE INDEX files_mtime ON files(mtime);

-- Full-text search over names and paths. Words are split on spaces, dots,
-- dashes and underscores, accents are ignored, and prefixes are indexed so
-- "holi" finds "Holidays 2023".
CREATE VIRTUAL TABLE files_fts USING fts5(
    name, path,
    content = 'files', content_rowid = 'id',
    tokenize = "unicode61 remove_diacritics 2",
    prefix = '2 3 4'
);

CREATE TRIGGER files_ai AFTER INSERT ON files BEGIN
    INSERT INTO files_fts(rowid, name, path) VALUES (new.id, new.name, new.path);
END;
CREATE TRIGGER files_ad AFTER DELETE ON files BEGIN
    INSERT INTO files_fts(files_fts, rowid, name, path) VALUES ('delete', old.id, old.name, old.path);
END;
-- Only when the text changes: rescans update "seen" on every row and must not
-- rewrite the search index each time.
CREATE TRIGGER files_au AFTER UPDATE OF name, path ON files BEGIN
    INSERT INTO files_fts(files_fts, rowid, name, path) VALUES ('delete', old.id, old.name, old.path);
    INSERT INTO files_fts(rowid, name, path) VALUES (new.id, new.name, new.path);
END;

CREATE TABLE scans (
    disk        TEXT PRIMARY KEY,
    status      TEXT NOT NULL,         -- scanning|done|failed
    started_at  TIMESTAMP,
    finished_at TIMESTAMP,
    files       INTEGER NOT NULL DEFAULT 0,
    dirs        INTEGER NOT NULL DEFAULT 0,
    bytes       INTEGER NOT NULL DEFAULT 0,
    error       TEXT
);
