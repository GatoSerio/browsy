-- What people put right about songs. The files stay as they are.
CREATE TABLE music_fixes (
    song_id INTEGER PRIMARY KEY REFERENCES music_songs(id) ON DELETE CASCADE,
    fields  TEXT NOT NULL,                 -- JSON: {"album": {"to": "Mar", "was": "mar cd1"}}; was is what the file said
    cover   TEXT NOT NULL                  -- one of music_covers, or ''
);
CREATE TABLE music_covers (
    sum      TEXT PRIMARY KEY,
    jpeg     BLOB NOT NULL,
    added_at INTEGER NOT NULL DEFAULT (unixepoch())
);
-- Places on the internet an admin doesn't want asked.
CREATE TABLE music_places_off (
    id TEXT PRIMARY KEY
) WITHOUT ROWID;
-- Names that look like one written in two ways, and are not.
CREATE TABLE music_apart (
    kind  TEXT NOT NULL,                   -- artist or genre
    names TEXT NOT NULL,                   -- what they have in common
    PRIMARY KEY (kind, names)
) WITHOUT ROWID;
ALTER TABLE music_songs ADD COLUMN words INTEGER NOT NULL DEFAULT 0; -- 1: its tags have lyrics
-- Every song is read again, for them.
UPDATE music_songs SET mtime = 0 WHERE missing_since IS NULL;
