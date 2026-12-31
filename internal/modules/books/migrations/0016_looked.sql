-- What was found on the internet about each book, for each person who had
-- them looked up: kept until they save it.
CREATE TABLE books_looked (
    id        INTEGER PRIMARY KEY AUTOINCREMENT, -- another each time it is looked up
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    book_id   INTEGER NOT NULL REFERENCES books_books(id) ON DELETE CASCADE,
    found     TEXT NOT NULL,                     -- JSON: what could be changed (suggestion); [] once it is saved
    known     INTEGER NOT NULL,                  -- a catalogue surely has it
    error     TEXT NOT NULL DEFAULT '',          -- why it couldn't be saved
    looked_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (user_id, book_id)
);
