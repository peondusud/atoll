package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// QueuedDeletion is the trash job of a deletion, queued for a copy of a file on a disk.
type QueuedDeletion struct {
	FileID      int64
	Disk        string
	ThroughView bool
}

// QueuedDeletions gives the trash jobs of deletions still queued, by disk, then by file.
func QueuedDeletions(ctx context.Context, db *sql.DB) ([]QueuedDeletion, error) {
	rows, err := db.QueryContext(ctx, "SELECT file_id, dst_disk, payload FROM jobs WHERE kind = 'trash' AND state = ? AND reason = 'deleted' ORDER BY dst_disk, file_id", JobQueued)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []QueuedDeletion
	for rows.Next() {
		var q QueuedDeletion
		var payload sql.NullString
		if err := rows.Scan(&q.FileID, &q.Disk, &payload); err != nil {
			return nil, fmt.Errorf("read: %w", err)
		}
		var job TrashJob
		if err := job.readPayload(payload); err != nil {
			return nil, err
		}
		q.ThroughView = job.ThroughView
		list = append(list, q)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return list, nil
}

// DropDeletedCopy drops, with its trash job, the copy of a file deleted on a disk failed or taken out of the pool, which
// no job can reach; the file goes once no copy of it is left, its name free. Nothing is written on any disk: the copy
// stays on that disk as it is (specs.md §15.4; the maintainer's remedy of 2026-12-12, "gone with its disk, deletions
// too", flaw 82 of conformance/models/README.md). A job that ended meanwhile leaves everything as it is. It says
// whether it dropped the copy.
func DropDeletedCopy(ctx context.Context, db *sql.DB, fileID int64, disk string) (dropped bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	res, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? AND state = ? AND reason = 'deleted'", fileID, disk, JobQueued)
	if err != nil {
		return false, fmt.Errorf("job: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, fmt.Errorf("job: %w", err)
	} else if n == 0 {
		return false, tx.Commit() //nolint:wrapcheck // nothing was written
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM copies WHERE file_id = ? AND disk_id = ?", fileID, disk); err != nil {
		return false, fmt.Errorf("copy: %w", err)
	}
	if err := dropFileIfEmpty(ctx, tx, fileID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return true, nil
}

// ForgetSentByView removes the row of a copy that an operation of the view sent to the trash of its disk, by its
// inode, with the trash jobs of that copy, and its file if that was its last copy, as a move of a pass's own to that
// trash would have done (flaw 163 of conformance/models/README.md, the maintainer's remedy of 2026-12-22, "its trash
// counts"; specs.md §21.2). A row that no longer has that inode is left as it is. It says whether it removed the row.
func ForgetSentByView(ctx context.Context, db *sql.DB, fileID int64, disk, fileKey string) (forgot bool, err error) {
	err = inTransaction(ctx, db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM copies AS c WHERE c.file_id = ?1 AND c.disk_id = ?2 AND c.file_key = ?3 AND "+notRunningPending, fileID, disk, fileKey)
		if err != nil {
			return fmt.Errorf("copy: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err //nolint:wrapcheck // nothing was written
		}
		forgot = true
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ?", fileID, disk); err != nil {
			return fmt.Errorf("job: %w", err)
		}
		return dropFileIfEmpty(ctx, tx, fileID)
	})
	return forgot, err
}

func EndConflictOfOneVersion(ctx context.Context, db *sql.DB, nowNS, fileID int64) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		var sizes, verified int64
		err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT c.size), count(c.verified_ns) FROM copies c JOIN files f ON f.id = c.file_id
			WHERE c.file_id = ? AND (f.state = 'conflict' OR f.conflict_held)`, fileID).Scan(&sizes, &verified)
		if err != nil {
			return fmt.Errorf("copies: %w", err)
		}
		if sizes != 1 {
			return nil
		}
		return applyFile(ctx, tx, nowNS, &FileChange{ID: fileID, DropHash: verified == 0, ClearConflict: true})
	})
}
