-- When someone read that Browsy is not a backup (unix seconds); 0 = not yet.
-- For an admin, that is when they accepted it.
ALTER TABLE users ADD COLUMN backup_notice INTEGER NOT NULL DEFAULT 0;
