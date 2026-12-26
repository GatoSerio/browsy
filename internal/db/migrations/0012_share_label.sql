-- A name for a share link, set from the Nextcloud apps ("Link to the party photos").
ALTER TABLE shares ADD COLUMN label TEXT NOT NULL DEFAULT '';
