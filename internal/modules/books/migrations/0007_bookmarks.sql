-- Places each person marked, in a file. at and frac are as in books_places.
CREATE TABLE books_bookmarks (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    file_id    INTEGER NOT NULL REFERENCES books_files(id) ON DELETE CASCADE,
    at         INTEGER NOT NULL,
    frac       REAL NOT NULL DEFAULT 0,
    label      TEXT NOT NULL,            -- the text there, the page or the chapter
    note       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX books_bookmarks_file ON books_bookmarks(file_id, user_id);
