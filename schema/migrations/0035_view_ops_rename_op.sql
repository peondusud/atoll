-- The operation of ops a rename of a file through Atoll's own view runs under, and the rename of a replacement
-- (specs.md §9, §17.1, §21.2; the maintainer, 2026-12-10): a rename, whose id names the place in <workdir>/tmp/,
-- <id>.part, the file's old name goes through on a disk whose driver has no RENAME_NOREPLACE, as ntfs-3g and
-- lowntfs-3g, as the old name of a rename of Atoll's own does. Without it that rename was a link, a look at the old
-- name, then an unlink of it, which removed, in silence, a file a program saved at that name between the two. A column
-- of its own: op_id is, of a replacement, the move to the trash of the copy it replaces, whose id that move's own
-- reprise reads its place in tmp/ by. NULL: the rename runs under none, as on a driver that has the flag, as a
-- folder's, and as every row from before this migration.
ALTER TABLE view_ops ADD COLUMN rename_op_id INTEGER REFERENCES ops(id)
  CHECK (rename_op_id IS NULL OR (kind IN ('rename', 'replace') AND folder = 0));

-- Whose operation of ops is the view's: a reprise of a command or of the daemon asks it of each it would resolve.
CREATE UNIQUE INDEX view_ops_by_rename_op ON view_ops(rename_op_id) WHERE rename_op_id IS NOT NULL;
