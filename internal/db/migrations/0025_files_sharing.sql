-- Files and sharing: upload requests, share link counts and emails, saved
-- searches, tags and colour labels.

-- Upload requests: a link that lets people without an account put files
-- into a folder without seeing what is in it (api/uploadreq.go).
CREATE TABLE upload_requests (
    id             INTEGER PRIMARY KEY,
    token          TEXT NOT NULL UNIQUE,
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk           TEXT NOT NULL,
    path           TEXT NOT NULL,
    label          TEXT NOT NULL DEFAULT '',     -- shown to uploaders instead of the folder's name
    pw_hash        TEXT,                         -- optional password
    expires_at     INTEGER,                      -- unix seconds, NULL = never
    max_bytes      INTEGER NOT NULL DEFAULT 0,   -- all files together; 0 = any
    max_file       INTEGER NOT NULL DEFAULT 0,   -- one file; 0 = any
    name_mode      TEXT NOT NULL DEFAULT 'folder' CHECK (name_mode IN ('folder', 'prefix')),
    revoked        INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL,
    files          INTEGER NOT NULL DEFAULT 0,   -- uploaded through it
    bytes          INTEGER NOT NULL DEFAULT 0,
    last_upload_at INTEGER,
    notify         INTEGER NOT NULL DEFAULT 0,   -- email the owner when files arrive
    notified_at    INTEGER,
    unnotified     INTEGER NOT NULL DEFAULT 0    -- files since the last email
);
CREATE INDEX upload_requests_user ON upload_requests(user_id);
-- Uploads through a request belong to it (and to its owner).
ALTER TABLE uploads ADD COLUMN request_id INTEGER;

-- Share links: how often they are opened and downloaded, and an email to
-- the owner when they are used.
ALTER TABLE shares ADD COLUMN views INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN last_view_at INTEGER;
ALTER TABLE shares ADD COLUMN last_download_at INTEGER;
ALTER TABLE shares ADD COLUMN notify INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN notified_at INTEGER;
ALTER TABLE shares ADD COLUMN unnotified INTEGER NOT NULL DEFAULT 0;

-- Saved searches, shown as smart folders. params is the search as JSON.
CREATE TABLE saved_searches (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    params     TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX saved_searches_user ON saved_searches(user_id);

-- Tags and colour labels each person puts on files and folders. Like
-- favorites they follow renames and moves (moveGrants).
CREATE TABLE file_tags (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk       TEXT NOT NULL,
    path       TEXT NOT NULL,
    tag        TEXT NOT NULL COLLATE NOCASE,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, disk, path, tag)
);
CREATE INDEX file_tags_tag ON file_tags(user_id, tag);
CREATE TABLE file_labels (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk       TEXT NOT NULL,
    path       TEXT NOT NULL,
    color      TEXT NOT NULL CHECK (color IN ('red', 'orange', 'yellow', 'green', 'blue', 'purple', 'gray')),
    PRIMARY KEY (user_id, disk, path)
);
