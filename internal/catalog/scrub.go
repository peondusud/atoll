package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"math"
)

// EventCorrupt is the event of a copy the scrub found corrupt (specs.md §9, §16).
const EventCorrupt = "corrupt"

// ReasonQuarantined sends a corrupt copy to the trash (specs.md §16, §17).
const ReasonQuarantined = "quarantined"

// ScrubCopy is a copy the scrub reads: where it sits, what its row says, and its file's hashes.
type ScrubCopy struct {
	FileID     int64
	Path       string // where it sits on its disk: its old path while a rename waits for it
	Size       int64
	MtimeNS    int64
	CtimeNS    int64
	FileKey    sql.NullString
	VerifiedNS sql.NullInt64
	// VerifyBeganNS is when the read that last verified it began, at most; NULL for a row from before migration 0030
	// (specs.md §16).
	VerifyBeganNS sql.NullInt64
	Hash          []byte
	Chunks        []byte // the hash of each chunk, concatenated; none for an empty file
}

// ScrubKey is where a page of due copies ends: the next page starts after it.
type ScrubKey struct {
	VerifiedNS int64 // -1 for a copy never verified
	FileID     int64
}

// scrubColumns reads a ScrubCopy, from copies c, files f and file_chunks fc.
const scrubColumns = `c.file_id, COALESCE(c.old_lpath, f.lpath), c.size, c.mtime_ns, c.ctime_ns, c.file_key, c.verified_ns,
	c.verify_began_ns, f.blake3, COALESCE(fc.chunks, x'')`

// scrubDue is the condition of a copy c of a disk ?1 the scrub has to read: one that counts, of a file hashed and not
// in conflict, nor corrupt and holding one, never verified or verified at or before ?2, its size and times known. The
// copies of a file in conflict are versions of it, which nothing tells apart: one never verified would be read first
// by every scrub, to find the same again (specs.md §4, §16).
const scrubDue = `c.disk_id = ?1 AND ` + scrubDueCopy

// scrubDueCopy is that condition on whichever disk: what the metrics count by disk (specs.md §23.1).
const scrubDueCopy = scrubCounts + ` AND (c.verified_ns IS NULL OR c.verified_ns <= ?2)`

// scrubCounts is the condition of a copy the scrub has to read but for when it was verified. A copy whose file's
// deletion is decided, its trash job yet to run, is to go: found corrupt, it would stay for good (specs.md §16).
const scrubCounts = `c.state IN ('ok', 'surplus') AND f.blake3 IS NOT NULL AND f.state <> 'conflict' AND NOT f.conflict_held
	AND c.size IS NOT NULL AND c.mtime_ns IS NOT NULL AND c.ctime_ns IS NOT NULL
	AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.file_id = c.file_id AND j.dst_disk = c.disk_id AND j.kind = 'trash' AND j.reason = 'deleted' AND j.state IN ('queued', 'running'))`

// The scrub's pages of a disk ?1, each a seek of copies_scrub, by disk, then by verified_ns, then by file, and never a
// sort (migration 0036; specs.md §9): the copies never verified, by file, from past file ?4; then those verified at or
// before ?2, by that time, then by file, from past the key (?3, ?4). A non-empty ?6 keeps the files at that path and
// below it, ?7 the path and a slash, by whole components. Before, one query whose order took the copies never verified
// for -1 read every copy of the disk and sorted those due, for each page.
const (
	scrubFrom     = `FROM copies c INDEXED BY copies_scrub JOIN files f ON f.id = c.file_id LEFT JOIN file_chunks fc ON fc.file_id = f.id`
	scrubUnder    = `(?6 = x'' OR f.lpath = ?6 OR substr(f.lpath, 1, length(?7)) = ?7)`
	scrubNeverSQL = `SELECT ` + scrubColumns + ` ` + scrubFrom + `
		WHERE c.disk_id = ?1 AND c.verified_ns IS NULL AND c.file_id > ?4 AND ` + scrubCounts + ` AND ` + scrubUnder + `
		ORDER BY c.file_id LIMIT ?5`
	scrubVerifiedSQL = `SELECT ` + scrubColumns + ` ` + scrubFrom + `
		WHERE c.disk_id = ?1 AND (c.verified_ns, c.file_id) > (?3, ?4) AND c.verified_ns <= ?2 AND ` + scrubCounts + ` AND ` + scrubUnder + `
		ORDER BY c.verified_ns, c.file_id LIMIT ?5`
)

