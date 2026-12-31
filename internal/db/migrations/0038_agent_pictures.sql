-- Whether an agent may be shown small pictures of the person's files.
ALTER TABLE agents ADD COLUMN pictures INTEGER NOT NULL DEFAULT 0;
