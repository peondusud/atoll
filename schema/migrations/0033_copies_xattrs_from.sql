-- The disk whose copy of the same file holds the set of user. extended attributes a copy is owed (specs.md §9, §21.2):
-- a pass that gave the set Atoll's own view changed on one copy to the others could not write to this copy's disk,
-- away or read-only then. A later pass that can gives it the set that copy holds then, as it gave the others, and
-- clears it; so does one that gives it another set, or gives the set of this copy itself to the others. NULL: the copy
-- is owed nothing, as every row from before this migration, whose copies keep their own set (the limit this lifts).
-- A disk taken out of the pool takes what is owed from it with it.
ALTER TABLE copies ADD COLUMN xattrs_from TEXT REFERENCES disks(id) ON DELETE SET NULL;

-- The copies owed a set, few, which each pass reads.
CREATE INDEX copies_xattrs_from ON copies(file_id, disk_id) WHERE xattrs_from IS NOT NULL;
