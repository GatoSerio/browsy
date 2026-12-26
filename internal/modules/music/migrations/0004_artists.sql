ALTER TABLE music_songs ADD COLUMN kind TEXT NOT NULL DEFAULT '';        -- what the tags say of the album: "single", "album; live"…
ALTER TABLE music_songs ADD COLUMN total INTEGER NOT NULL DEFAULT 0;     -- how many songs its disc has
-- Every song is read again, for them.
UPDATE music_songs SET mtime = 0 WHERE missing_since IS NULL;

-- What Wikipedia says about artists, once an admin turns it on.
CREATE TABLE music_about (
    one     INTEGER PRIMARY KEY CHECK (one = 1),
    lang    TEXT NOT NULL,                   -- in what language, "pt"; English where there is none
    contact TEXT NOT NULL                    -- a web or e-mail address to give Wikipedia, or ''
);
CREATE TABLE music_artist_info (
    key      TEXT PRIMARY KEY,
    entity   TEXT NOT NULL,                  -- in Wikidata; '' if there is none
    picked   INTEGER NOT NULL,               -- by an admin: isn't guessed again
    text     TEXT NOT NULL,
    page     TEXT NOT NULL,                  -- where the text is from
    photo    TEXT NOT NULL,                  -- its address; '' if none
    photo_by TEXT NOT NULL,                  -- author and licence
    photo_page TEXT NOT NULL,
    asked_at INTEGER NOT NULL
) WITHOUT ROWID;
