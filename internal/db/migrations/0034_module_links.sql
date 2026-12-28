-- A share link to something a module keeps (an album) instead of a file: the
-- module's ID. Its disk is then '' and its path is the module's own name for it.
ALTER TABLE shares ADD COLUMN module TEXT NOT NULL DEFAULT '';
