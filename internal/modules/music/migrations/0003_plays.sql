-- Each time someone played a song. The words stay when the song is gone.
CREATE TABLE music_plays (
    id      INTEGER PRIMARY KEY AUTOINCREMENT, -- in the order Browsy was told, which isn't always that of at
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    song_id INTEGER REFERENCES music_songs(id) ON DELETE SET NULL,
    at      INTEGER NOT NULL,
    app     TEXT NOT NULL,
    title   TEXT NOT NULL,
    artist  TEXT NOT NULL,
    album   TEXT NOT NULL,
    UNIQUE (user_id, at, song_id)              -- an app that got no answer tells it again
);
CREATE INDEX music_plays_song ON music_plays(song_id);
-- Who lets the others see what they listen to.
CREATE TABLE music_sharing (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
);
CREATE TABLE music_listenbrainz (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    name    TEXT NOT NULL,                     -- their name there
    token   TEXT NOT NULL,                     -- sealed
    sent    INTEGER NOT NULL,                  -- the last of music_plays that went
    problem TEXT NOT NULL DEFAULT ''           -- why nothing goes any more
);
