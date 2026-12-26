-- Change feed for sync clients (phase 7a). Every change to the file index is
-- logged here by triggers, so changes made by Browsy, the watcher and scans
-- all show up. A file keeps its files.id across renames and moves made
-- through Browsy, which are logged as one "move" each.
CREATE TABLE changes (
    seq      INTEGER PRIMARY KEY AUTOINCREMENT,
    op       TEXT NOT NULL,                -- create|update|move|delete
    file_id  INTEGER NOT NULL,
    disk     TEXT NOT NULL,
    path     TEXT NOT NULL,
    old_disk TEXT,                          -- for move
    old_path TEXT,
    is_dir   INTEGER NOT NULL,
    size     INTEGER NOT NULL,
    mtime    INTEGER NOT NULL,
    at       INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX changes_at ON changes(at);

CREATE TRIGGER files_changes_ai AFTER INSERT ON files BEGIN
    INSERT INTO changes(op, file_id, disk, path, is_dir, size, mtime)
    VALUES ('create', new.id, new.disk, new.path, new.is_dir, new.size, new.mtime);
END;
CREATE TRIGGER files_changes_ad AFTER DELETE ON files BEGIN
    INSERT INTO changes(op, file_id, disk, path, is_dir, size, mtime)
    VALUES ('delete', old.id, old.disk, old.path, old.is_dir, old.size, old.mtime);
END;
CREATE TRIGGER files_changes_mv AFTER UPDATE OF disk, path ON files
WHEN old.disk != new.disk OR old.path != new.path BEGIN
    INSERT INTO changes(op, file_id, disk, path, old_disk, old_path, is_dir, size, mtime)
    VALUES ('move', new.id, new.disk, new.path, old.disk, old.path, new.is_dir, new.size, new.mtime);
END;
-- Rescans rewrite every row; only real content changes are logged. A folder's
-- own mtime changes whenever its contents do, so it is not a change.
CREATE TRIGGER files_changes_au AFTER UPDATE OF size, mtime, is_dir ON files
WHEN old.disk = new.disk AND old.path = new.path
 AND (old.is_dir != new.is_dir OR (new.is_dir = 0 AND (old.size != new.size OR old.mtime != new.mtime))) BEGIN
    INSERT INTO changes(op, file_id, disk, path, is_dir, size, mtime)
    VALUES ('update', new.id, new.disk, new.path, new.is_dir, new.size, new.mtime);
END;
