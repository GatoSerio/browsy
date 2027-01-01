-- Contacts: each person's address books, synced over CardDAV and shown in the
-- web app. They are kept as calendars are (0029_calendars.sql), in tables with
-- the same columns (internal/api/shelf.go). A contact is the vCard text the app
-- sent, byte for byte.
CREATE TABLE address_books (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    slug        TEXT NOT NULL,
    name        TEXT NOT NULL,
    color       TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    sort_order  INTEGER NOT NULL DEFAULT 0,
    components  TEXT NOT NULL DEFAULT 'VCARD',
    sync        INTEGER NOT NULL DEFAULT 1,
    sync_floor  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    UNIQUE (owner_id, slug)
);

CREATE TABLE contacts (
    id        INTEGER PRIMARY KEY,
    book_id   INTEGER NOT NULL REFERENCES address_books(id) ON DELETE CASCADE,
    name      TEXT NOT NULL,              -- the last part of its address ("….vcf")
    uid       TEXT NOT NULL,
    component TEXT NOT NULL,              -- VCARD, or GROUP for a group of contacts
    data      TEXT NOT NULL,
    etag      TEXT NOT NULL,
    info      TEXT NOT NULL,              -- what it says, without the picture, as JSON (vcard.Info)
    modified  INTEGER NOT NULL,
    sync      INTEGER NOT NULL,
    UNIQUE (book_id, name),
    UNIQUE (book_id, uid)
);
CREATE INDEX contacts_sync ON contacts (book_id, sync);

CREATE TABLE contact_tombstones (
    book_id INTEGER NOT NULL REFERENCES address_books(id) ON DELETE CASCADE,
    name    TEXT NOT NULL,
    sync    INTEGER NOT NULL,
    PRIMARY KEY (book_id, name)
);

CREATE TABLE address_book_shares (
    id         INTEGER PRIMARY KEY,
    book_id    INTEGER NOT NULL REFERENCES address_books(id) ON DELETE CASCADE,
    user_id    INTEGER REFERENCES users(id) ON DELETE CASCADE,
    group_id   INTEGER REFERENCES groups(id) ON DELETE CASCADE,
    access     TEXT NOT NULL CHECK (access IN ('read', 'write')),
    created_at INTEGER NOT NULL,
    CHECK ((user_id IS NULL) != (group_id IS NULL)),
    UNIQUE (book_id, user_id),
    UNIQUE (book_id, group_id)
);

-- Contacts that look like one person and aren't, by who said so.
CREATE TABLE contacts_apart (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    a       TEXT NOT NULL, -- their UIDs, a < b
    b       TEXT NOT NULL,
    PRIMARY KEY (user_id, a, b)
) WITHOUT ROWID;

-- What a device wants to be told of with Browsy closed: what is new (Movies),
-- and the reminders of the calendar, on the clock of where it is.
ALTER TABLE push_devices ADD COLUMN notices INTEGER NOT NULL DEFAULT 1;
ALTER TABLE push_devices ADD COLUMN remind INTEGER NOT NULL DEFAULT 0;
ALTER TABLE push_devices ADD COLUMN zone TEXT NOT NULL DEFAULT '';
ALTER TABLE push_devices ADD COLUMN lang TEXT NOT NULL DEFAULT '';
ALTER TABLE push_devices ADD COLUMN hidden TEXT NOT NULL DEFAULT '[]'; -- calendars it isn't reminded of, by id

-- Reminders sent lately, so that a restart of Browsy doesn't repeat them.
CREATE TABLE reminded (
    what TEXT PRIMARY KEY,
    at   INTEGER NOT NULL
);
