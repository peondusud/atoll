-- The folder a make of Atoll's own view made, and the folder each disk held at the name its removal removed, by their
-- inodes (specs.md §9, §21.2): view_holders has a row for an operation `mkdir` too, its one disk and the inode of the
-- folder it made there, and for an operation `rmdir`, one for each disk that held the folder, with the inode of the
-- folder that disk held at the name, written before the view removes it there. A pass takes away from a disk the view
-- could not remove it from only that folder, and the entry with it only where the entry records it; a folder made
-- since at that name, by a user or by the view, stays (the maintainer's remedy of 2026-12-08, "keyed-left", flaw 54's
-- form left and observation 13 of conformance/models/README.md). folder_key stays NULL until the writer looked at the
-- folder, and for a disk it held no handle on with nothing to know it by. A make or a removal from before this migration
-- has no row, and is read as before it: the removal's left folders, by the catalog's entries.

-- The view's folder operations at a name and onto a name, which a removal with no handle on a disk reads the folder it
-- keys there from: the one the last of them put there, unless a later one took it away (catalog.ViewLeftKey).
CREATE INDEX view_ops_folders ON view_ops(lpath) WHERE folder = 1;
CREATE INDEX view_ops_folders_to ON view_ops(lpath2) WHERE folder = 1 AND lpath2 IS NOT NULL;
