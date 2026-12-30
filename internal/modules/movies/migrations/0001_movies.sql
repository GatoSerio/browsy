-- Who this server is to the apps, as long as the database lives.
CREATE TABLE movies_server (
    id TEXT NOT NULL
);
INSERT INTO movies_server(id) VALUES (lower(hex(randomblob(16))));

-- The folders an admin chose, each a library of its own in the apps. People
-- see the films they can read the file of.
CREATE TABLE movies_folders (
    id     INTEGER PRIMARY KEY,
    uid    TEXT NOT NULL UNIQUE DEFAULT (lower(hex(randomblob(16)))),
    disk   TEXT NOT NULL,
    path   TEXT NOT NULL,                 -- "" for the whole disk
    looked INTEGER NOT NULL DEFAULT 0,    -- 1 once its films were first listed
    UNIQUE (disk, path)
);

CREATE TABLE movies_films (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    uid           TEXT NOT NULL UNIQUE DEFAULT (lower(hex(randomblob(16)))), -- what apps call it
    folder_id     INTEGER NOT NULL,
    disk          TEXT NOT NULL,
    path          TEXT NOT NULL,
    size          INTEGER NOT NULL,
    mtime         INTEGER NOT NULL,
    added_at      INTEGER NOT NULL,
    missing_since INTEGER,                -- the file is gone: where people were in it waits for it to come back
    beside        TEXT NOT NULL,          -- what is beside it, and from when: read again if this changes
    title         TEXT NOT NULL,
    sort_title    TEXT NOT NULL,
    year          INTEGER NOT NULL,
    plot          TEXT NOT NULL,
    tagline       TEXT NOT NULL,
    genres        TEXT NOT NULL,          -- JSON
    official      TEXT NOT NULL,          -- the age it is for
    rating        REAL NOT NULL,          -- 0 to 10
    ids           TEXT NOT NULL,          -- what other places call it: JSON
    poster        TEXT NOT NULL,          -- the pictures beside it, and their dates
    poster_time   INTEGER NOT NULL,
    backdrop      TEXT NOT NULL,
    backdrop_time INTEGER NOT NULL,
    subs          TEXT NOT NULL,          -- the subtitles beside it: JSON
    probed        INTEGER NOT NULL DEFAULT 0, -- 1 once the file itself was read
    seconds       REAL NOT NULL DEFAULT 0,
    inside        TEXT NOT NULL DEFAULT '{}', -- its streams and chapters: JSON
    UNIQUE (disk, path)
);
CREATE INDEX movies_films_missing ON movies_films(missing_since) WHERE missing_since IS NOT NULL;

-- Each person's own: where they are in a film, and which they saw.
CREATE TABLE movies_marks (
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    film_id  INTEGER NOT NULL REFERENCES movies_films(id) ON DELETE CASCADE,
    position REAL NOT NULL DEFAULT 0,     -- seconds; 0 when not in the middle of it
    seen     INTEGER NOT NULL DEFAULT 0,
    plays    INTEGER NOT NULL DEFAULT 0,
    played   INTEGER,                     -- when last
    favorite INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, film_id)
) WITHOUT ROWID;
CREATE INDEX movies_marks_film ON movies_marks(film_id);

-- How a person's app shows its lists. It keeps its own words here.
CREATE TABLE movies_prefs (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key     TEXT NOT NULL,
    value   TEXT NOT NULL,
    PRIMARY KEY (user_id, key)
) WITHOUT ROWID;
