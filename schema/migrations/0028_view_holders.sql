-- The disks that held a folder when Atoll's own view journaled its rename (specs.md §9, §21.2): one row for each, in
-- the transaction that journals the rename. A disk that held none of that folder never follows the rename, in any of
-- a pass's checks: a folder a user made at the old name there after the view journaled it is theirs, not one that
-- missed it (the maintainer's remedy of 2026-12-04, "Journal the holders"). A folder's rename from before this
-- migration has no row here, and is read as before it, every disk that holds the folder by the catalog's entries.
-- view_ops keeps its rows for good, so a row here never outlives its rename.
CREATE TABLE view_holders(
  view_op_id INTEGER NOT NULL REFERENCES view_ops(id),
  disk_id    TEXT NOT NULL,
  PRIMARY KEY (view_op_id, disk_id)
) STRICT, WITHOUT ROWID;
