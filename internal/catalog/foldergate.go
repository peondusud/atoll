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
				AND (c.gone_ns IS NOT NULL OR c.old_lpath IS NOT NULL OR c.state = 'stale'))
		OR EXISTS(SELECT 1 FROM disks WHERE EXISTS(SELECT 1 FROM copies o WHERE o.disk_id = disks.id AND o.old_lpath = ?1))
		OR EXISTS(SELECT 1 FROM disks WHERE EXISTS(SELECT 1 FROM copies o WHERE o.disk_id = disks.id AND o.old_lpath >= ?2 AND o.old_lpath < ?3))
		OR EXISTS(
			SELECT 1 FROM files f JOIN jobs j ON j.file_id = f.id
			WHERE (f.lpath = ?1 OR (f.lpath >= ?2 AND f.lpath < ?3))
				AND j.kind IN ('rename', 'trash') AND j.state IN ('queued', 'running'))`
	// The folder jobs queued or running, as allFolderJobsSQL reads them.
	folderJobsOpenSQL = "SELECT id, payload FROM jobs WHERE kind = 'rename' AND file_id IS NULL AND state IN ('queued', 'running')"
	// The names of the operations of the view no pass has taken in, as openViewOpsSQL reads them.
	viewOpsOpenNamesSQL = "SELECT lpath, COALESCE(lpath2, x'') FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone'"
)

// FolderWaits says whether anything waits at or below any of the names, as the catalog and the view's journal say,
// all read at once: an operation of the view no pass has taken in, at, below or above one of them, not undone; a copy
// there, by its file's path or where it sits, whose clock runs (a change a walk found, not yet decided), that sits
// behind a rename, or that is stale; a job queued or running of a file there that renames or removes a copy; or a
// folder job from or to a name at, below or above one of them. A copy yet to make, and its job, does not count: the
// job finds its file's path when it runs (specs.md §14.1).
func FolderWaits(ctx context.Context, db *sql.DB, names ...string) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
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
