-- What a person sees of their Kobos.
ALTER TABLE books_kobos ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE books_kobos ADD COLUMN firmware TEXT NOT NULL DEFAULT '';
ALTER TABLE books_kobos ADD COLUMN synced_at INTEGER NOT NULL DEFAULT 0; -- when it last had everything; 0: never
ALTER TABLE books_kobos ADD COLUMN listed INTEGER NOT NULL DEFAULT 1;    -- 0: its owner took it off the list
UPDATE books_kobos SET synced_at = seen_at WHERE seq > 0;
