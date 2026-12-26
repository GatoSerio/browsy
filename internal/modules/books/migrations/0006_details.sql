-- What the file itself says (JSON), without the .opf next to it.
ALTER TABLE books_files ADD COLUMN own TEXT NOT NULL DEFAULT '{}';
-- Which chosen cover (books_covers.set_at) was put inside the file.
ALTER TABLE books_files ADD COLUMN cover_in INTEGER NOT NULL DEFAULT 0;
-- Read every file again, to fill in own.
UPDATE books_files SET sidecar = -1;
-- 1: the edited details came from looking many books up, not from someone's hand.
ALTER TABLE books_books ADD COLUMN looked_up INTEGER NOT NULL DEFAULT 0;
