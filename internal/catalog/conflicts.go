package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ConflictFiles reads the files in conflict, and the corrupt ones that hold a conflict, with their copies, by path in
// byte order, a page at a time (specs.md §4, §15.7).
func ConflictFiles(ctx context.Context, r *FileReader) ([]FileRow, error) {
	return r.page(ctx, `SELECT * FROM files WHERE lpath > ? AND (state = 'conflict' OR conflict_held) ORDER BY lpath LIMIT ?`)
}

// BeginResolve writes the conflict-resolve event of a file, before any of its copies moves: atoll conflicts resolve
// keeps the copy on disk keep, and sends the others to the trash (specs.md §15.7).
func BeginResolve(ctx context.Context, db *sql.DB, path, keep string, nowNS int64) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		data := &eventRow{Disk: keep}
		data.setPath(path)
		return insertEvent(ctx, tx, nowNS, "info", "conflict-resolve", data)
	})
}

// ErrStillAConflict says that a file in conflict still has a copy other than the one kept.
var ErrStillAConflict = errors.New("another copy is left")

// SeenCopy is what a look found of a copy now.
type SeenCopy struct {
	Size, MtimeNS, CtimeNS int64
	BtimeNS                *int64
	FileKey                string
	Nlink                  int64
}

// notRunningPending leaves out the pending copy of a job that runs, its operation left planned: only that operation's
// reprise can say what stands at its name, and nothing else takes the job's pending copy away (specs.md §14.1, §15.7;
// the maintainer, 2026-12-02). It reads the copy's file_id and disk_id from the row c.
const notRunningPending = "NOT (c.state = 'pending' AND " + runningThere + ")"

// RefreshCopy records what a copy of a file in conflict holds now, as a pass does of a version that changed
// (RecordVersions): it may have changed since the last one (specs.md §15.4, §15.7). What it was verified against goes.
// The pending copy of a job that runs is no copy to refresh. A copy still to make from one that changed starts from
// nothing, as a pass has it (startAgain).
func RefreshCopy(ctx context.Context, db *sql.DB, fileID int64, disk string, seen *SeenCopy) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		var same bool
		err := tx.QueryRowContext(ctx, "SELECT size IS ?3 AND mtime_ns IS ?4 AND ctime_ns IS ?5 AND file_key IS ?6 FROM copies WHERE file_id = ?1 AND disk_id = ?2",
			fileID, disk, seen.Size, seen.MtimeNS, seen.CtimeNS, seen.FileKey).Scan(&same)
		if err != nil && !isNoRows(err) {
			return fmt.Errorf("copy: %w", err)
		}
		res, err := tx.ExecContext(ctx, `UPDATE copies AS c SET size = ?, mtime_ns = ?, ctime_ns = ?, btime_ns = ?, file_key = ?, nlink = ?, verified_ns = NULL, moved_ctime_ns = NULL, verify_began_ns = NULL,
			gone_ns = NULL, gone_kind = NULL WHERE c.file_id = ? AND c.disk_id = ? AND EXISTS(SELECT 1 FROM files WHERE id = ? AND state = 'conflict')
			AND `+notRunningPending,
			seen.Size, seen.MtimeNS, seen.CtimeNS, seen.BtimeNS, seen.FileKey, seen.Nlink, fileID, disk, fileID)
		if err != nil {
			return fmt.Errorf("copy: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("copy on %s: not one of a file in conflict, or the pending copy of a job that runs", disk)
		}
		if same {
			return nil
		}
		return startAgain(ctx, tx, fileID, disk)
	})
}

