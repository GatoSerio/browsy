-- The server people may bring their favourites and plays from: the last one an
-- admin used. Others can't choose, or they could look around the home network.
CREATE TABLE music_import (
    one     INTEGER PRIMARY KEY CHECK (one = 1),
    address TEXT NOT NULL
);
-- Playlists that came from there, to bring them up to date another time.
CREATE TABLE music_playlist_origins (
    playlist_id INTEGER PRIMARY KEY REFERENCES music_playlists(id) ON DELETE CASCADE,
    origin      TEXT NOT NULL,           -- address, username and id there
    songs       TEXT NOT NULL            -- a sum of those that came: changed here since, if it has others
);
CREATE INDEX music_playlist_origins_origin ON music_playlist_origins(origin);
