-- Some apps (Subsonic's) prove that they know a password without sending it,
-- which only someone who can read it back can check. Such an app password is
-- kept here too, sealed with a key that lies beside the database, not in it.
ALTER TABLE app_passwords ADD COLUMN sealed TEXT NOT NULL DEFAULT '';
