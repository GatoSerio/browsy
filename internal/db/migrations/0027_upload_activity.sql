-- Unfinished uploads: when a chunk last arrived (idle ones are removed after
-- a few hours) and the address they came from (upload links limit how many
-- one address keeps open).
ALTER TABLE uploads ADD COLUMN touched_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE uploads ADD COLUMN ip TEXT NOT NULL DEFAULT '';
UPDATE uploads SET touched_at = CAST(strftime('%s', created_at) AS INTEGER);
CREATE INDEX uploads_disk ON uploads(disk, dir);
CREATE INDEX uploads_user ON uploads(user_id);
CREATE INDEX uploads_request ON uploads(request_id);
-- What an upload link's size limit counts: its bytes, with every small file
-- counted as at least 4 KB.
ALTER TABLE upload_requests ADD COLUMN charged INTEGER NOT NULL DEFAULT 0;
UPDATE upload_requests SET charged = bytes;
