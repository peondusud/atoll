package catalog

import (
	"context"
	"database/sql"
	"fmt"
)

// OwedXattr is a copy a pass could not give the set of user. extended attributes Atoll's own view changed on another
// copy of its file, its disk not writable then, and the disk of the copy it is owed from (copies.xattrs_from, specs.md
// §9, §21.2).
type OwedXattr struct {
	FileID int64
	Disk   string
	From   string
}

// OwedXattrs gives every copy owed a set of attributes, by file and disk.
func OwedXattrs(ctx context.Context, db *sql.DB) ([]OwedXattr, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT file_id, disk_id, xattrs_from FROM copies INDEXED BY copies_xattrs_from
		WHERE xattrs_from IS NOT NULL ORDER BY file_id, disk_id`)
	if err != nil {
		return nil, fmt.Errorf("owed attributes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []OwedXattr
	for rows.Next() {
		var o OwedXattr
		if err := rows.Scan(&o.FileID, &o.Disk, &o.From); err != nil {
			return nil, fmt.Errorf("owed attributes: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("owed attributes: %w", err)
	}
	return out, nil
}

// OweXattrs records that the copy of a file on a disk is owed the set of attributes the copy on another holds, from,
// or, from "", that it is owed nothing.
func OweXattrs(ctx context.Context, db *sql.DB, fileID int64, disk, from string) error {
	var owed any
	if from != "" {
		owed = from
	}
	if _, err := db.ExecContext(ctx, "UPDATE copies SET xattrs_from = ?3 WHERE file_id = ?1 AND disk_id = ?2 AND xattrs_from IS NOT ?3",
		fileID, disk, owed); err != nil {
		return fmt.Errorf("owed attributes: %w", err)
	}
	return nil
}