// DropCopy removes the row of a copy of a file in conflict that is no longer on its disk, never the last one: what it
// held went with it, and nothing is left to send to the trash (specs.md §15.7). The pending copy of a job that runs
// stays, as nothing is on its disk of it for the resolve to find.
func DropCopy(ctx context.Context, db *sql.DB, fileID int64, disk string) error {
	res, err := db.ExecContext(ctx, `DELETE FROM copies AS c WHERE c.file_id = ?1 AND c.disk_id = ?2
		AND EXISTS(SELECT 1 FROM files WHERE id = ?1 AND state = 'conflict')
		AND EXISTS(SELECT 1 FROM copies o WHERE o.file_id = ?1 AND o.disk_id <> ?2) AND `+notRunningPending, fileID, disk)
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("copy on %s: not one of a file in conflict, its last, or the pending copy of a job that runs", disk)
	}
	return nil
}

// ResolveConflict ends the conflict of a file whose copies but the one on keep have left (specs.md §15.7). The file
// takes that copy's size and modification time; its hash and chunk hashes go, as they may be another version's, and
// so does the copy's verification, all to be read again; and it is pending, for the next pass to plan its replicas. A
// stale copy kept is the file's version from then on, in sync (flaw 126 of conformance/models/README.md, the maintainer's
// remedy of 2026-12-19): left stale, the file's only copy, nothing presented it and nothing copied it again. With another copy left, it changes nothing, and gives ErrStillAConflict; a file no longer in conflict is left as it
// is.
func ResolveConflict(ctx context.Context, db *sql.DB, fileID int64, keep string, nowNS int64) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		var others int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM copies WHERE file_id = ? AND disk_id <> ? AND disk_id NOT IN "+neverReadSQL, fileID, keep).Scan(&others); err != nil {
			return fmt.Errorf("copies: %w", err)
		}
		if others > 0 {
			return ErrStillAConflict
		}
		var size, mtime sql.NullInt64
		err := tx.QueryRowContext(ctx, "SELECT size, mtime_ns FROM copies WHERE file_id = ? AND disk_id = ?", fileID, keep).Scan(&size, &mtime)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no copy on %s", keep)
		}
		if err != nil {
			return fmt.Errorf("copies: %w", err)
		}
		if !size.Valid || !mtime.Valid {
			return fmt.Errorf("the copy on %s has no size or time recorded", keep)
		}
		res, err := tx.ExecContext(ctx, `UPDATE files SET size = ?, mtime_ns = ?, blake3 = NULL, state = 'pending', original_disk = ?, updated_ns = ?
			WHERE id = ? AND state = 'conflict'`, size.Int64, mtime.Int64, keep, nowNS, fileID)
		if err != nil {
			return fmt.Errorf("files: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return nil //nolint:nilerr // no longer in conflict: nothing to end
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM file_chunks WHERE file_id = ?", fileID); err != nil {
			return fmt.Errorf("chunks: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE copies SET verified_ns = NULL, moved_ctime_ns = NULL, state = CASE state WHEN 'stale' THEN 'ok' ELSE state END
			WHERE file_id = ? AND disk_id = ?`, fileID, keep); err != nil {
			return fmt.Errorf("copies: %w", err)
		}
		if err := staleWhereNeverRead(ctx, tx, fileID, ""); err != nil {
			return err
		}
		// What was queued for it was planned from another version.
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE file_id = ? AND state = 'queued'", fileID); err != nil {
			return fmt.Errorf("jobs: %w", err)
		}
		// A write Atoll's own view made, done, into a copy on another disk went with that copy, as the resolve said, once
		// it looked at the copy with it: it is taken in, so that the view presents the copy kept, as the catalog does. One
		// no pass recorded and took in since would have the view present the copy gone, that is, nothing (specs.md §15.4,
		// §15.7, §21.2). A write held open moved nothing: the resolve left its copy, and the conflict.
		if _, err := tx.ExecContext(ctx, `UPDATE view_ops SET taken_ns = ? WHERE taken_ns IS NULL AND kind = 'write' AND state = 'done'
			AND disk_id <> ? AND lpath = (SELECT lpath FROM files WHERE id = ?)`, nowNS, keep, fileID); err != nil {
			return fmt.Errorf("view journal: %w", err)
		}
		return nil
	})
}
