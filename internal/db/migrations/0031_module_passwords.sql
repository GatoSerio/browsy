-- An app password can open one module only (an e-reader: only the books).
-- '' opens everything. Those with a scope are hashed with it, so that code
-- that doesn't know scopes never takes one for a full password.
ALTER TABLE app_passwords ADD COLUMN scope TEXT NOT NULL DEFAULT '';
