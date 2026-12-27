-- What each person read, and for how long, to add up a year.
CREATE TABLE books_finished (
    id      INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    book_id INTEGER REFERENCES books_books(id) ON DELETE SET NULL, -- NULL: no longer here, or read elsewhere
    title   TEXT NOT NULL,             -- these stay when the book goes
    authors TEXT NOT NULL,
    at      INTEGER NOT NULL           -- unix seconds
);
CREATE INDEX books_finished_user ON books_finished(user_id, at);
CREATE INDEX books_finished_book ON books_finished(book_id);
CREATE TABLE books_hours (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    hour    INTEGER NOT NULL,          -- hours since 1970, UTC
    read    INTEGER NOT NULL DEFAULT 0, -- seconds
    heard   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, hour)
) WITHOUT ROWID;
CREATE TABLE books_goals (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    year    INTEGER NOT NULL,
    books   INTEGER NOT NULL,
    PRIMARY KEY (user_id, year)
) WITHOUT ROWID;

INSERT INTO books_finished(user_id, book_id, title, authors, at)
SELECT p.user_id, b.id, b.title,
    coalesce((SELECT group_concat(name, ', ') FROM (SELECT a.name FROM books_book_authors ba JOIN books_authors a ON a.id = ba.author_id WHERE ba.book_id = b.id ORDER BY ba.pos)), ''),
    max(p.updated_at) / 1000
FROM books_places p JOIN books_files f ON f.id = p.file_id JOIN books_books b ON b.id = f.book_id
WHERE p.finished = 1 GROUP BY p.user_id, b.id;

-- Wherever it is finished: here, on a Kobo, or by saying so. Its other files,
-- and a copy of it, don't make it two.
CREATE TRIGGER books_places_end_i AFTER INSERT ON books_places WHEN NEW.finished = 1 BEGIN
    INSERT INTO books_finished(user_id, book_id, title, authors, at)
    SELECT NEW.user_id, b.id, b.title,
        coalesce((SELECT group_concat(name, ', ') FROM (SELECT a.name FROM books_book_authors ba JOIN books_authors a ON a.id = ba.author_id WHERE ba.book_id = b.id ORDER BY ba.pos)), ''),
        NEW.updated_at / 1000
    FROM books_files f JOIN books_books b ON b.id = f.book_id
    WHERE f.id = NEW.file_id AND NOT EXISTS (SELECT 1 FROM books_finished x
        WHERE x.user_id = NEW.user_id AND (x.book_id = b.id OR x.title = b.title) AND abs(x.at - NEW.updated_at / 1000) < 30 * 86400);
END;
CREATE TRIGGER books_places_end_u AFTER UPDATE ON books_places WHEN NEW.finished = 1 AND OLD.finished = 0 BEGIN
    INSERT INTO books_finished(user_id, book_id, title, authors, at)
    SELECT NEW.user_id, b.id, b.title,
        coalesce((SELECT group_concat(name, ', ') FROM (SELECT a.name FROM books_book_authors ba JOIN books_authors a ON a.id = ba.author_id WHERE ba.book_id = b.id ORDER BY ba.pos)), ''),
        NEW.updated_at / 1000
    FROM books_files f JOIN books_books b ON b.id = f.book_id
    WHERE f.id = NEW.file_id AND NOT EXISTS (SELECT 1 FROM books_finished x
        WHERE x.user_id = NEW.user_id AND (x.book_id = b.id OR x.title = b.title) AND abs(x.at - NEW.updated_at / 1000) < 30 * 86400);
END;
