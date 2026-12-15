-- When the look that gave each copy the change time its row holds began, the time the kernel stamps a write with then
-- (specs.md §9, §15.4): a change of the copy whose change time is not later than that look is no user's, as a write
-- after the look is stamped after it while the clock is right; it is a conflict, both versions kept. A pass's look
-- before it reads a copy it decides changed writes it, and a rebuild's, which takes the later of the clock and the
-- newest time the old catalog saw (flaws 94 and 95 of conformance/models/README.md, the maintainer's remedies "the
-- look's time" and "keep the time", 2026-12-15). NULL for a row from before this migration, and for one no look gave
-- its change time, as a copy Atoll wrote: read as before it, the row's change time alone the bound.
ALTER TABLE copies ADD COLUMN looked_ns INTEGER;
