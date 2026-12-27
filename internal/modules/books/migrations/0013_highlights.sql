-- A bookmark with a colour is a passage highlighted, from frac to upto; its
-- label is the passage.
ALTER TABLE books_bookmarks ADD COLUMN upto REAL NOT NULL DEFAULT 0;
ALTER TABLE books_bookmarks ADD COLUMN colour TEXT NOT NULL DEFAULT '';
