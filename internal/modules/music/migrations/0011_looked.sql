-- What was looked up for each person on the internet, for all that lacks a
-- cover, year, genre or lyrics: kept until they save it.
CREATE TABLE music_looked (
    id        INTEGER PRIMARY KEY AUTOINCREMENT, -- another each time it is looked up
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind      TEXT NOT NULL,                     -- album or song
    key       TEXT NOT NULL,                     -- its album_key, or the song's id
    found     TEXT NOT NULL,                     -- JSON: [{"field": "year", "value": "2001", "source": "Deezer"}]
    missed    TEXT NOT NULL,                     -- the fields nobody knew, or that weren't wanted: " year genre "
    error     TEXT NOT NULL DEFAULT '',          -- why it couldn't be saved
    looked_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (user_id, kind, key)
);
