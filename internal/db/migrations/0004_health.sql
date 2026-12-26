-- Disk health (SMART) and usage history, alerts (phase 3).

-- Latest full report per disk, so a restart shows the last known state.
CREATE TABLE health_latest (
    disk       TEXT PRIMARY KEY,
    checked_at TIMESTAMP NOT NULL,
    report     TEXT NOT NULL              -- JSON
);

-- One row per check, for history charts. Kept for a year.
CREATE TABLE health_samples (
    disk          TEXT NOT NULL,
    at            INTEGER NOT NULL,        -- unix seconds
    status        TEXT NOT NULL,
    temp          INTEGER,
    power_on_hours INTEGER,
    reallocated   INTEGER,
    pending       INTEGER,
    uncorrectable INTEGER,
    crc_errors    INTEGER,
    PRIMARY KEY (disk, at)
);

-- Used space once a day (the last value of the day wins).
CREATE TABLE usage_samples (
    disk  TEXT NOT NULL,
    day   TEXT NOT NULL,                   -- YYYY-MM-DD (UTC)
    used  INTEGER NOT NULL,
    total INTEGER NOT NULL,
    PRIMARY KEY (disk, day)
);

-- What was last alerted, so each problem is sent once (and its recovery once).
CREATE TABLE alert_state (
    disk       TEXT NOT NULL,
    key        TEXT NOT NULL,              -- health|usage|temp|mount
    level      INTEGER NOT NULL,           -- 0 ok, 1 warning, 2 critical
    detail     TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMP NOT NULL,
    PRIMARY KEY (disk, key)
);

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL                    -- JSON
);
