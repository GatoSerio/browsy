-- A Kobo that syncs. key is a hash of its app password.
CREATE TABLE books_kobos (
    id      INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key     TEXT NOT NULL UNIQUE,
    seq     INTEGER NOT NULL DEFAULT 0, -- number of the last answer with something new
    seen_at INTEGER NOT NULL
);
CREATE INDEX books_kobos_user ON books_kobos(user_id);
-- The shelves each person has on their Kobos.
CREATE TABLE books_kobo_shelves (
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    shelf_id INTEGER NOT NULL REFERENCES books_shelves(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, shelf_id)
) WITHOUT ROWID;
CREATE INDEX books_kobo_shelves_shelf ON books_kobo_shelves(shelf_id);
-- What each Kobo was told of. A book or shelf that is gone leaves its row
-- until the Kobo knows.
CREATE TABLE books_kobo_items (
    id       INTEGER PRIMARY KEY,
    kobo_id  INTEGER NOT NULL REFERENCES books_kobos(id) ON DELETE CASCADE,
    uuid     TEXT NOT NULL UNIQUE,     -- its name there
    shelf    INTEGER NOT NULL,         -- 1: a shelf, 0: a book
    book_id  INTEGER REFERENCES books_books(id) ON DELETE SET NULL,
    shelf_id INTEGER REFERENCES books_shelves(id) ON DELETE SET NULL,
    print    TEXT NOT NULL,            -- of what was sent, to know when it changes
    first    INTEGER NOT NULL,         -- the answer (seq) that brought it
    seq      INTEGER NOT NULL,         -- the last one about it
    state    INTEGER NOT NULL DEFAULT 0 -- 0 there, 1 taken off, 2 deleted on the Kobo by its owner
);
CREATE INDEX books_kobo_items_kobo ON books_kobo_items(kobo_id);
CREATE INDEX books_kobo_items_book ON books_kobo_items(book_id);
CREATE INDEX books_kobo_items_shelf ON books_kobo_items(shelf_id);
