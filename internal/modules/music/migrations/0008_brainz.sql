ALTER TABLE music_songs ADD COLUMN brainz TEXT NOT NULL DEFAULT ''; -- its numbers in MusicBrainz, as ListenBrainz takes them (JSON)
-- Every song is read again, for them.
UPDATE music_songs SET mtime = 0 WHERE missing_since IS NULL;
