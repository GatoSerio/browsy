-- The module (its ID) that is all a person may use of Browsy; '' for no such
-- limit. It wins over clients. Admins ignore it.
ALTER TABLE users ADD COLUMN only_module TEXT NOT NULL DEFAULT '';
