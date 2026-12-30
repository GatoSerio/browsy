-- Browsers that show notices from Browsy, also when it is closed. One goes
-- with the login it was turned on in, so that nobody else at that device
-- reads them after a logout.
CREATE TABLE push_devices (
    endpoint   TEXT PRIMARY KEY,          -- where its notices go
    session    TEXT NOT NULL REFERENCES sessions(token_hash) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    p256dh     TEXT NOT NULL,             -- its key and secret, to seal them with
    auth       TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX push_devices_user ON push_devices(user_id);
CREATE INDEX push_devices_session ON push_devices(session);
