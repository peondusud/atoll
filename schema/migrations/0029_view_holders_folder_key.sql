-- Each holder's folder, by its inode, of a folder's rename of Atoll's own view (specs.md §9, §21.2): the inode of the
-- folder that holder held at the old name, written before the view renames it there, as view_ops.file_key names the
-- first holder's (flaw 19's remedy). What a holder holds below the old name in a folder of another inode, while it
-- holds that folder at the new name, was made there since, a user's, and stays where they made it: a disk that made the
-- rename never missed it (the maintainer's remedy of 2026-12-05, "holder-keys", flaw 42 of
-- conformance/models/README.md). NULL until the writer looked at that holder's folder, and for a row from before this
-- migration, read as before it.
ALTER TABLE view_holders ADD COLUMN folder_key TEXT;
