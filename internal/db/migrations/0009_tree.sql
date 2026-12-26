-- Folder "tree tags" for the Nextcloud desktop client (phase 7, alternative
-- route). The client only looks inside a folder whose ETag changed, so a
-- folder's ETag must change whenever anything below it changes. tree_seq
-- holds, per folder, the change-feed seq of the latest change below it; it
-- is filled from the change feed by the indexer.
CREATE TABLE tree_seq (
    disk TEXT NOT NULL,
    path TEXT NOT NULL,      -- folder, "" for the disk root
    seq  INTEGER NOT NULL,
    PRIMARY KEY (disk, path)
) WITHOUT ROWID;
