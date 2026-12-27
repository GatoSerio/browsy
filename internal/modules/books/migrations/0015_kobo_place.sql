-- Where each Kobo stands in a book, to know when to tell it of a later place.
ALTER TABLE books_kobo_items ADD COLUMN place INTEGER NOT NULL DEFAULT 0;     -- updated_at of the last place it knows; 0: none
ALTER TABLE books_kobo_items ADD COLUMN place_seq INTEGER NOT NULL DEFAULT 0; -- the answer that told it; 0: it told us
ALTER TABLE books_kobo_items ADD COLUMN told TEXT NOT NULL DEFAULT '';        -- what it said last, as it said it
ALTER TABLE books_kobo_items ADD COLUMN stands TEXT NOT NULL DEFAULT '';      -- the same, as a mark (chapter and its name)
ALTER TABLE books_kobo_items ADD COLUMN sent TEXT NOT NULL DEFAULT '';        -- the mark it was sent to since
-- Places so far that came from a Kobo needn't go back to it. They have whole
-- seconds, and those kept by Browsy's own reader milliseconds.
UPDATE books_kobo_items SET place = coalesce((SELECT max(p.updated_at)
    FROM books_places p JOIN books_files f ON f.id = p.file_id JOIN books_kobos k ON k.user_id = p.user_id
    WHERE k.id = books_kobo_items.kobo_id AND f.book_id = books_kobo_items.book_id AND p.updated_at % 1000 = 0), 0)
WHERE book_id IS NOT NULL;
