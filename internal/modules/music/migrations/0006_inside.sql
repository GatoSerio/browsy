-- The chosen cover that was last written inside the file: the same as cover once it is there.
ALTER TABLE music_fixes ADD COLUMN cover_in TEXT NOT NULL DEFAULT '';
