-- Where each person is in each file: a book and its audiobook go on apart.
CREATE TABLE books_places (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    file_id    INTEGER NOT NULL REFERENCES books_files(id) ON DELETE CASCADE,
    at         INTEGER NOT NULL,        -- EPUB: chapter, from 0; PDF: page, from 1; audiobook: seconds
    frac       REAL NOT NULL DEFAULT 0, -- EPUB: how far into the chapter, 0 to 1
    progress   REAL NOT NULL,           -- of the whole, 0 to 1
    finished   INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,        -- unix milliseconds
    PRIMARY KEY (user_id, file_id)
) WITHOUT ROWID;
CREATE INDEX books_places_file ON books_places(file_id);
