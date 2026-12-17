package catalog

import (
	"context"
	"database/sql"
	"fmt"
)

// The copy atoll trash restore put back in place, which its row marks until a pass takes it in (migration 0038;
// specs.md §15.4, §17.4; flaw 104 of conformance/models/README.md, the maintainer's remedy restore-decided and its
// first pass, 2026-12-17). Few rows hold the mark at once, which a pass reads through their partial index,
// copies_restored, never a walk of every copy.
const (
	restoredSQL       = "UPDATE copies SET restored = 1 WHERE disk_id = ?1 AND file_id = (SELECT id FROM files WHERE lpath = ?2)"
	restoredCopiesSQL = "SELECT file_id, disk_id FROM copies WHERE restored = 1 ORDER BY file_id, disk_id"
	takeInRestoredSQL = "UPDATE copies SET restored = 0 WHERE file_id = ?1 AND disk_id = ?2"
)

// RestoredCopy names a copy whose row holds the mark of a restore in place.
type RestoredCopy struct {
	FileID int64
	Disk   string
}

// RestoredCopies gives the copies a restore in place put back that no pass has taken in yet, by file then disk.
func RestoredCopies(ctx context.Context, db *sql.DB) ([]RestoredCopy, error) {
	rows, err := db.QueryContext(ctx, restoredCopiesSQL)
	if err != nil {
		return nil, fmt.Errorf("copies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []RestoredCopy
	for rows.Next() {
		var c RestoredCopy
		if err := rows.Scan(&c.FileID, &c.Disk); err != nil {
			return nil, fmt.Errorf("copies: %w", err)
		}
		list = append(list, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("copies: %w", err)
	}
	return list, nil
}

// TakeInRestored ends the mark of the copies given, which a pass took in: each is from then on a copy as any other.
func TakeInRestored(ctx context.Context, db *sql.DB, copies []RestoredCopy) error {
	if len(copies) == 0 {
		return nil
	}
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		for _, c := range copies {
			if _, err := tx.ExecContext(ctx, takeInRestoredSQL, c.FileID, c.Disk); err != nil {
				return fmt.Errorf("copy: %w", err)
			}
		}
		return nil
	})
}
