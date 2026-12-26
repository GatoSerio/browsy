-- clients: what a person may use: the web app and the apps ('all'), the
-- web app only ('web') or the apps only ('apps'). Admins can always use both.
ALTER TABLE users ADD COLUMN clients TEXT NOT NULL DEFAULT 'all' CHECK (clients IN ('all', 'web', 'apps'));
-- show_homes: an admin sees the folder with everyone's home folders.
ALTER TABLE users ADD COLUMN show_homes INTEGER NOT NULL DEFAULT 0;

-- A grant a person made by sharing a folder of their own home folder with
-- someone (NULL: set by an admin). Removed with that person.
ALTER TABLE grants ADD COLUMN shared_by INTEGER REFERENCES users(id) ON DELETE CASCADE;

-- How a folder opened to a person is named at their top level (beside their
-- own files and the disks), chosen once so it doesn't change when the owner
-- renames it, and whether they took it off their top level.
CREATE TABLE shared_names (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    disk    TEXT NOT NULL,
    path    TEXT NOT NULL,
    name    TEXT NOT NULL,
    hidden  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, disk, path)
);
