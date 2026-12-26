-- Sessions: when the password was last given in it (login or a
-- confirmation), and when it was last used, for the list of devices.
ALTER TABLE sessions ADD COLUMN confirmed_at TIMESTAMP;
ALTER TABLE sessions ADD COLUMN last_seen TIMESTAMP;
-- The last authenticator time step accepted, so a code works only once.
ALTER TABLE users ADD COLUMN totp_last INTEGER NOT NULL DEFAULT 0;
