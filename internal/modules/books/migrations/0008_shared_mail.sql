-- A shelf without a person is everyone's: admins look after it. The tables
-- are made again, as user_id could not be empty.
CREATE TABLE books_shelves_new (
    id      INTEGER PRIMARY KEY,
    user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
    name    TEXT NOT NULL COLLATE NOCASE,
    UNIQUE (user_id, name)
);
CREATE TABLE books_shelf_books_new (
    shelf_id INTEGER NOT NULL REFERENCES books_shelves_new(id) ON DELETE CASCADE,
    book_id  INTEGER NOT NULL REFERENCES books_books(id) ON DELETE CASCADE,
    added_at INTEGER NOT NULL DEFAULT (unixepoch()),
    PRIMARY KEY (shelf_id, book_id)
) WITHOUT ROWID;
INSERT INTO books_shelves_new SELECT id, user_id, name FROM books_shelves;
INSERT INTO books_shelf_books_new SELECT shelf_id, book_id, added_at FROM books_shelf_books;
DROP TABLE books_shelf_books;
DROP TABLE books_shelves;
ALTER TABLE books_shelves_new RENAME TO books_shelves;
ALTER TABLE books_shelf_books_new RENAME TO books_shelf_books;
CREATE INDEX books_shelf_books_book ON books_shelf_books(book_id);
CREATE UNIQUE INDEX books_shelves_shared ON books_shelves(name) WHERE user_id IS NULL;

-- Where each person's e-reader takes books by e-mail.
CREATE TABLE books_mail (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    address TEXT NOT NULL
);
