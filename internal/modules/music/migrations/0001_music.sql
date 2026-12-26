-- The folders an admin chose. People see the songs they can read a file of.
CREATE TABLE music_folders (
    id   INTEGER PRIMARY KEY,
    disk TEXT NOT NULL,
    path TEXT NOT NULL,               -- "" for the whole disk
    UNIQUE (disk, path)
);
-- Folders a person can read, but doesn't want in their own library.
CREATE TABLE music_hidden (
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    folder_id INTEGER NOT NULL REFERENCES music_folders(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, folder_id)
) WITHOUT ROWID;

CREATE TABLE music_songs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT, -- apps remember it: never used again
    folder_id     INTEGER NOT NULL,
    disk          TEXT NOT NULL,
    path          TEXT NOT NULL,
    size          INTEGER NOT NULL,
    mtime         INTEGER NOT NULL,
    ctime         INTEGER NOT NULL,        -- nanoseconds. Changes with every write, whatever the program does to mtime
    ino           INTEGER NOT NULL,
    added_at      INTEGER NOT NULL DEFAULT (unixepoch()),
    missing_since INTEGER,                 -- the file is gone: stars and playlists wait for it to come back
    title         TEXT NOT NULL,
    artist        TEXT NOT NULL,           -- several are "A; B"
    album         TEXT NOT NULL,
    album_artist  TEXT NOT NULL,
    genre         TEXT NOT NULL,
    year          INTEGER NOT NULL,
    track         INTEGER NOT NULL,
    disc          INTEGER NOT NULL,
    duration      REAL NOT NULL,
    bitrate       INTEGER NOT NULL,
    rate          INTEGER NOT NULL,
    channels      INTEGER NOT NULL,
    bits          INTEGER NOT NULL,
    bpm           REAL NOT NULL,
    isrc          TEXT NOT NULL,
    compilation   INTEGER NOT NULL,
    gain          TEXT NOT NULL,           -- ReplayGain, as apps get it (JSON); '' if none
    picture       INTEGER NOT NULL,        -- size of the picture in the file, or date of the one beside it; 0 if none
    cover         TEXT NOT NULL,           -- the picture beside it, if it has none in it
    lrc           TEXT NOT NULL,           -- the lyrics beside it
    art           INTEGER NOT NULL DEFAULT 0, -- the song whose picture this one shows: the first of the album with the same
    album_key     TEXT NOT NULL,
    match         TEXT NOT NULL,           -- artist, title and album, simplified
    find          TEXT NOT NULL,           -- what searches look in
    sort_title    TEXT NOT NULL,
    sort_album    TEXT NOT NULL,
    sort_artist   TEXT NOT NULL,           -- the album's
    UNIQUE (disk, path)
);
CREATE INDEX music_songs_album ON music_songs(album_key);
CREATE INDEX music_songs_match ON music_songs(match);
-- Looked through for every new song.
CREATE INDEX music_songs_missing ON music_songs(missing_since) WHERE missing_since IS NOT NULL;

CREATE TABLE music_artists (
    song_id INTEGER NOT NULL REFERENCES music_songs(id) ON DELETE CASCADE,
    key     TEXT NOT NULL,
    album   INTEGER NOT NULL,              -- 1: of the album, 0: of the song
    pos     INTEGER NOT NULL,
    name    TEXT NOT NULL,
    sort    TEXT NOT NULL,
    PRIMARY KEY (song_id, album, key)
) WITHOUT ROWID;
CREATE INDEX music_artists_key ON music_artists(key, album);

CREATE TABLE music_genres (
    song_id INTEGER NOT NULL REFERENCES music_songs(id) ON DELETE CASCADE,
    key     TEXT NOT NULL,
    name    TEXT NOT NULL,
    PRIMARY KEY (song_id, key)
) WITHOUT ROWID;
CREATE INDEX music_genres_key ON music_genres(key);

-- Each person's own: stars, ratings and plays.
CREATE TABLE music_marks (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    song_id INTEGER NOT NULL REFERENCES music_songs(id) ON DELETE CASCADE,
    starred INTEGER,
    rating  INTEGER NOT NULL DEFAULT 0,
    plays   INTEGER NOT NULL DEFAULT 0,
    played  INTEGER,
    PRIMARY KEY (user_id, song_id)
) WITHOUT ROWID;
CREATE INDEX music_marks_song ON music_marks(song_id);
CREATE TABLE music_name_marks (               -- of albums (al) and artists (ar)
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind    TEXT NOT NULL,
    key     TEXT NOT NULL,
    starred INTEGER,
    rating  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, kind, key)
) WITHOUT ROWID;

CREATE TABLE music_playlists (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    comment    TEXT NOT NULL DEFAULT '',
    public     INTEGER NOT NULL DEFAULT 0, -- everyone sees it, with the songs they can read
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    changed_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX music_playlists_user ON music_playlists(user_id);
CREATE TABLE music_playlist_songs (
    playlist_id INTEGER NOT NULL REFERENCES music_playlists(id) ON DELETE CASCADE,
    pos         INTEGER NOT NULL,
    song_id     INTEGER NOT NULL REFERENCES music_songs(id) ON DELETE CASCADE,
    PRIMARY KEY (playlist_id, pos)
) WITHOUT ROWID;
CREATE INDEX music_playlist_songs_song ON music_playlist_songs(song_id);

-- What a person was listening to, to carry on in another app.
CREATE TABLE music_queues (
    user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    songs      TEXT NOT NULL,               -- JSON
    current    INTEGER NOT NULL,            -- position in songs
    position   INTEGER NOT NULL,            -- ms
    changed_at INTEGER NOT NULL,            -- ms
    changed_by TEXT NOT NULL
);
CREATE TABLE music_bookmarks (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    song_id    INTEGER NOT NULL REFERENCES music_songs(id) ON DELETE CASCADE,
    position   INTEGER NOT NULL,            -- ms
    comment    TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    changed_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, song_id)
) WITHOUT ROWID;
