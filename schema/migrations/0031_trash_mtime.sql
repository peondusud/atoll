-- The modification time of the file an entry of the trash holds, at its disk's own precision (specs.md §9, §17): the
-- one its move to the trash compared it with, its copy's row's, or the one a catalog rebuild found. A restore, a purge
-- and their reprises know the entry by its inode, its size and that time, so that a file that took the inode number of
-- an entry gone, or one written in the trash since, is never taken for it (the maintainer's choice of 2026-12-05, a
-- column noted for format version 2, made a migration of version 1). NULL for an entry from before this migration, for
-- a link of the link guard, whose move knew it by its inode alone, and for the chunks of a repair: known by its inode
-- alone, as before.
ALTER TABLE trash ADD COLUMN mtime_ns INTEGER;
