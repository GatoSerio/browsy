-- How loud each part of a song is, to draw it along the player's bar.
CREATE TABLE music_waves (
    song_id INTEGER PRIMARY KEY REFERENCES music_songs(id) ON DELETE CASCADE,
    size    INTEGER NOT NULL,              -- of the file it was made from
    ctime   INTEGER NOT NULL,
    wave    BLOB NOT NULL                  -- a byte for each part, 255 the loudest; none if it couldn't be made
);
