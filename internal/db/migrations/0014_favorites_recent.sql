-- Favorites: files and folders a person starred (in Browsy or the Nextcloud apps).
CREATE TABLE favorites (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk       TEXT NOT NULL,
    path       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, disk, path)
);

-- Recent: files a person opened, uploaded or edited lately (the last 100 each).
CREATE TABLE recent (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk    TEXT NOT NULL,
    path    TEXT NOT NULL,
    action  TEXT NOT NULL CHECK (action IN ('opened', 'uploaded', 'edited')),
    at      INTEGER NOT NULL,
    PRIMARY KEY (user_id, disk, path)
);
CREATE INDEX recent_user_at ON recent(user_id, at DESC);
