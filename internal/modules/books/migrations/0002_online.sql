-- Pictures chosen for a book instead of what its files show.
CREATE TABLE books_covers (
    book_id INTEGER PRIMARY KEY REFERENCES books_books(id) ON DELETE CASCADE,
    jpeg    BLOB NOT NULL,
    set_at  INTEGER NOT NULL          -- unix milliseconds: tells two apart
);
CREATE TABLE books_settings (
    name  TEXT PRIMARY KEY,           -- a source's id and _on, _region or _key
    value TEXT NOT NULL
) WITHOUT ROWID;
