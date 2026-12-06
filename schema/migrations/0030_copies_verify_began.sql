-- When the read that last verified each copy began, at most (specs.md §9, §16): a mismatch a scrub finds is rot only
-- when that read began at least a second and the disk's time precision after the copy's change time, as an edit made
-- since then moved that time; sooner, the edit may carry the row's times, and the file is a conflict, every version kept
-- (racy-conflict, the maintainer's choice of 2026-12-05). Set with verified_ns, and kept when a copy turns corrupt,
-- for a repair that takes it again to read the same. NULL for a row from before this migration, read as before it:
-- rot on a disk whose time precision is finer than a second.
ALTER TABLE copies ADD COLUMN verify_began_ns INTEGER;

-- When the read of the copy the scrub of a disk stopped in began, so that the scrub that resumes it records that time.
-- NULL for a row from before this migration: that scrub reads the copy again from its first chunk.
ALTER TABLE scrub_cursor ADD COLUMN began_ns INTEGER;
