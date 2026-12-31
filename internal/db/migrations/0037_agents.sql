-- Keys people gave to AI agents (MCP). Only their hash is kept.
CREATE TABLE agents (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    hash       TEXT NOT NULL UNIQUE,
    areas      TEXT NOT NULL,             -- the parts of Browsy it is let into: "music,books"
    created_at INTEGER NOT NULL,
    last_used  INTEGER
);
CREATE INDEX agents_user ON agents(user_id);

-- What agents would change, for the person to say yes or no to.
CREATE TABLE suggestions (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_id   INTEGER NOT NULL,          -- its key, which may be gone
    agent      TEXT NOT NULL,             -- and its name then
    module     TEXT NOT NULL,
    kind       TEXT NOT NULL,             -- as the module names it
    title      TEXT NOT NULL,
    why        TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX suggestions_user ON suggestions(user_id, id);
CREATE TABLE suggestion_items (
    id            INTEGER PRIMARY KEY,
    suggestion_id INTEGER NOT NULL REFERENCES suggestions(id) ON DELETE CASCADE,
    key           TEXT NOT NULL,          -- the thing, as the module knows it
    changes       TEXT NOT NULL,          -- JSON: [{field, from, to}]
    name          TEXT NOT NULL,
    by_whom       TEXT NOT NULL DEFAULT '',
    disk          TEXT NOT NULL,
    path          TEXT NOT NULL,
    why           TEXT NOT NULL DEFAULT '',
    state         TEXT NOT NULL DEFAULT 'new', -- 'new', 'done', 'no', 'undone'
    failed        TEXT NOT NULL DEFAULT '',    -- why the last try didn't work
    was           TEXT NOT NULL DEFAULT '',    -- what the module needs to undo it
    changed_at    INTEGER NOT NULL
);
CREATE INDEX suggestion_items_of ON suggestion_items(suggestion_id);
CREATE INDEX suggestion_items_key ON suggestion_items(key);
