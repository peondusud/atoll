-- Whether the copy is the one atoll trash restore put back in place that no pass has taken in since (specs.md §9,
-- §15.4, §17.4): beside a change of another copy that would be a modification, its own content, of another size or as
-- a read gives it, makes the file a conflict, every version kept where it is, as a change of its user's would. The
-- restore in place sets it as it records the copy, and so does its reprise; the first pass that walks the copy's disk,
-- its look reaching the copy, clears it once it has decided the file, every disk of its copies looked at; a read that
-- verifies the copy never does (flaw 104 of conformance/models/README.md, the maintainer's remedies "restore-decided"
-- and its first pass, 2026-12-17). 0 for a row from before this migration. Few rows hold it at once: a pass reads
-- them through their partial index.
ALTER TABLE copies ADD COLUMN restored INTEGER NOT NULL DEFAULT 0 CHECK (restored IN (0, 1));

CREATE INDEX copies_restored ON copies(file_id, disk_id) WHERE restored = 1;
