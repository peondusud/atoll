-- The copies of a disk by when they were last verified (specs.md §9, §16; the maintainer, 2026-12-12): the scrub reads
-- those due a page at a time, the copies never verified first, by file, then the others by that time, then by file,
-- each page from past the last copy the one before gave, by a seek of this index. The table keeps its rows by file
-- and disk (WITHOUT ROWID), so each entry ends with its file, in the order the pages read. Without it each page read
-- every copy of the disk and sorted those due: a whole scrub of a disk of 50,000 copies read some 25 million rows.
-- Partial, of the copies the scrub reads, ok or surplus: no query of another kind takes it, as SQLite, with no
-- statistics, would take it for any read of the copies of a disk.
CREATE INDEX copies_scrub ON copies(disk_id, verified_ns) WHERE state IN ('ok', 'surplus');
