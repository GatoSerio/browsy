-- Edit links: anyone with the link may edit the shared text file, live,
-- alongside everyone else who has it open (api/liveguest.go).
ALTER TABLE shares ADD COLUMN can_edit INTEGER NOT NULL DEFAULT 0;
