-- Older versions of files, kept when a save replaces a file (editor,
-- network drive, sync apps). The file itself is <disk>/.browsy-versions/<id>.
CREATE TABLE versions (
    id         TEXT PRIMARY KEY,
    disk       TEXT NOT NULL,
    path       TEXT NOT NULL,
    size       INTEGER NOT NULL,
    mtime      INTEGER NOT NULL,              -- when that version was last changed
    created_at INTEGER NOT NULL,              -- when it was replaced
    user_id    INTEGER REFERENCES users(id) ON DELETE SET NULL -- who replaced it
);
CREATE INDEX versions_path ON versions(disk, path, created_at);
CREATE INDEX versions_age ON versions(created_at);
