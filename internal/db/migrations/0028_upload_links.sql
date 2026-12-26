-- Upload links: ids are never used again (AUTOINCREMENT), so nothing kept
-- under a deleted link's id (cookies, unfinished uploads, notices) can
-- carry over to a link made later. SQLite can't add AUTOINCREMENT to a
-- table, so it is rebuilt with the same rows, columns and index. No table
-- has a foreign key to it: uploads.request_id is a plain column, and a
-- deleted link's uploads are removed by the app (their files and chunks
-- in flight too, which a cascade could not do).
CREATE TABLE upload_requests_new (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    token          TEXT NOT NULL UNIQUE,
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk           TEXT NOT NULL,
    path           TEXT NOT NULL,
    label          TEXT NOT NULL DEFAULT '',
    pw_hash        TEXT,
    expires_at     INTEGER,
    max_bytes      INTEGER NOT NULL DEFAULT 0,
    max_file       INTEGER NOT NULL DEFAULT 0,
    name_mode      TEXT NOT NULL DEFAULT 'folder' CHECK (name_mode IN ('folder', 'prefix')),
    revoked        INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL,
    files          INTEGER NOT NULL DEFAULT 0,
    bytes          INTEGER NOT NULL DEFAULT 0,
    last_upload_at INTEGER,
    notify         INTEGER NOT NULL DEFAULT 0,
    notified_at    INTEGER,
    unnotified     INTEGER NOT NULL DEFAULT 0,
    charged        INTEGER NOT NULL DEFAULT 0,
    -- Files taken in the current hour (linkFilesHourly), kept here so a
    -- restart doesn't reset the count.
    hour_start     INTEGER NOT NULL DEFAULT 0,
    hour_files     INTEGER NOT NULL DEFAULT 0
);
INSERT INTO upload_requests_new (id, token, user_id, disk, path, label, pw_hash, expires_at, max_bytes, max_file, name_mode,
        revoked, created_at, files, bytes, last_upload_at, notify, notified_at, unnotified, charged)
    SELECT id, token, user_id, disk, path, label, pw_hash, expires_at, max_bytes, max_file, name_mode,
        revoked, created_at, files, bytes, last_upload_at, notify, notified_at, unnotified, charged
    FROM upload_requests;
DROP TABLE upload_requests;
ALTER TABLE upload_requests_new RENAME TO upload_requests;
CREATE INDEX upload_requests_user ON upload_requests(user_id);
-- Start past every id still named anywhere, deleted links' included.
INSERT INTO sqlite_sequence(name, seq) SELECT 'upload_requests', 0
    WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'upload_requests');
UPDATE sqlite_sequence SET seq = MAX(seq,
        COALESCE((SELECT MAX(id) FROM upload_requests), 0),
        COALESCE((SELECT MAX(request_id) FROM uploads), 0))
    WHERE name = 'upload_requests';

-- The uploader's folder an upload through a link goes into, when the link
-- made it (path from the disk's root, and its inode): removed again if it
-- is left empty when the upload is dropped.
ALTER TABLE uploads ADD COLUMN made_dir TEXT NOT NULL DEFAULT '';
ALTER TABLE uploads ADD COLUMN made_ino INTEGER NOT NULL DEFAULT 0;
