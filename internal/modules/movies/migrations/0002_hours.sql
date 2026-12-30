-- When a person may watch: spans of the week, JSON. No row: always.
CREATE TABLE movies_hours (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    spans   TEXT NOT NULL,
    zone    TEXT NOT NULL                -- the clock they are by: "Europe/Lisbon"
);
