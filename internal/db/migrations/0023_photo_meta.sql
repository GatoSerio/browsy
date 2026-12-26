-- When and where each photo was taken, read from its EXIF once and kept
-- until the file changes (size or time), for the photo timeline and map.
CREATE TABLE photo_meta (
    disk   TEXT NOT NULL,
    path   TEXT NOT NULL,
    size   INTEGER NOT NULL,
    mtime  INTEGER NOT NULL,           -- unix seconds
    taken  TEXT NOT NULL DEFAULT '',   -- "2024-05-01T12:30:05", local time where taken; '' if the photo doesn't say
    lat    REAL,
    lon    REAL,
    PRIMARY KEY (disk, path)
) WITHOUT ROWID;
