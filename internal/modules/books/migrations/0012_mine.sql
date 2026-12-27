-- What a person thinks of a book, and whether they mean to read it.
CREATE TABLE books_mine (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    book_id INTEGER NOT NULL REFERENCES books_books(id) ON DELETE CASCADE,
    want    INTEGER NOT NULL DEFAULT 0,
    stars   INTEGER NOT NULL DEFAULT 0, -- 1 to 5; 0 = none given
    PRIMARY KEY (user_id, book_id)
) WITHOUT ROWID;
CREATE INDEX books_mine_book ON books_mine(book_id);
