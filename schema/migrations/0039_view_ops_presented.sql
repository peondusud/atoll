-- The file of the catalog a replacement of Atoll's own view replaced: the one the view presented at the name it landed
-- on when it ran, its files.id, which no rename a pass decides since changes (specs.md §9, §21.2; flaw 148 of
-- conformance/models/README.md, the maintainer's remedy of 2026-12-21, "journal the file presented"). 0: what the view
-- presented there was no file of the catalog, but one it made or brought there itself, looked at on its disk. NULL: any
-- other operation, and a replacement from before this migration, which a pass reads from the journal and the catalog as
-- before. No reference to files: the file may be gone when a pass reads the row.
ALTER TABLE view_ops ADD COLUMN presented_id INTEGER
  CHECK (presented_id IS NULL OR (presented_id >= 0 AND kind = 'replace'));
