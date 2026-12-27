-- Playlists whose songs are chosen by rules. The songs found are kept in
-- music_playlist_songs, so all else sees a playlist as any other.
CREATE TABLE music_smart (
    playlist_id INTEGER PRIMARY KEY REFERENCES music_playlists(id) ON DELETE CASCADE,
    rules       TEXT NOT NULL,             -- as the song finder takes them: "genre=Jazz&from=1990&sort=random&size=50"
    made_at     INTEGER NOT NULL           -- when its songs were last chosen
);
