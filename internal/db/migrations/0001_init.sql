CREATE TABLE users (
    id          INTEGER PRIMARY KEY,
    username    TEXT NOT NULL UNIQUE COLLATE NOCASE,
    pw_hash     TEXT NOT NULL,
    totp_secret TEXT,
    role        TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
    disabled    INTEGER NOT NULL DEFAULT 0,
    created_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE disks (
    id                INTEGER PRIMARY KEY,
    name              TEXT NOT NULL UNIQUE,      -- directory name under the disks root
    uuid              TEXT,
    label             TEXT,
    fs_type           TEXT,
    serial            TEXT,
    model             TEXT,
    smart_device_args TEXT,                      -- e.g. "-d sat" for some USB bridges
    enabled           INTEGER NOT NULL DEFAULT 1,
    created_at        TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE permissions (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk_id INTEGER NOT NULL REFERENCES disks(id) ON DELETE CASCADE,
    access  TEXT NOT NULL CHECK (access IN ('none', 'read', 'write')),
    PRIMARY KEY (user_id, disk_id)
);

CREATE TABLE audit_log (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    ts          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    action      TEXT NOT NULL,
    disk_id     INTEGER REFERENCES disks(id) ON DELETE SET NULL,
    path        TEXT,
    detail_json TEXT
);
CREATE INDEX audit_log_ts ON audit_log(ts);
