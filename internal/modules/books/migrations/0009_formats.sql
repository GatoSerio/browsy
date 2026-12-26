-- What Browsy knows of a file besides its details (JSON): the tracks of an
-- audiobook that is a folder of MP3s (its path is the folder's), and
-- whether a comic is a RAR.
ALTER TABLE books_files ADD COLUMN extra TEXT NOT NULL DEFAULT '{}';
