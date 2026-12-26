-- Calendars: each person's own, synced with calendar apps over CalDAV and
-- shown in the web app. An event (or task) is kept as the iCalendar text
-- the app sent, byte for byte, so its ETag stays right.
CREATE TABLE calendars (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    slug        TEXT NOT NULL,              -- its name in CalDAV addresses
    name        TEXT NOT NULL,
    color       TEXT NOT NULL DEFAULT '',   -- #rrggbb
    description TEXT NOT NULL DEFAULT '',
    sort_order  INTEGER NOT NULL DEFAULT 0,
    components  TEXT NOT NULL DEFAULT 'VEVENT,VTODO',
    -- Counts changes: the sync token and CTag apps compare to fetch only
    -- what changed. sync_floor: tokens below it are too old to answer
    -- (their deletions are forgotten), so the app starts over.
    sync        INTEGER NOT NULL DEFAULT 1,
    sync_floor  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    UNIQUE (owner_id, slug)
);

CREATE TABLE calendar_objects (
    id          INTEGER PRIMARY KEY,
    calendar_id INTEGER NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,              -- the last part of its address ("….ics")
    uid         TEXT NOT NULL,
    component   TEXT NOT NULL,              -- VEVENT or VTODO
    data        TEXT NOT NULL,
    etag        TEXT NOT NULL,
    -- When it happens, in Unix seconds, for asking a time range. Wider than
    -- exact (a day on each side); range_end NULL: no end (it repeats with
    -- no end, or it's a task without dates).
    range_start INTEGER,
    range_end   INTEGER,
    modified    INTEGER NOT NULL,
    sync        INTEGER NOT NULL,           -- the calendar's count when it last changed
    UNIQUE (calendar_id, name),
    UNIQUE (calendar_id, uid)
);
CREATE INDEX calendar_objects_sync ON calendar_objects (calendar_id, sync);

-- What was deleted, so apps that sync by token hear about it.
CREATE TABLE calendar_tombstones (
    calendar_id INTEGER NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    sync        INTEGER NOT NULL,
    PRIMARY KEY (calendar_id, name)
);

-- A calendar shared with a person or a group, to look at or to change.
CREATE TABLE calendar_shares (
    id          INTEGER PRIMARY KEY,
    calendar_id INTEGER NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
    user_id     INTEGER REFERENCES users(id) ON DELETE CASCADE,
    group_id    INTEGER REFERENCES groups(id) ON DELETE CASCADE,
    access      TEXT NOT NULL CHECK (access IN ('read', 'write')),
    created_at  INTEGER NOT NULL,
    CHECK ((user_id IS NULL) != (group_id IS NULL)),
    UNIQUE (calendar_id, user_id),
    UNIQUE (calendar_id, group_id)
);

-- Read-only subscription links (Outlook and others subscribe to an .ics
-- address). One per calendar; a new one replaces it.
CREATE TABLE calendar_links (
    calendar_id INTEGER PRIMARY KEY REFERENCES calendars(id) ON DELETE CASCADE,
    token       TEXT NOT NULL UNIQUE,
    created_at  INTEGER NOT NULL,
    fetched_at  INTEGER
);
