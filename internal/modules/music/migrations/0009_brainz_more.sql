-- MusicBrainz numbers someone chose for a song, with an answer of Find online.
CREATE TABLE music_brainz_ids (
    song_id INTEGER PRIMARY KEY REFERENCES music_songs(id) ON DELETE CASCADE,
    ids     TEXT NOT NULL,                 -- as music_songs.brainz
    was     TEXT NOT NULL                  -- what the file said: if it says something else later, the file is right
);
-- Songs by their recording.
CREATE INDEX music_songs_recording ON music_songs(json_extract(nullif(brainz, ''), '$.recording_mbid'));

ALTER TABLE music_listenbrainz ADD COLUMN hearts INTEGER NOT NULL DEFAULT 0;     -- the person's hearts go there
ALTER TABLE music_listenbrainz ADD COLUMN lists INTEGER NOT NULL DEFAULT 0;      -- the playlists made for them come here
ALTER TABLE music_listenbrainz ADD COLUMN lists_next INTEGER NOT NULL DEFAULT 0; -- when to ask for them again
-- Recordings with a heart there, given by Browsy: it takes back no others.
CREATE TABLE music_brainz_hearts (
    user_id   INTEGER NOT NULL REFERENCES music_listenbrainz(user_id) ON DELETE CASCADE,
    recording TEXT NOT NULL,
    PRIMARY KEY (user_id, recording)
) WITHOUT ROWID;
-- The last of each kind of playlist that ListenBrainz makes for someone.
CREATE TABLE music_brainz_lists (
    user_id     INTEGER NOT NULL REFERENCES music_listenbrainz(user_id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,             -- "weekly-jams"
    name        TEXT NOT NULL,
    there       TEXT NOT NULL,             -- its number there
    tracks      TEXT NOT NULL,             -- its songs, those that aren't here too (JSON)
    found       INTEGER NOT NULL DEFAULT 0,
    made_at     INTEGER NOT NULL DEFAULT 0, -- when they were looked for here, unix ms; 0: not yet
    created     INTEGER NOT NULL DEFAULT 0, -- it had a playlist here: if that is gone, no other is made
    playlist_id INTEGER REFERENCES music_playlists(id) ON DELETE SET NULL,
    PRIMARY KEY (user_id, kind)
);
CREATE INDEX music_brainz_lists_playlist ON music_brainz_lists(playlist_id);
-- An admin turns this one on.
INSERT OR IGNORE INTO music_places_off(id) VALUES ('listenbrainz');
