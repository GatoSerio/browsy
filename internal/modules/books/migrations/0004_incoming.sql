-- 1: new books are dropped here, and moved to the library from it.
ALTER TABLE books_folders ADD COLUMN incoming INTEGER NOT NULL DEFAULT 0;