// ScrubDue gives up to limit copies of a disk that are due, after the key: those never verified first, by file id,
// then the others by the time they were, then by file id. A non-empty under keeps the files at that path and below
// it, by whole components.
func ScrubDue(ctx context.Context, db *sql.DB, disk string, dueNS int64, after ScrubKey, limit int, under string) ([]ScrubCopy, error) {
	var list []ScrubCopy
	if after.VerifiedNS < 0 {
		from := after.FileID
		if after.VerifiedNS < -1 {
			// Before the copies never verified: from the first.
			from = math.MinInt64
		}
		page, err := scrubPage(ctx, db, scrubNeverSQL, disk, dueNS, ScrubKey{FileID: from}, limit, under)
		if err != nil {
			return nil, err
		}
		// Past every copy never verified: each verified one is past (-1, any file).
		list, after = page, ScrubKey{VerifiedNS: -1, FileID: math.MaxInt64}
	}
	page, err := scrubPage(ctx, db, scrubVerifiedSQL, disk, dueNS, after, limit-len(list), under)
	if err != nil {
		return nil, err
	}
	return append(list, page...), nil
}

// scrubPage reads one of the scrub's pages of a disk.
func scrubPage(ctx context.Context, db *sql.DB, query, disk string, dueNS int64, after ScrubKey, limit int, under string) ([]ScrubCopy, error) {
	rows, err := db.QueryContext(ctx, query, disk, dueNS, after.VerifiedNS, after.FileID, limit, []byte(under), []byte(under+"/"))
	if err != nil {
		return nil, fmt.Errorf("copies of %q: %w", disk, err)
	}
	defer func() { _ = rows.Close() }()
	var list []ScrubCopy
	for rows.Next() {
		cp, err := scanScrubCopy(rows)
		if err != nil {
			return nil, fmt.Errorf("copies of %q: %w", disk, err)
		}
		list = append(list, cp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("copies of %q: %w", disk, err)
	}
	return list, nil
}

// ScrubCopyOf gives a copy as the scrub reads it, whether due or not, and false when there is no such copy that
// counts.
func ScrubCopyOf(ctx context.Context, db *sql.DB, disk string, fileID int64) (ScrubCopy, bool, error) {
	row := db.QueryRowContext(ctx, `SELECT `+scrubColumns+`
		FROM copies c JOIN files f ON f.id = c.file_id LEFT JOIN file_chunks fc ON fc.file_id = f.id
		WHERE c.file_id = ?3 AND `+scrubDue, disk, int64(math.MaxInt64), fileID)
	cp, err := scanScrubCopy(row)
	switch {
	case isNoRows(err):
		return ScrubCopy{}, false, nil
	case err != nil:
		return ScrubCopy{}, false, fmt.Errorf("copy of %d on %q: %w", fileID, disk, err)
	}
	return cp, true, nil
}

type scanner interface{ Scan(dest ...any) error }

func scanScrubCopy(s scanner) (ScrubCopy, error) {
	var cp ScrubCopy
	var path []byte
	err := s.Scan(&cp.FileID, &path, &cp.Size, &cp.MtimeNS, &cp.CtimeNS, &cp.FileKey, &cp.VerifiedNS, &cp.VerifyBeganNS, &cp.Hash, &cp.Chunks)
	cp.Path = string(path)
	return cp, err //nolint:wrapcheck // the callers say what was read
}

// ScrubCursor is where the scrub of a disk stopped, its budget spent.
type ScrubCursor struct {
	Disk    string
	FileID  int64
	Chunk   int64
	Size    int64
	MtimeNS int64
	CtimeNS int64
	// BeganNS is when the read of the copy began, in the slice that began it; NULL for a row from before migration
	// 0030, whose copy is read again from its start.
	BeganNS sql.NullInt64
}

// ReadScrubCursor gives where the scrub of a disk stopped, or false when it ended between two copies.
func ReadScrubCursor(ctx context.Context, db *sql.DB, disk string) (ScrubCursor, bool, error) {
	c := ScrubCursor{Disk: disk}
	err := db.QueryRowContext(ctx, "SELECT file_id, chunk, size, mtime_ns, ctime_ns, began_ns FROM scrub_cursor WHERE disk_id = ?", disk).
		Scan(&c.FileID, &c.Chunk, &c.Size, &c.MtimeNS, &c.CtimeNS, &c.BeganNS)
	switch {
	case isNoRows(err):
		return ScrubCursor{}, false, nil
	case err != nil:
		return ScrubCursor{}, false, fmt.Errorf("scrub of %q: %w", disk, err)
	}
	return c, true, nil
}

// WriteScrubCursor records where the scrub of a disk stopped.
func WriteScrubCursor(ctx context.Context, db *sql.DB, c *ScrubCursor) error {
	if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO scrub_cursor(disk_id, file_id, chunk, size, mtime_ns, ctime_ns, began_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, c.Disk, c.FileID, c.Chunk, c.Size, c.MtimeNS, c.CtimeNS, c.BeganNS); err != nil {
		return fmt.Errorf("scrub of %q: %w", c.Disk, err)
	}
	return nil
}

// ClearScrubCursor says that the scrub of a disk stopped between two copies.
func ClearScrubCursor(ctx context.Context, db *sql.DB, disk string) error {
	if _, err := db.ExecContext(ctx, "DELETE FROM scrub_cursor WHERE disk_id = ?", disk); err != nil {
		return fmt.Errorf("scrub of %q: %w", disk, err)
	}
	return nil
}

// SetCopyVerified records that a copy was read whole and matched its file's hashes, in a read that began at beganNS,
// once a look found its size and times its row's (specs.md §16).
func SetCopyVerified(ctx context.Context, db *sql.DB, fileID int64, disk string, nowNS, beganNS int64) error {
	if _, err := db.ExecContext(ctx, "UPDATE copies SET verified_ns = ?, verify_began_ns = ? WHERE file_id = ? AND disk_id = ?",
		nowNS, beganNS, fileID, disk); err != nil {
		return fmt.Errorf("copy of %d on %q: %w", fileID, disk, err)
	}
	return nil
}

// MarkCopyCorrupt records that a copy no longer holds its file's content, its size and times unchanged: the copy
// is corrupt, and so is its file, which nothing else remembers (specs.md §4, §16); a file in conflict holds the
// conflict. The event comes first. The copy keeps when the read that last verified it began, so that a repair that
// takes it again reads what this scrub did of its times (specs.md §16.1).
func MarkCopyCorrupt(ctx context.Context, db *sql.DB, fileID int64, disk, path string, nowNS int64) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		data := &eventRow{Disk: disk}
		data.setPath(path)
		if err := insertEvent(ctx, tx, nowNS, "warning", EventCorrupt, data); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET state = 'corrupt', verified_ns = NULL, moved_ctime_ns = NULL WHERE file_id = ? AND disk_id = ?", fileID, disk); err != nil {
			return fmt.Errorf("copy of %d on %q: %w", fileID, disk, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE files SET state = 'corrupt', conflict_held = (conflict_held OR state = 'conflict'), updated_ns = ?
			WHERE id = ?`, nowNS, fileID); err != nil {
			return fmt.Errorf("file %d: %w", fileID, err)
		}
		return nil
	})
}
