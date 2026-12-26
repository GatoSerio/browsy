-- The folders an admin chose as the library.
CREATE TABLE books_folders (
    id   INTEGER PRIMARY KEY,
    disk TEXT NOT NULL,
    path TEXT NOT NULL,               -- "" for the whole disk
    UNIQUE (disk, path)
);

-- A book: one title, in one or more files (an EPUB and its audiobook).
CREATE TABLE books_books (
    id           INTEGER PRIMARY KEY,
    match        TEXT NOT NULL,        -- title and first author, simplified: files with the same one are the same book; '' never matches
    title        TEXT NOT NULL,
    sort_title   TEXT NOT NULL,
    series       TEXT NOT NULL DEFAULT '',
    series_sort  TEXT NOT NULL DEFAULT '',
    series_index REAL NOT NULL DEFAULT 0,
    year         INTEGER NOT NULL DEFAULT 0,
    language     TEXT NOT NULL DEFAULT '',
    publisher    TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    isbn         TEXT NOT NULL DEFAULT '', -- 13 digits
    edited       INTEGER NOT NULL DEFAULT 0, -- someone typed the details: files no longer change them
    added_at     INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX books_books_match ON books_books(match);
CREATE INDEX books_books_series ON books_books(series_sort, series_index);

CREATE TABLE books_authors (
    id   INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    key  TEXT NOT NULL UNIQUE,         -- the name simplified: "J.R.R. Tolkien" is "J. R. R. Tolkien"
    sort TEXT NOT NULL
);
CREATE TABLE books_book_authors (
    book_id   INTEGER NOT NULL REFERENCES books_books(id) ON DELETE CASCADE,
    author_id INTEGER NOT NULL REFERENCES books_authors(id) ON DELETE CASCADE,
    pos       INTEGER NOT NULL,
    PRIMARY KEY (book_id, author_id)
) WITHOUT ROWID;
CREATE INDEX books_book_authors_author ON books_book_authors(author_id);

CREATE TABLE books_files (
    id      INTEGER PRIMARY KEY,
    book_id INTEGER NOT NULL REFERENCES books_books(id) ON DELETE CASCADE,
    disk    TEXT NOT NULL,
    path    TEXT NOT NULL,
    format  TEXT NOT NULL,             -- epub|m4b|pdf
    size    INTEGER NOT NULL,
    mtime   INTEGER NOT NULL,
    sidecar INTEGER NOT NULL DEFAULT 0, -- mtime of the metadata.opf used with it; 0 = none
    print   TEXT NOT NULL,             -- fingerprint, to know a file moved outside Browsy
    meta    TEXT NOT NULL,             -- JSON: what the file says about the book
    missing_since INTEGER,             -- not in the library now; kept a while, with the book's shelves and details
    UNIQUE (disk, path)
);
CREATE INDEX books_files_book ON books_files(book_id);
CREATE INDEX books_files_print ON books_files(print);

CREATE TABLE books_shelves (
    id      INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name    TEXT NOT NULL COLLATE NOCASE,
    UNIQUE (user_id, name)
);
CREATE TABLE books_shelf_books (
    shelf_id INTEGER NOT NULL REFERENCES books_shelves(id) ON DELETE CASCADE,
    book_id  INTEGER NOT NULL REFERENCES books_books(id) ON DELETE CASCADE,
    added_at INTEGER NOT NULL DEFAULT (unixepoch()),
    PRIMARY KEY (shelf_id, book_id)
) WITHOUT ROWID;
CREATE INDEX books_shelf_books_book ON books_shelf_books(book_id);

-- Words to search by; rowid is the book's id. Accents are ignored.
CREATE VIRTUAL TABLE books_fts USING fts5(
    title, authors, series, isbn,
    tokenize = "unicode61 remove_diacritics 2",
    prefix = '2 3 4'
);
CREATE TRIGGER books_books_ad AFTER DELETE ON books_books BEGIN
    DELETE FROM books_fts WHERE rowid = old.id;
END;
