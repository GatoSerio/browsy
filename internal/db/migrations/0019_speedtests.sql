-- Network tests a person chose to keep (the last 50 each).
CREATE TABLE speedtests (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    label      TEXT NOT NULL DEFAULT '',
    down_mbps  REAL NOT NULL,
    up_mbps    REAL NOT NULL,
    ping_ms    REAL NOT NULL,
    jitter_ms  REAL NOT NULL,
    client_ip  TEXT NOT NULL DEFAULT '',
    route      TEXT NOT NULL DEFAULT '',
    location   TEXT NOT NULL DEFAULT '', -- where, in words: coordinates from the browser, or a country from Cloudflare
    details    TEXT NOT NULL DEFAULT '{}' -- the rest, as JSON
);
CREATE INDEX speedtests_user ON speedtests(user_id, created_at DESC);
