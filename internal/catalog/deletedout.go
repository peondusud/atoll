package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// QueuedDeletion is the trash job of a deletion, queued for a copy of a file on a disk.
type QueuedDeletion struct {
	FileID int64
	Disk   string
}

// QueuedDeletions gives the trash jobs of deletions still queued, by disk, then by file.
func QueuedDeletions(ctx context.Context, db *sql.DB) ([]QueuedDeletion, error) {
	rows, err := db.QueryContext(ctx, "SELECT file_id, dst_disk FROM jobs WHERE kind = 'trash' AND state = ? AND reason = 'deleted' ORDER BY dst_disk, file_id", JobQueued)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []QueuedDeletion
	for rows.Next() {
		var q QueuedDeletion
		if err := rows.Scan(&q.FileID, &q.Disk); err != nil {
			return nil, fmt.Errorf("read: %w", err)
		}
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
// too", flaw 82 of conformance/models/README.md). A job that ended meanwhile leaves everything as it is.
func DropDeletedCopy(ctx context.Context, db *sql.DB, fileID int64, disk string) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	res, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? AND state = ? AND reason = 'deleted'", fileID, disk, JobQueued)
	if err != nil {
		return fmt.Errorf("job: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("job: %w", err)
	} else if n == 0 {
		return tx.Commit() //nolint:wrapcheck // nothing was written
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM copies WHERE file_id = ? AND disk_id = ?", fileID, disk); err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	if err := dropFileIfEmpty(ctx, tx, fileID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
