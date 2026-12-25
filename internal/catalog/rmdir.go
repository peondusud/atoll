package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// OpRmdir removes a folder below the root that Atoll made, once Atoll left it empty (specs.md §17.5).
const OpRmdir = "rmdir"

// OwnFolder gives the inode a disk's folder row records, and says whether that row is a folder Atoll made.
func OwnFolder(ctx context.Context, db *sql.DB, disk, folder string) (fileKey string, own bool, err error) {
	var key sql.NullString
	err = db.QueryRowContext(ctx, "SELECT file_key FROM entries WHERE disk_id = ? AND lpath = ? AND kind = 'dir' AND created_by = 'atoll'",
		disk, []byte(folder)).Scan(&key)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("entries: %w", err)
	}
	// A folder whose identity no row recorded cannot be told from another one made at its name since.
	return key.String, key.Valid && key.String != "", nil
}

// FolderKey gives the inode a disk's folder row records, whoever made the folder: an empty folder removed through
// Atoll's own view goes from the other disks too (specs.md §21.2).
func FolderKey(ctx context.Context, db *sql.DB, disk, folder string) (string, error) {
	var key sql.NullString
	err := db.QueryRowContext(ctx, "SELECT file_key FROM entries WHERE disk_id = ? AND lpath = ? AND kind = 'dir'", disk, []byte(folder)).Scan(&key)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("entries: %w", err)
	}
	return key.String, nil
}

// NothingBelow says whether the catalog holds nothing of a disk below a folder: no copy, at its file's path or behind,
// and no entry, ignored files included.
func NothingBelow(ctx context.Context, db *sql.DB, disk, folder string) (bool, error) {
	copies, err := CopiesBelow(ctx, db, disk, folder)
	if err != nil || copies > 0 {
		return false, err
	}
	lo, hi := folderRange(folder)
	var entry bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM entries WHERE lpath >= ? AND lpath < ? AND disk_id = ?)", lo, hi, disk).Scan(&entry); err != nil {
		return false, fmt.Errorf("entries: %w", err)
	}
	return !entry, nil
}

// FoundBelow says whether the catalog records something of a disk below a folder that its last walk found there: a
// copy made, its clock not running, at its file's path or at an old one it has not left yet, whatever its state, or an
// entry, an ignored file's included. A folder of the view's removal that the disk refused, not empty, holds it: the
// removal's take-in leaves that disk out, and its folder is presented again (conformance/models/README.md, flaw 102,
// the maintainer's remedy of 2026-12-17, "filled-kept").
func FoundBelow(ctx context.Context, db *sql.DB, disk, folder string) (bool, error) {
	lo, hi := folderRange(folder)
	var found bool
	if err := db.QueryRowContext(ctx, foundBelowSQL, disk, lo, hi).Scan(&found); err != nil {
		return false, fmt.Errorf("%q: %w", folder, err)
	}
	return found, nil
}

// foundBelowSQL: ?1 the disk, ?2 and ?3 the bounds of what sits below the folder. A copy yet to make is not there,
// and has no old path.
const foundBelowSQL = `
	SELECT EXISTS(SELECT 1 FROM files f CROSS JOIN copies c ON c.file_id = f.id
			WHERE c.disk_id = ?1 AND c.state <> 'pending' AND c.gone_ns IS NULL AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3)
		OR EXISTS(SELECT 1 FROM copies WHERE disk_id = ?1 AND gone_ns IS NULL AND old_lpath >= ?2 AND old_lpath < ?3)
		OR EXISTS(SELECT 1 FROM entries WHERE disk_id = ?1 AND lpath >= ?2 AND lpath < ?3)`

// PlacedBelow says whether the catalog places something of a disk below a folder, or may: a copy, made or yet to make,
// its clock not running, at its file's path or at an old one it has not left yet, an entry, an ignored file's included,
// or a copy of that disk anywhere whose clock runs as `moved` or `uncertain`, which may sit there, as no decision took
// its place yet. A folder of the view's rename that it keyed at the new name on a holder, which the copies of that
// holder left one by one, following a user's undoing of the rename, holds nothing the rename put there: the rename
// reads as undone there (conformance/models/README.md, flaw 103, the maintainer's remedy of 2026-12-17, "empty-new").
func PlacedBelow(ctx context.Context, db *sql.DB, disk, folder string) (bool, error) {
	lo, hi := folderRange(folder)
	var placed bool
	if err := db.QueryRowContext(ctx, placedBelowSQL, disk, lo, hi).Scan(&placed); err != nil {
		return false, fmt.Errorf("%q: %w", folder, err)
	}
	return placed, nil
}

