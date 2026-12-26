-- Access per folder, for users and groups. A grant on path '' covers the
-- whole disk; the closest grant to a path decides (a user's own grant wins
-- over a group's at the same folder; between groups the higher access wins).
-- Replaces the per-disk permissions table, whose rows are copied over.
CREATE TABLE groups (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE group_members (
    group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (group_id, user_id)
);

CREATE TABLE grants (
    id       INTEGER PRIMARY KEY,
    user_id  INTEGER REFERENCES users(id) ON DELETE CASCADE,
    group_id INTEGER REFERENCES groups(id) ON DELETE CASCADE,
    disk     TEXT NOT NULL,
    path     TEXT NOT NULL DEFAULT '',   -- "/" separated, relative to the disk root
    access   TEXT NOT NULL CHECK (access IN ('none', 'read', 'write')),
    CHECK ((user_id IS NULL) != (group_id IS NULL))
);
CREATE UNIQUE INDEX grants_user ON grants(user_id, disk, path) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX grants_group ON grants(group_id, disk, path) WHERE group_id IS NOT NULL;
CREATE INDEX grants_disk ON grants(disk, path);

INSERT INTO grants(user_id, disk, path, access)
    SELECT p.user_id, d.name, '', p.access FROM permissions p JOIN disks d ON d.id = p.disk_id WHERE p.access != 'none';
