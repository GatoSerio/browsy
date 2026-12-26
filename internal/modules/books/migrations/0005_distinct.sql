-- Books that look the same, and someone said they aren't. a < b.
CREATE TABLE books_distinct (
    a INTEGER NOT NULL REFERENCES books_books(id) ON DELETE CASCADE,
    b INTEGER NOT NULL REFERENCES books_books(id) ON DELETE CASCADE,
    PRIMARY KEY (a, b)
) WITHOUT ROWID;
CREATE INDEX books_distinct_b ON books_distinct(b);
