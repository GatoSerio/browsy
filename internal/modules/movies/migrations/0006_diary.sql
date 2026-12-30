-- Each time a person saw a film or an episode: for their year, and for Trakt.
-- What it was is kept with it, for when the film is no longer here.
CREATE TABLE movies_diary (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    film_id INTEGER REFERENCES movies_films(id) ON DELETE SET NULL,
    at      INTEGER NOT NULL,
    title   TEXT NOT NULL,
    show    TEXT NOT NULL,                 -- the series of an episode; "" for a film
    season  INTEGER NOT NULL,
    episode INTEGER NOT NULL,
    last    INTEGER NOT NULL,              -- of a file with several
    year    INTEGER NOT NULL,
    seconds REAL NOT NULL,
    genres  TEXT NOT NULL,                 -- JSON
    ids     TEXT NOT NULL,                 -- the film's, or its series': JSON
    stars   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX movies_diary_user ON movies_diary(user_id, at);
CREATE INDEX movies_diary_film ON movies_diary(film_id);

-- What was seen before this was kept: only the last time is known.
INSERT INTO movies_diary(user_id, film_id, at, title, show, season, episode, last, year, seconds, genres, ids)
    SELECT m.user_id, f.id, m.played, f.title, coalesce(s.title, ''), f.season, f.episode, f.episode_to, CASE WHEN s.id IS NULL THEN f.year ELSE s.year END, f.seconds,
        coalesce(s.genres, f.genres), coalesce(s.ids, f.ids)
    FROM movies_marks m JOIN movies_films f ON f.id = m.film_id LEFT JOIN movies_shows s ON s.id = f.show_id
    WHERE m.seen AND m.played > 0 ORDER BY m.played;

-- What a person thinks of it: 1 to 10, half a star each; 0 for nothing said.
-- stars_at is when they said it, in milliseconds.
ALTER TABLE movies_marks ADD COLUMN stars INTEGER NOT NULL DEFAULT 0;
ALTER TABLE movies_marks ADD COLUMN stars_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE movies_show_marks ADD COLUMN stars INTEGER NOT NULL DEFAULT 0;
ALTER TABLE movies_show_marks ADD COLUMN stars_at INTEGER NOT NULL DEFAULT 0;

-- Told when a series they follow is renewed, or ends.
ALTER TABLE movies_notices ADD COLUMN series INTEGER NOT NULL DEFAULT 0;

-- Who sends what they see to Trakt. token is sealed.
CREATE TABLE movies_trakt (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    name    TEXT NOT NULL,                 -- theirs, there
    token   TEXT NOT NULL,
    ends    INTEGER NOT NULL,              -- when the token does
    sent    INTEGER NOT NULL,              -- the last row of movies_diary sent
    stars   INTEGER NOT NULL,              -- the last stars_at sent
    problem TEXT NOT NULL DEFAULT ''       -- why nothing is sent
);
