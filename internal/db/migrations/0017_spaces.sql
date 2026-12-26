-- An empty top-level folder an admin removed from the list (left behind by an
-- old mount). Hidden only while nothing is mounted there.
ALTER TABLE disks ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;
