-- What an admin set: the language, and the key for The Movie Database, sealed.
CREATE TABLE movies_settings (
    name  TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;

-- What The Movie Database says of a film or a series.
CREATE TABLE movies_online (
    kind   TEXT NOT NULL,                 -- movie or tv
    item   INTEGER NOT NULL,              -- the film or series here
    tmdb   INTEGER NOT NULL,              -- its number there; 0 if it isn't known
    picked INTEGER NOT NULL DEFAULT 0,    -- 1 if an admin said which it is
    asked  TEXT NOT NULL,                 -- the title and year it was looked for with
    lang   TEXT NOT NULL,
    at     INTEGER NOT NULL,
    data   TEXT NOT NULL DEFAULT '{}',    -- JSON
    PRIMARY KEY (kind, item)
) WITHOUT ROWID;
