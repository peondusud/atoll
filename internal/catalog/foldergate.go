package catalog

import (
	"context"
	"database/sql"
	"fmt"
)

// The gate of a folder's rename through Atoll's own view (specs.md §21.2; the maintainer, 2026-12-09): what the
// catalog and the view's journal say waits at or below a name holds the rename back.

const (
	// What waits at or below a name: by its file's path, a copy whose clock runs, that sits behind a rename, or that is
	// stale; by where it sits, a copy behind a rename; a job queued or running of a file there that renames or removes
	// a copy. Each a seek in an index (specs.md §26).
	folderWaitsSQL = `
		SELECT EXISTS(
			SELECT 1 FROM files f JOIN copies c ON c.file_id = f.id
			WHERE (f.lpath = ?1 OR (f.lpath >= ?2 AND f.lpath < ?3))
				AND (c.gone_ns IS NOT NULL OR c.old_lpath IS NOT NULL OR c.state = 'stale')
				AND c.disk_id NOT IN (SELECT id FROM disks WHERE state IN ('failed', 'retired')))
		OR EXISTS(SELECT 1 FROM disks WHERE state NOT IN ('failed', 'retired') AND EXISTS(SELECT 1 FROM copies o WHERE o.disk_id = disks.id AND o.old_lpath = ?1))
		OR EXISTS(SELECT 1 FROM disks WHERE state NOT IN ('failed', 'retired') AND EXISTS(SELECT 1 FROM copies o WHERE o.disk_id = disks.id AND o.old_lpath >= ?2 AND o.old_lpath < ?3))
		OR EXISTS(
			SELECT 1 FROM files f JOIN jobs j ON j.file_id = f.id
			WHERE (f.lpath = ?1 OR (f.lpath >= ?2 AND f.lpath < ?3))
				AND j.kind IN ('rename', 'trash') AND j.state IN ('queued', 'running')
				AND j.dst_disk NOT IN (SELECT id FROM disks WHERE state IN ('failed', 'retired')))`
	// The folder jobs queued or running, as allFolderJobsSQL reads them.
	folderJobsOpenSQL = `
		SELECT id, payload FROM jobs WHERE kind = 'rename' AND file_id IS NULL AND state IN ('queued', 'running')
			AND dst_disk NOT IN (SELECT id FROM disks WHERE state IN ('failed', 'retired'))`
	// The names of the operations of the view no pass has taken in, as openViewOpsSQL reads them.
	viewOpsOpenNamesSQL = "SELECT lpath, COALESCE(lpath2, x'') FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone'"
)

// FolderWaits says whether anything waits at or below any of the names, as the catalog and the view's journal say,
// all read at once: an operation of the view no pass has taken in, at, below or above one of them, not undone; a copy
// there, by its file's path or where it sits, whose clock runs (a change a walk found, not yet decided), that sits
// behind a rename, or that is stale; a job queued or running of a file there that renames or removes a copy; or a
// folder job from or to a name at, below or above one of them. A copy yet to make, and its job, does not count: the
// job finds its file's path when it runs (specs.md §14.1). Nor does a copy or a job on a disk failed or out of the
// pool, which no pass reads or changes again (specs.md §18, §21.2; the maintainer's remedy of 2026-12-20, "a lost disk
// holds no folder", observation 34 of conformance/models/README.md): before, it held its folder back for good.
func FolderWaits(ctx context.Context, db *sql.DB, names ...string) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	return folderWaits(ctx, tx, names...)
}

// BeginFolderRename journals the view's rename of a folder, planned, once its gate lets it through (specs.md §21.2):
// gate is told whether anything waits at or below either name (FolderWaits) and, when nothing does, the disks that
// hold a copy or an entry below the folder (DisksBelow); what it answers but nil is returned as it is, and nothing
// is journaled. The gate's look and the journal's row are one transaction, and a transaction of the catalog holds
// every other writer out from its start: what another process records of those names, it records before, where the
// gate reads it, or after, where its own transaction reads the rename's row (ErrViewHolds). gate runs with the
// catalog held: it waits for nothing.
func BeginFolderRename(ctx context.Context, db *sql.DB, v *ViewOp, gate func(waits bool, below []string) error) error {
	v.State = OpPlanned
	var refused error
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		waits, err := folderWaits(ctx, tx, v.Path, v.Path2)
		if err != nil {
			return err
		}
		var below []string
		if !waits {
			if below, err = DisksBelow(ctx, tx, v.Path, ""); err != nil {
				return err
			}
		}
		if refused = gate(waits, below); refused != nil {
			return refused
		}
		return insertViewOp(ctx, tx, v)
	})
	switch {
	case refused != nil:
		return refused
	case err != nil:
		return fmt.Errorf("%q: %w", v.Path, err)
	}
	return nil
}

// folderWaits is FolderWaits in a transaction.
func folderWaits(ctx context.Context, tx *sql.Tx, names ...string) (bool, error) {
	ops, err := queryAll(ctx, tx, func(rows *sql.Rows) ([2]string, error) {
		var path, path2 []byte
		err := rows.Scan(&path, &path2)
		return [2]string{string(path), string(path2)}, err //nolint:wrapcheck // queryAll says what failed
	}, viewOpsOpenNamesSQL)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	for _, op := range ops {
		if relatedTo(op[0], names) || relatedTo(op[1], names) {
			return true, nil
		}
	}
	for _, name := range names {
		lo, hi := folderRange(name)
		var waits bool
		if err := tx.QueryRowContext(ctx, folderWaitsSQL, []byte(name), lo, hi).Scan(&waits); err != nil {
			return false, fmt.Errorf("copies: %w", err)
		}
		if waits {
			return true, nil
		}
	}
	jobs, err := queryAll(ctx, tx, scanFolderJob, folderJobsOpenSQL)
	if err != nil {
		return false, fmt.Errorf("jobs: %w", err)
	}
	for _, j := range jobs {
		if relatedTo(j.From, names) || relatedTo(j.To, names) {
			return true, nil
		}
	}
	return false, nil
}

// relatedTo says whether a path is at, below or above one of the names, by whole components; an empty path names
// nothing.
func relatedTo(path string, names []string) bool {
	for _, name := range names {
		if path != "" && (pathAtOrBelow(path, name) || pathAtOrBelow(name, path)) {
			return true
		}
	}
	return false
}
