-- What an answer of The Movie Database was asked for: one kept with an older
-- form is asked again, for what is wanted now (its cast, its trailer).
ALTER TABLE movies_online ADD COLUMN form INTEGER NOT NULL DEFAULT 0;
ALTER TABLE movies_online ADD COLUMN part_of INTEGER NOT NULL DEFAULT 0; -- the collection a film is in, there
CREATE INDEX movies_online_part ON movies_online(part_of) WHERE part_of != 0;

-- Who is in the films and series, or made them. Their number is The Movie
-- Database's; uid is what the apps call them.
CREATE TABLE movies_people (
    id      INTEGER PRIMARY KEY,
    uid     TEXT NOT NULL UNIQUE DEFAULT (lower(hex(randomblob(16)))),
    name    TEXT NOT NULL,
    picture TEXT NOT NULL
);
CREATE TABLE movies_credits (
    kind   TEXT NOT NULL,                 -- as in movies_online
    item   INTEGER NOT NULL,
    person INTEGER NOT NULL,
    job    TEXT NOT NULL,                 -- Actor, Director, Writer or Creator
    role   TEXT NOT NULL,                 -- who they play
    place  INTEGER NOT NULL,
    PRIMARY KEY (kind, item, person, job)
) WITHOUT ROWID;
CREATE INDEX movies_credits_person ON movies_credits(person);

-- Other answers, kept for a while: a person's films, a collection's.
CREATE TABLE movies_answers (
    what TEXT PRIMARY KEY,
    lang TEXT NOT NULL,
    at   INTEGER NOT NULL,
    data TEXT NOT NULL
) WITHOUT ROWID;

-- Locked: never offered when room is made. want: someone means to watch it.
ALTER TABLE movies_films ADD COLUMN locked INTEGER NOT NULL DEFAULT 0;
ALTER TABLE movies_shows ADD COLUMN locked INTEGER NOT NULL DEFAULT 0;
ALTER TABLE movies_marks ADD COLUMN want INTEGER NOT NULL DEFAULT 0;
ALTER TABLE movies_show_marks ADD COLUMN want INTEGER NOT NULL DEFAULT 0;

-- Who is told of what is new. follow: 1 or 0 as someone said of a series;
-- NULL for as they watch it, or have it as a favourite.
ALTER TABLE movies_show_marks ADD COLUMN follow INTEGER;
CREATE TABLE movies_notices (
    user_id  INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    episodes INTEGER NOT NULL,
    films    INTEGER NOT NULL,
    mail     INTEGER NOT NULL,
    lang     TEXT NOT NULL
);
-- The last film anyone was told of: what is here already isn't new.
INSERT INTO movies_settings(name, value) SELECT 'told', coalesce(MAX(id), 0) FROM movies_films;

-- What an admin said is fine as it is, not to be shown under Tidy up.
CREATE TABLE movies_fine (
    what TEXT PRIMARY KEY
) WITHOUT ROWID;