// placedBelowSQL: ?1 the disk, ?2 and ?3 the bounds of what sits below the folder.
const placedBelowSQL = `
	SELECT EXISTS(SELECT 1 FROM files f CROSS JOIN copies c ON c.file_id = f.id
			WHERE c.disk_id = ?1 AND c.gone_ns IS NULL AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3)
		OR EXISTS(SELECT 1 FROM copies WHERE disk_id = ?1 AND gone_ns IS NULL AND old_lpath >= ?2 AND old_lpath < ?3)
		OR EXISTS(SELECT 1 FROM entries WHERE disk_id = ?1 AND lpath >= ?2 AND lpath < ?3)
		OR EXISTS(SELECT 1 FROM copies WHERE disk_id = ?1 AND gone_ns IS NOT NULL AND gone_kind IN ('moved', 'uncertain'))`

func MovedFrom(ctx context.Context, db *sql.DB, disk, folder string) ([]int64, error) {
	lo, hi := folderRange(folder)
	rows, err := db.QueryContext(ctx, movedFromSQL, disk, lo, hi)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", folder, err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("%q: %w", folder, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%q: %w", folder, err)
	}
	return ids, nil
}

const movedFromSQL = `
	SELECT c.file_id FROM files f CROSS JOIN copies c ON c.file_id = f.id
		WHERE c.disk_id = ?1 AND c.gone_kind = 'moved' AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3
	UNION SELECT file_id FROM copies WHERE disk_id = ?1 AND gone_kind = 'moved' AND old_lpath >= ?2 AND old_lpath < ?3
	ORDER BY 1`

// BeginRmdir journals the removal of a folder Atoll made, with its event, before it runs.
func BeginRmdir(ctx context.Context, db *sql.DB, disk, folder, fileKey string, nowNS int64) (*Op, error) {
	op := &Op{Disk: disk, Kind: OpRmdir, Path: folder, FileKey: fileKey}
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "INSERT INTO ops(disk_id, kind, path, file_key, started_ns, state) VALUES (?, 'rmdir', ?, ?, ?, 'planned')",
			disk, []byte(folder), fileKey, nowNS)
		if err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		if op.ID, err = result.LastInsertId(); err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		return writeEvent(ctx, tx, nowNS, "info", OpRmdir, op, "")
	})
	if err != nil {
		return nil, fmt.Errorf("%q: %w", folder, err)
	}
	return op, nil
}

// dropEntrySQL takes away a disk's row of a folder, where it records the folder of that inode, or none.
const dropEntrySQL = "DELETE FROM entries WHERE disk_id = ? AND lpath = ? AND (COALESCE(file_key, '') = '' OR ? = '' OR file_key = ?)"

// DropFolderEntry says that a disk never read again, failed, no longer holds a folder the view removed there: its row
// goes, where it records that folder, as the disk's walk would have found it gone (the maintainer's remedy of
// 2026-12-12, "carried out, folders too").
func DropFolderEntry(ctx context.Context, db *sql.DB, disk, path, fileKey string) error {
	if _, err := db.ExecContext(ctx, dropEntrySQL, disk, []byte(path), fileKey, fileKey); err != nil {
		return fmt.Errorf("entry %q: %w", path, err)
	}
	return nil
}

// FinishRmdir says that a folder is gone, and its row with it, where its row records that folder: a row that records
// another, as the folder a rename of the view took away from that name while the disk's walk waited there, stays for
// the walk to look for (the maintainer's remedy of 2026-12-08, "keyed-left").
func FinishRmdir(ctx context.Context, db *sql.DB, op *Op) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if err := markOp(ctx, tx, op.ID, "done"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, dropEntrySQL, op.Disk, []byte(op.Path), op.FileKey, op.FileKey); err != nil {
			return fmt.Errorf("entry %q: %w", op.Path, err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("%q: %w", op.Path, err)
	}
	return nil
}
