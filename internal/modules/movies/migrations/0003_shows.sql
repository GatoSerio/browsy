-- Series. An episode is a row of movies_films that has one; a season is only
-- its number.
CREATE TABLE movies_shows (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    uid           TEXT NOT NULL UNIQUE DEFAULT (lower(hex(randomblob(16)))),
    folder_id     INTEGER NOT NULL,
    key           TEXT NOT NULL,          -- what the names of its folders or files have in common
    beside        TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL DEFAULT '',
    sort_title    TEXT NOT NULL DEFAULT '',
    year          INTEGER NOT NULL DEFAULT 0,
    plot          TEXT NOT NULL DEFAULT '',
    genres        TEXT NOT NULL DEFAULT '[]',
    official      TEXT NOT NULL DEFAULT '',
    rating        REAL NOT NULL DEFAULT 0,
    ids           TEXT NOT NULL DEFAULT '{}',
    disk          TEXT NOT NULL DEFAULT '',
    poster        TEXT NOT NULL DEFAULT '',
    poster_time   INTEGER NOT NULL DEFAULT 0,
    backdrop      TEXT NOT NULL DEFAULT '',
    backdrop_time INTEGER NOT NULL DEFAULT 0,
    seasons       TEXT NOT NULL DEFAULT '{}', -- the pictures of its seasons, by number: JSON
    UNIQUE (folder_id, key)
);

ALTER TABLE movies_films ADD COLUMN show_id INTEGER;              -- NULL for a film
ALTER TABLE movies_films ADD COLUMN season INTEGER NOT NULL DEFAULT 0;     -- 0 for specials
ALTER TABLE movies_films ADD COLUMN episode INTEGER NOT NULL DEFAULT 0;    -- 0 if its name doesn't say
ALTER TABLE movies_films ADD COLUMN episode_to INTEGER NOT NULL DEFAULT 0; -- the last one, of a file with several
ALTER TABLE movies_films ADD COLUMN aired TEXT NOT NULL DEFAULT '';        -- 2001-02-03
CREATE INDEX movies_films_show ON movies_films(show_id, season, episode) WHERE show_id IS NOT NULL;

CREATE TABLE movies_show_marks (
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    show_id  INTEGER NOT NULL REFERENCES movies_shows(id) ON DELETE CASCADE,
    favorite INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, show_id)
) WITHOUT ROWID;
