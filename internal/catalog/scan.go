package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// KnownCopy is what the catalog holds about one copy, to compare with a walk. Path is where it sits,
// and FilePath its file's path: they differ while it has not followed a rename (specs.md §15.12).
type KnownCopy struct {
	Path     string
	FilePath string
	FileID   int64
	Size     sql.NullInt64
	MtimeNS  sql.NullInt64
	CtimeNS  sql.NullInt64
	BtimeNS  sql.NullInt64
	FileKey  sql.NullString
	GoneNS   sql.NullInt64
	GoneKind sql.NullString
	// Mode is NULL for a row recorded before modes were, and UID and GID for one recorded before owners were (specs.md
	// §9).
	Mode        sql.NullInt64
	UID, GID    sql.NullInt64
	FirstSeenNS int64
}

const knownColumns = "f.id, c.size, c.mtime_ns, c.ctime_ns, c.btime_ns, c.file_key, c.gone_ns, c.gone_kind, c.mode, c.uid, c.gid, c.first_seen_ns"

func scanKnown(rows *sql.Rows, k *KnownCopy, path *[]byte, more ...any) error {
	dest := append([]any{path, &k.FileID, &k.Size, &k.MtimeNS, &k.CtimeNS, &k.BtimeNS, &k.FileKey, &k.GoneNS, &k.GoneKind, &k.Mode, &k.UID, &k.GID, &k.FirstSeenNS}, more...)
	if err := rows.Scan(dest...); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	return nil
}

// EachKnownCopy gives the copies a disk is known to hold, by where they sit in byte order. A pending
// copy is not one: the disk holds nothing of it yet (specs.md §14.1). It keeps none: at 200,000 files a map of them took about 40 MB (specs.md §26). CROSS JOIN keeps files as the
// outer table, whose index on lpath is the order wanted, so that nothing has to be sorted. The few
// that have not followed a rename come from their own index, and the two are merged.
func EachKnownCopy(ctx context.Context, db *sql.DB, disk string, fn func(*KnownCopy)) error {
	settled, err := db.QueryContext(ctx, `
		SELECT f.lpath, `+knownColumns+`
		FROM files f CROSS JOIN copies c ON c.file_id = f.id AND c.disk_id = ?
		WHERE c.old_lpath IS NULL AND c.state <> 'pending'
		ORDER BY f.lpath`, disk)
	if err != nil {
		return fmt.Errorf("copies of %q: %w", disk, err)
	}
	defer func() { _ = settled.Close() }()
	behind, err := db.QueryContext(ctx, `
		SELECT c.old_lpath, `+knownColumns+`, f.lpath
		FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ? AND c.old_lpath IS NOT NULL AND c.state <> 'pending'
		ORDER BY c.old_lpath`, disk)
	if err != nil {
		return fmt.Errorf("copies of %q: %w", disk, err)
	}
	defer func() { _ = behind.Close() }()
	if err := mergeKnown(settled, behind, fn); err != nil {
		return fmt.Errorf("copies of %q: %w", disk, err)
	}
	return nil
}

func mergeKnown(settled, behind *sql.Rows, fn func(*KnownCopy)) error {
	next := func(rows *sql.Rows, k *KnownCopy, isBehind bool) (bool, error) {
		if !rows.Next() {
			return false, rows.Err()
		}
		err := scanPlaced(rows, k, isBehind)
		return err == nil, err
	}
	var a, b KnownCopy
	hasA, err := next(settled, &a, false)
	if err != nil {
		return err
	}
	hasB, err := next(behind, &b, true)
	if err != nil {
		return err
	}
	for hasA || hasB {
		if hasA && (!hasB || a.Path <= b.Path) {
			fn(&a)
			a = KnownCopy{}
			if hasA, err = next(settled, &a, false); err != nil {
				return err
			}
			continue
		}
		fn(&b)
		b = KnownCopy{}
		if hasB, err = next(behind, &b, true); err != nil {
			return err
		}
	}
	return nil
}

func scanPlaced(rows *sql.Rows, k *KnownCopy, isBehind bool) error {
	var place, file []byte
	more := []any{}
	if isBehind {
		more = append(more, &file)
	}
	if err := scanKnown(rows, k, &place, more...); err != nil {
		return err
	}
	// One string for both, where they are the same: a pass holds every copy of a disk at once.
	k.Path = string(place)
	k.FilePath = k.Path
	if isBehind {
		k.FilePath = string(file)
	}
	return nil
}

// NewCopy is a copy a walk found that the catalog does not hold.
type NewCopy struct {
	Path    string
	Size    int64
	MtimeNS int64
	CtimeNS int64
	BtimeNS *int64
	FileKey string
	Nlink   int64
	Mode    int64
	// UID and GID are its owner: 32 bits each, as a walk holds one of these for every file of a disk.
	UID, GID uint32
}

// EntryRow is a folder, symlink or ignored file a walk found. A folder has its identity (specs.md
// §15.12).
type EntryRow struct {
	Path    string
	Kind    string
	Mode    int64
	MtimeNS int64
	Target  *string
	FileKey *string
	BtimeNS *int64
	// Size and the owner are what Atoll's own view presents of it, without waking its disk (specs.md §21.2).
	Size     int64
	UID, GID uint32
}

// CopyClock is what a look says of a copy's clock: Kind empty means found, which clears it.
type CopyClock struct {
	FileID int64
	Kind   string
}

// CopyMode is the mode and the owner a look found of a copy whose row lacks either, and which is there as its row says
// (specs.md §9).
type CopyMode struct {
	FileID   int64
	Mode     int64
	UID, GID uint32
}

// Walk is what one walk found. Kept holds the rows of folders that stay though the walk did not find
// them, as they were renamed and not yet decided (specs.md §15.12).
type Walk struct {
	Copies  []NewCopy
	Entries []EntryRow
	Clocks  []CopyClock
	Modes   []CopyMode
	Kept    map[string]bool
	// Names are those a look limited to the names the watcher gave read (specs.md §15.13), nil for a walk of the whole
	// disk: only an entry at or below one of them that the look did not find is gone.
	Names []string
	// Xattrs is what the look read of the attributes, with view.xattrs_from_catalog; nil with that key off (§21.2).
	Xattrs *XattrLook
	// StampNS is when the walk began, the kernel's time then (fsx.StampTime): each copy new to its disk records it, or
	// the newest time the catalog saw while the clock is behind it, as looked_ns (lookedTime; specs.md §9, §15.4).
	StampNS int64
}

// MadeAgain is a copy a walk found where its disk had no row, at the path of a file in no conflict and not corrupt
// whose deletion is decided and waits for a trash job deleted, queued or running: the file made again, a change of that
// file, as an atomic save is, which the modification decides once due, never a conflict by its size (made-again-replaces,
// the maintainer's remedy of 2026-12-08 for flaw 68 of conformance/models/README.md; specs.md §15.10). So is one whose
// file Atoll's own view deleted, or replaced by another, then made again on that disk, the view's journal saying so,
// before a pass decided the deletion (the maintainer's remedy of 2026-12-18 for flaw 107, "the view's journal"; specs.md
// §21.2), or replaced there by a file renamed onto its name on that disk, a save whose temporary file was made where no
// copy of it was (his remedy of 2026-12-19 for flaw 133, "as on one disk"). Its row holds what the walk found but its
// file key and its change time, NULL: every look finds it replaced, and no read takes it for the file's
// (watch.matchesRow), until the modification gives it what its look found. CtimeNS and Nlink are what the walk found, the
// look of a copy replaced that the pass decides on.
type MadeAgain struct {
	FileID  int64
	CtimeNS int64
	Nlink   int64
}

// WriteWalk writes what the walk of one disk found, in one transaction, so a walk is written whole
// or not at all (specs.md §15.10). Files new to the catalog take their ids in the order given. A
// copy of another size than its file makes that file a conflict, but for the file made again, which it gives back,
// by the order of the copies given (MadeAgain), and for a copy at a name the view renamed its file away from, which it
// leaves with no row (Written).
func WriteWalk(ctx context.Context, db *sql.DB, disk string, nowNS int64, w *Walk) (*Written, error) {
	out := &Written{}
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		// A transaction tried again starts over.
		out.Again, out.Beside, out.NoRow, out.Behind = nil, nil, nil, nil
		looked, err := lookedTime(ctx, tx, nowNS, w.StampNS)
		if err != nil {
			return err
		}
		if err := writeCopies(ctx, tx, disk, nowNS, looked, w.Copies, out); err != nil {
			return err
		}
		if err := writeClocks(ctx, tx, disk, nowNS, w.Clocks); err != nil {
			return err
		}
		if err := writeModes(ctx, tx, disk, w.Modes); err != nil {
			return err
		}
		if err := writeEntries(ctx, tx, disk, w.Entries, w.Kept, w.Names); err != nil {
			return err
		}
		return writeXattrs(ctx, tx, disk, w)
	})
	if err != nil {
		return nil, fmt.Errorf("walk of %q: %w", disk, err)
	}
	return out, nil
}

// Written is what WriteWalk says of the copies it wrote: the files made again (MadeAgain), and in NoRow, in the order
// given, the names of the copies new to their disk it left with no row, as Atoll's own view renamed the file at that
// name, or a folder above it, away by an operation no pass took in yet: such a copy is another file, which the next
// pass, at once, records at that name once the rename is taken in (the maintainer, 2026-12-21, "two files", flaw 150
// of conformance/models/README.md; specs.md §15.10). Before, it joined the file renamed away, still at that name in the
// catalog, of another size a conflict.
type Written struct {
	Again  []MadeAgain
	Beside []int64
	NoRow  []string
	Behind []string
}

// DisksWithGoneCopies gives the disks holding a copy whose row says it went or moved, by id: the clock of each runs
// out only as walks find it again (specs.md §15.12, §15.13). It reads the index copies_gone.
func DisksWithGoneCopies(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, disksWithGoneSQL)
	if err != nil {
		return nil, fmt.Errorf("disks with gone copies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("disks with gone copies: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("disks with gone copies: %w", err)
	}
	return out, nil
}

const disksWithGoneSQL = `SELECT DISTINCT disk_id FROM copies WHERE gone_ns IS NOT NULL ORDER BY disk_id`

// StartClocks starts the clock of copies of a disk no walk reads, as a walk's record does for what a name no longer
// holds, keeping one that runs: what the view did there, which the journal alone tells (specs.md §21.2). None to clear.
func StartClocks(ctx context.Context, db *sql.DB, disk string, nowNS int64, clocks []CopyClock) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error { return writeClocks(ctx, tx, disk, nowNS, clocks) })
}

// writeClocks starts or keeps the clock of what a name no longer holds, and clears the others.
func writeClocks(ctx context.Context, tx *sql.Tx, disk string, nowNS int64, clocks []CopyClock) error {
	if len(clocks) == 0 {
		return nil
	}
	// A copy moved that turns gone starts again: until now its name was known, so it only disappeared now, and
	// must wait a debounce of its own and answer to the guard (specs.md §15.12).
	start, err := tx.PrepareContext(ctx, "UPDATE copies SET gone_ns = CASE WHEN gone_ns IS NULL OR (gone_kind = 'moved' AND ?2 = 'gone') THEN ?1 ELSE gone_ns END, gone_kind = ?2 WHERE file_id = ?3 AND disk_id = ?4")
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = start.Close() }()
	clear, err := tx.PrepareContext(ctx, "UPDATE copies SET gone_ns = NULL, gone_kind = NULL WHERE file_id = ? AND disk_id = ?")
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = clear.Close() }()
	for _, c := range clocks {
		if c.Kind == "" {
			_, err = clear.ExecContext(ctx, c.FileID, disk)
		} else {
			_, err = start.ExecContext(ctx, nowNS, c.Kind, c.FileID, disk)
		}
		if err != nil {
			return fmt.Errorf("clock of file %d: %w", c.FileID, err)
		}
	}
	return nil
}

// writeModes gives a mode and an owner to the rows that lack them. A row given one since, by an operation or a copy,
// keeps it.
func writeModes(ctx context.Context, tx *sql.Tx, disk string, modes []CopyMode) error {
	if len(modes) == 0 {
		return nil
	}
	fill, err := tx.PrepareContext(ctx, `
		UPDATE copies SET mode = COALESCE(mode, ?1),
			uid = CASE WHEN uid IS NULL OR gid IS NULL THEN ?2 ELSE uid END, gid = CASE WHEN uid IS NULL OR gid IS NULL THEN ?3 ELSE gid END
		WHERE file_id = ?4 AND disk_id = ?5 AND (mode IS NULL OR uid IS NULL OR gid IS NULL)`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = fill.Close() }()
	for _, m := range modes {
		if _, err := fill.ExecContext(ctx, m.Mode, m.UID, m.GID, m.FileID, disk); err != nil {
			return fmt.Errorf("mode of file %d: %w", m.FileID, err)
		}
	}
	return nil
}

// lostFileSQL says whether every copy of a file is on a disk never read again, failed or taken out of the pool.
const lostFileSQL = `SELECT EXISTS(SELECT 1 FROM copies WHERE file_id = ?1 AND state <> 'pending') AND NOT EXISTS(SELECT 1 FROM copies c
	JOIN disks d ON d.id = c.disk_id WHERE c.file_id = ?1 AND c.state <> 'pending' AND d.state NOT IN ('failed', 'retired'))`

// writeCopies records copies new to their disk. Given again, a walk's, it takes the file made again for a change of it,
// which it adds there (MadeAgain); a restore gives none, its copy that of a file the catalog holds as any other.
func writeCopies(ctx context.Context, tx *sql.Tx, disk string, nowNS int64, looked sql.NullInt64, copies []NewCopy, out *Written) error {
	// The file's state says whether it is in conflict, or corrupt, which holds the conflict (specs.md §4), and the jobs
	// whether its deletion is decided and waits for a trash job (made-again-replaces); or the view's journal, whether it
	// deleted the file at that path, which no pass took in yet, then made something there on this disk, which no pass
	// took in either: the order of its operations says it is the file made again, before a pass decided the deletion
	// (the view's journal, flaw 107), whatever put it there, a file made, moved there for room, renamed or linked; or
	// whether it replaced the file at that path, by its journal, by one renamed there on this disk, a save ("as on one
	// disk", flaw 133); or
	// one that replaced it elsewhere on this disk and the view brought back there since (carriedSave, flaw 149). The
	// view's journal may say it renamed that file away, and no pass took that in yet: this copy is another file, whatever
	// the view replaced or deleted there since (renamedAwaySince, flaw 178), which waits with no row (Written, flaw 150).
	// Only a walk's copies, out given, are read so.
	find, err := tx.PrepareContext(ctx, `SELECT f.id, f.size, f.state NOT IN ('conflict', 'corrupt'), f.state NOT IN ('conflict', 'corrupt') AND (EXISTS(SELECT 1 FROM jobs j
		WHERE j.file_id = f.id AND j.kind = 'trash' AND j.reason = 'deleted' AND j.state IN ('queued', 'running'))
		OR EXISTS(SELECT 1 FROM view_ops c WHERE c.lpath2 = f.lpath AND c.kind = 'replace' AND c.disk_id = ?1 AND c.state = 'done' AND c.taken_ns IS NULL
			AND (c.presented_id IS NULL OR c.presented_id IN (0, f.id)) AND (c.file_key = ?3 OR NOT EXISTS (SELECT 1 FROM view_ops m WHERE m.id > c.id
				AND m.disk_id = c.disk_id AND m.file_key = c.file_key AND m.lpath = c.lpath2 AND m.kind IN ('rename', 'replace') AND m.state = 'done' AND NOT m.folder)))
		OR EXISTS(SELECT 1 FROM view_ops u JOIN view_ops c ON c.id > u.id
			AND (c.kind IN ('create', 'move') AND c.lpath = u.lpath OR c.kind IN ('rename', 'replace', 'link') AND c.lpath2 = u.lpath)
		WHERE u.lpath = f.lpath AND u.kind = 'unlink' AND u.state = 'done' AND u.taken_ns IS NULL
			AND c.disk_id = ?1 AND c.state IN ('done', 'open') AND c.taken_ns IS NULL))
		FROM files f WHERE f.lpath = ?2`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = find.Close() }()
	// corrupt comes first in the order of specs.md §4, and holds the conflict.
	conflict, err := tx.PrepareContext(ctx, setConflictSQL)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = conflict.Close() }()
	// Its policy and state are what comes next gives it. Should that not happen, the next scan
	// gives them.
	addFile, err := tx.PrepareContext(ctx, `
		INSERT INTO files(lpath, lpath_key, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
		VALUES (?, ?, ?, ?, 0, 'deferred', 'pending', ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = addFile.Close() }()
	addCopy, err := tx.PrepareContext(ctx, `
		INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, btime_ns, created_by, first_seen_ns, state, mode, uid, gid,
			looked_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'user', ?, 'ok', ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = addCopy.Close() }()
	// The file made again: what the walk found, but no file key and no change time, so that a look finds it replaced and
	// no read takes it for the file's version, until the modification gives it its look (MadeAgain).
	addAgain, err := tx.PrepareContext(ctx, `
		INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, btime_ns, created_by, first_seen_ns, state, mode, uid, gid)
		VALUES (?, ?, NULL, ?, ?, ?, NULL, ?, 'user', ?, 'ok', ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = addAgain.Close() }()
	// What took the place of a pending copy is the file's copy on that disk now, and the job that would
	// have made one goes with it: its rename would meet this file (specs.md §14.1).
	dropPending, err := tx.PrepareContext(ctx, "DELETE FROM copies WHERE file_id = ? AND disk_id = ? AND state = 'pending'")
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = dropPending.Close() }()
	dropJob, err := tx.PrepareContext(ctx, "DELETE FROM jobs WHERE kind = 'replicate' AND file_id = ? AND dst_disk = ?")
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = dropJob.Close() }()
	// But for a pending copy whose job is running: what is at its path may be the copy that job left there, which only
	// the reprise of its operation can tell, and nothing else takes the job away (specs.md §14.1). atoll scan took it for
	// a user's new copy, which dropped the job, and the decisions it held went on (the maintainer, 2026-12-02).
	held, err := tx.PrepareContext(ctx, "SELECT EXISTS(SELECT 1 FROM jobs WHERE kind = 'replicate' AND file_id = ? AND dst_disk = ? AND state = 'running')")
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = held.Close() }()
	journal := &journalled{}
	var lostFile, isBehind *sql.Stmt
	if out != nil {
		if journal, err = readJournalled(ctx, tx); err != nil {
			return err
		}
		if lostFile, err = tx.PrepareContext(ctx, lostFileSQL); err != nil {
			return fmt.Errorf("prepare: %w", err)
		}
		defer func() { _ = lostFile.Close() }()
		if isBehind, err = tx.PrepareContext(ctx, "SELECT EXISTS(SELECT 1 FROM copies WHERE file_id = ? AND disk_id = ? AND old_lpath IS NOT NULL)"); err != nil {
			return fmt.Errorf("prepare: %w", err)
		}
		defer func() { _ = isBehind.Close() }()
	}
	for i := range copies {
		c := &copies[i]
		var id, size int64
		var settled, leaving, made bool
		err := find.QueryRowContext(ctx, disk, []byte(c.Path), c.FileKey).Scan(&id, &size, &settled, &leaving)
		switch {
		case err == nil:
			var running bool
			if err := held.QueryRowContext(ctx, id, disk).Scan(&running); err != nil {
				return fmt.Errorf("%q: job: %w", c.Path, err)
			}
			if running {
				continue
			}
			// What the view saved there for another file than the one there waits for that file (flaw 160, "in order"),
			// even once the deletion of the one there is decided.
			if out != nil && (journal.replaced[c.Path] || journal.unlinked[c.Path]) {
				another, err := savedForAnother(ctx, tx, c.Path, id, c.FileKey)
				if err != nil {
					return fmt.Errorf("%q: %w", c.Path, err)
				}
				if !another && journal.unlinked[c.Path] {
					if another, err = broughtOnceDeleted(ctx, tx, disk, c.Path, id, c.FileKey); err != nil {
						return fmt.Errorf("%q: %w", c.Path, err)
					}
				}
				if another {
					out.NoRow = append(out.NoRow, c.Path)
					continue
				}
			}
			// A copy at the path of a file whose deletion is decided is the file made again, never a conflict with the
			// version the user deleted (made-again-replaces).
			made = out != nil && leaving
			if made && journal.movedAway(c.Path) && (journal.replaced[c.Path] || journal.unlinked[c.Path]) {
				another, err := renamedAwaySince(ctx, tx, c.Path, id)
				if err != nil {
					return fmt.Errorf("%q: %w", c.Path, err)
				}
				if another {
					out.NoRow = append(out.NoRow, c.Path)
					continue
				}
			}
			if !made && out != nil && settled && journal.keys[c.FileKey] {
				if made, err = carriedSave(ctx, tx, disk, id, c.Path, c.FileKey); err != nil {
					return fmt.Errorf("%q: %w", c.Path, err)
				}
			}
			if !made && out != nil && journal.movedAway(c.Path) {
				away, err := renamedAway(ctx, tx, c.Path, id)
				if err != nil {
					return fmt.Errorf("%q: %w", c.Path, err)
				}
				if away {
					out.NoRow = append(out.NoRow, c.Path)
					continue
				}
			}
			if !made && out != nil && settled && journal.replaced[c.Path] {
				if made, err = replacedThenMade(ctx, tx, disk, id, c.Path, c.FileKey); err != nil {
					return fmt.Errorf("%q: %w", c.Path, err)
				}
			}
			lost := false
			if !made && out != nil {
				if err := lostFile.QueryRowContext(ctx, id).Scan(&lost); err != nil {
					return fmt.Errorf("%q: copies: %w", c.Path, err)
				}
			}
			if !lost && out != nil {
				// The file's copy on this disk still sits behind a rename, at another name: one disk holds one row of a
				// file. What a walk found at the file's path waits with no row until that copy's rename, or its way to
				// the trash, lets go of the row, whether the view made it there again or not (the random test of the
				// passes, seeds 82942 and 124039). Before, a second row for the file on the disk failed the walk, and
				// every pass with it.
				var behind bool
				if err := isBehind.QueryRowContext(ctx, id, disk).Scan(&behind); err != nil {
					return fmt.Errorf("%q: copy: %w", c.Path, err)
				}
				if behind {
					out.NoRow, out.Behind = append(out.NoRow, c.Path), append(out.Behind, c.Path)
					continue
				}
			}
			if lost {
				// No disk of the pool holds the file that had this name any more: this one takes it.
				if _, err := tx.ExecContext(ctx, "DELETE FROM copies WHERE file_id = ?", id); err != nil {
					return fmt.Errorf("%q: copies: %w", c.Path, err)
				}
				if err := dropFileIfEmpty(ctx, tx, id); err != nil {
					return fmt.Errorf("%q: %w", c.Path, err)
				}
				result, err := addFile.ExecContext(ctx, []byte(c.Path), keyOf(c.Path), c.Size, c.MtimeNS, nowNS, nowNS)
				if err != nil {
					return fmt.Errorf("%q: file: %w", c.Path, err)
				}
				if id, err = result.LastInsertId(); err != nil {
					return fmt.Errorf("%q: file: %w", c.Path, err)
				}
			} else if !made && size != c.Size {
				if _, err := conflict.ExecContext(ctx, nowNS, id); err != nil {
					return fmt.Errorf("%q: conflict: %w", c.Path, err)
				}
			}
		case isNoRows(err):
			if out != nil && (journal.unlinked[c.Path] || journal.replaced[c.Path]) {
				waits, err := deletedThere(ctx, tx, c.Path)
				if err != nil {
					return fmt.Errorf("%q: %w", c.Path, err)
				}
				if !waits {
					if waits, err = savedForAnother(ctx, tx, c.Path, 0, c.FileKey); err != nil {
						return fmt.Errorf("%q: %w", c.Path, err)
					}
				}
				if waits {
					out.NoRow = append(out.NoRow, c.Path)
					continue
				}
			}
			result, err := addFile.ExecContext(ctx, []byte(c.Path), keyOf(c.Path), c.Size, c.MtimeNS, nowNS, nowNS)
			if err != nil {
				return fmt.Errorf("%q: file: %w", c.Path, err)
			}
			if id, err = result.LastInsertId(); err != nil {
				return fmt.Errorf("%q: file: %w", c.Path, err)
			}
		default:
			return fmt.Errorf("%q: file: %w", c.Path, err)
		}
		if _, err := dropPending.ExecContext(ctx, id, disk); err != nil {
			return fmt.Errorf("%q: pending copy: %w", c.Path, err)
		}
		if _, err := dropJob.ExecContext(ctx, id, disk); err != nil {
			return fmt.Errorf("%q: job: %w", c.Path, err)
		}
		if made {
			if _, err := addAgain.ExecContext(ctx, id, disk, c.Nlink, c.Size, c.MtimeNS, c.BtimeNS, nowNS, c.Mode, c.UID, c.GID); err != nil {
				return fmt.Errorf("%q: copy: %w", c.Path, err)
			}
			out.Again = append(out.Again, MadeAgain{FileID: id, CtimeNS: c.CtimeNS, Nlink: c.Nlink})
			continue
		}
		if _, err := addCopy.ExecContext(ctx, id, disk, c.FileKey, c.Nlink, c.Size, c.MtimeNS, c.CtimeNS, c.BtimeNS, nowNS, c.Mode, c.UID, c.GID, looked); err != nil {
			return fmt.Errorf("%q: copy: %w", c.Path, err)
		}
		if out != nil && settled {
			if out.Beside == nil {
				out.Beside = make([]int64, 0, len(copies)-i)
			}
			out.Beside = append(out.Beside, id)
		}
	}
	return nil
}

// renamedAway says that Atoll's own view renamed the file the catalog holds at a name, or a folder above it, away: a
// rename or a replacement from that name, done, that no pass took in yet, on a disk where that file still has a copy
// first seen before that rename (flaw 150). One only planned moved nothing. Where the file the catalog holds at that name has no copy on the disk of
// the view's rename, or another file has the inode that rename moved at the name it went to, it is not what the view renamed away: the passes took that one to its new name, and another took
// the name since, which a copy new to its disk faces as any copy does. Before, that copy waited with no row for the
// rename to be taken in, which waited for the catalog to present that copy at the name, for good (the random test of
// the passes, seed 105499).
func renamedAway(ctx context.Context, tx *sql.Tx, path string, fileID int64) (bool, error) {
	return leftByTheView(ctx, tx, leftSQL, path, fileID)
}

func renamedAwaySince(ctx context.Context, tx *sql.Tx, path string, fileID int64) (bool, error) {
	return leftByTheView(ctx, tx, leftSQL+` AND NOT EXISTS (SELECT 1 FROM view_ops b WHERE b.id > v.id AND b.state = 'done' AND b.taken_ns IS NULL
			AND b.kind IN ('rename', 'replace')
			AND (b.folder AND substr(?1, 1, length(b.lpath2) + 1) = CAST(b.lpath2 || x'2f' AS BLOB)
				OR NOT b.folder AND b.lpath2 = ?1 AND (b.presented_id = ?2
					OR EXISTS (SELECT 1 FROM copies k WHERE k.file_id = ?2 AND k.disk_id = b.disk_id AND k.file_key = b.file_key))))`, path, fileID)
}

const leftSQL = `SELECT v.lpath, v.folder FROM view_ops v WHERE v.kind IN ('rename', 'replace') AND v.state = 'done'
		AND v.taken_ns IS NULL AND (v.lpath = ?1 OR v.folder)
		AND EXISTS (SELECT 1 FROM copies c WHERE c.file_id = ?2 AND c.disk_id = v.disk_id AND c.first_seen_ns <= v.at_ns)
		AND NOT EXISTS (SELECT 1 FROM copies o JOIN files g ON g.id = o.file_id
			JOIN view_ops w ON w.disk_id = o.disk_id AND w.file_key = o.file_key AND w.lpath2 = COALESCE(o.old_lpath, g.lpath)
			WHERE o.disk_id = v.disk_id AND o.file_key = v.file_key AND o.file_id <> ?2
				AND w.id >= v.id AND w.kind IN ('rename', 'replace') AND w.state = 'done')`

func leftByTheView(ctx context.Context, tx *sql.Tx, query, path string, fileID int64) (bool, error) {
	rows, err := tx.QueryContext(ctx, query, []byte(path), fileID)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var from []byte
		var folder bool
		if err := rows.Scan(&from, &folder); err != nil {
			return false, fmt.Errorf("view journal: %w", err)
		}
		if !folder && string(from) == path || folder && strings.HasPrefix(path, string(from)+"/") {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return false, nil
}

// deletedThere says that Atoll's own view deleted a file at a name, or replaced it there, by an operation done that no
// pass took in yet, and that the catalog still holds the copy it sent to the trash, of a file not at that name: one the
// view had brought there, by a folder's rename of its own, that the passes have yet to take there, then from there. A
// copy new to its disk at that name waits with no row until that file went, as the view's journal had it go before the
// name was taken again (specs.md §21.2; flaw 160 of conformance/models/README.md, the maintainer's remedy of 2026-12-22,
// "in order"). Before, a save there took the name first, and the file the view had replaced there followed its folder's
// rename on the other disks instead of going to the trash, then waited for that name, at each pass, for good.
//
// But a file the view had taken from that name before, by a rename or a replacement done of a copy of it, and not
// brought back there since: the copy the view sent to the trash there was that file's, left behind its rename for the
// passes to carry, never the one the view presented (flaw 145's "left for"). The copy new to its disk is another file,
// as flaw 145's remedy has it. Before, a third save through the view at the old name of a film the view had renamed
// waited, and the film's copies the saves replaced read as the film deleted through the view, which then went to the
// trash on its last disk too.
func deletedThere(ctx context.Context, tx *sql.Tx, path string) (bool, error) {
	var waits bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM view_ops v LEFT JOIN ops o ON o.id = v.op_id
		JOIN copies c ON c.disk_id = CASE WHEN v.kind = 'replace' AND o.disk_id IS NOT NULL THEN o.disk_id ELSE v.disk_id END
			AND c.file_key = CASE WHEN v.kind = 'unlink' THEN v.file_key ELSE o.file_key END
		JOIN files f ON f.id = c.file_id
		WHERE v.state = 'done' AND v.taken_ns IS NULL AND NOT v.folder AND COALESCE(v.op_id, 0) <> 0 AND c.state <> 'pending'
			AND (v.kind = 'unlink' AND v.lpath = ?1 OR v.kind = 'replace' AND v.lpath2 = ?1 AND o.kind = 'trash')
			AND EXISTS (SELECT 1 FROM copies l JOIN disks d ON d.id = l.disk_id WHERE l.file_id = c.file_id
				AND l.state <> 'pending' AND d.state NOT IN ('failed', 'retired'))
			AND EXISTS (SELECT 1 FROM view_ops w WHERE w.id < v.id AND w.state = 'done' AND w.taken_ns IS NULL
				AND w.kind IN ('rename', 'replace')
				AND (NOT w.folder AND w.lpath = COALESCE(c.old_lpath, f.lpath) OR w.folder
					AND substr(COALESCE(c.old_lpath, f.lpath), 1, length(w.lpath) + 1) = CAST(w.lpath || x'2f' AS BLOB)))
			AND NOT EXISTS (SELECT 1 FROM view_ops r JOIN copies k ON k.file_id = c.file_id AND k.disk_id = r.disk_id
					AND k.file_key = r.file_key
				WHERE r.id < v.id AND r.state = 'done' AND r.taken_ns IS NULL AND NOT r.folder
					AND r.kind IN ('rename', 'replace') AND r.lpath = ?1 AND r.lpath2 <> ?1
					AND NOT EXISTS (SELECT 1 FROM view_ops b JOIN copies m ON m.file_id = c.file_id AND m.disk_id = b.disk_id
							AND m.file_key = b.file_key
						WHERE b.id > r.id AND b.id < v.id AND b.state = 'done' AND b.taken_ns IS NULL AND NOT b.folder
							AND b.kind IN ('rename', 'replace') AND b.lpath2 = ?1)))`,
		[]byte(path)).Scan(&waits)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return waits, nil
}

// savedForAnother says that a copy a walk found at a name, of the file fileID there or of none (0), is what Atoll's own
// view put there after it brought another file there, by operations done that no pass took in yet, the view's journal
// naming the file each replacement presented (view_ops.presented_id, migration 0039): its replacement or its rename
// onto that name came after the view replaced there the file now there, then deleted there, or replaced there another
// the catalog still holds; or, with no file there, it replaced there a file the catalog still holds, which the view
// brought there by a rename of a copy the catalog holds of it, while that file is at that name or at the one it came
// from, or at a name an operation of the view before it renamed, the file or a folder above it, which the view's
// renames may carry there: a save of that file before, or a rename of a copy the catalog no longer holds, brought no other file there (the
// random test of the passes, seeds 118715, 119160, 120424 and 122119), and a file that left both names since, by a
// user's rename on a disk, or that the catalog no longer holds, deleted since, never comes there (seeds 144835 and
// 147677), unless the file fileID is still to go, the catalog holding yet the copy the view sent to the trash. Before, such a save waited with no row for good, Atoll's own view hiding it, and the view's operations were
// never taken in. The copy is no version of the file now there, nor a file of its own: it waits with no row until the
// file the view presented there has come there, and what the view replaced or deleted there before it has gone, as the
// view's journal had it (specs.md §15.10; flaw 160 of conformance/models/README.md, the maintainer's remedy of
// 2026-12-22, "in order"). Before, it joined the file the view replaced there first, which the passes took there first,
// as a version of it, or as that file made again, or it was a file of its own once that one had gone; and the file the
// view presented there when it saved it waited for that name for good (the random test of the passes, seed 114984).
func savedForAnother(ctx context.Context, tx *sql.Tx, path string, fileID int64, fileKey string) (bool, error) {
	if fileKey == "" {
		return false, nil
	}
	var waits bool
	err := tx.QueryRowContext(ctx, `SELECT CASE WHEN ?2 = 0 THEN EXISTS (SELECT 1 FROM view_ops s JOIN files p ON p.id = s.presented_id
		WHERE s.kind = 'replace' AND s.state = 'done' AND s.taken_ns IS NULL AND NOT s.folder AND s.lpath2 = ?1
			AND s.file_key = ?3
			AND EXISTS (SELECT 1 FROM copies c JOIN disks d ON d.id = c.disk_id WHERE c.file_id = s.presented_id
				AND c.state <> 'pending' AND d.state NOT IN ('failed', 'retired'))
			AND EXISTS (SELECT 1 FROM view_ops r WHERE r.id < s.id AND r.kind IN ('replace', 'rename') AND r.state = 'done'
				AND r.taken_ns IS NULL AND NOT r.folder AND r.lpath2 = ?1 AND COALESCE(r.file_key, '') <> ?3
				AND EXISTS (SELECT 1 FROM copies k WHERE k.file_id = s.presented_id AND k.disk_id = r.disk_id
					AND k.file_key = r.file_key)
				AND (p.lpath IN (r.lpath, ?1) OR EXISTS (SELECT 1 FROM view_ops o WHERE o.id < s.id AND o.state = 'done'
					AND o.taken_ns IS NULL AND o.kind IN ('rename', 'replace') AND COALESCE(o.presented_id, 0) <> s.presented_id
					AND (NOT o.folder AND o.lpath = p.lpath OR o.folder AND substr(p.lpath, 1, length(o.lpath) + 1) = CAST(o.lpath || x'2f' AS BLOB))))))
	ELSE EXISTS (SELECT 1 FROM view_ops r JOIN view_ops s ON s.id > r.id
		WHERE r.kind = 'replace' AND r.state = 'done' AND r.taken_ns IS NULL AND NOT r.folder AND r.lpath2 = ?1
			AND r.presented_id = ?2
			AND s.state = 'done' AND s.taken_ns IS NULL AND NOT s.folder
			AND (s.kind = 'unlink' AND s.lpath = ?1 OR s.kind = 'replace' AND s.lpath2 = ?1 AND COALESCE(s.presented_id, 0) <> ?2
				AND (s.presented_id IS NULL OR EXISTS (SELECT 1 FROM files q WHERE q.id = s.presented_id
						AND EXISTS (SELECT 1 FROM view_ops o WHERE o.id < s.id AND o.state = 'done'
							AND o.taken_ns IS NULL AND o.kind IN ('rename', 'replace') AND COALESCE(o.presented_id, 0) <> s.presented_id
							AND (NOT o.folder AND o.lpath = q.lpath AND (EXISTS (SELECT 1 FROM copies k WHERE k.file_id = q.id
									AND k.disk_id = o.disk_id AND k.file_key = o.file_key)
								OR NOT EXISTS (SELECT 1 FROM disks d WHERE d.id = o.disk_id AND d.state NOT IN ('failed', 'retired')))
								OR o.folder AND substr(q.lpath, 1, length(o.lpath) + 1) = CAST(o.lpath || x'2f' AS BLOB))))
					OR EXISTS (SELECT 1 FROM ops o JOIN copies k ON k.disk_id = o.disk_id AND k.file_key = o.file_key
						WHERE o.id = r.op_id AND k.file_id = ?2 AND EXISTS (SELECT 1 FROM copies l JOIN disks d ON d.id = l.disk_id
							WHERE l.file_id = ?2 AND l.state <> 'pending' AND d.state NOT IN ('failed', 'retired')))))
			AND EXISTS (SELECT 1 FROM view_ops m WHERE m.id >= s.id AND m.kind IN ('replace', 'rename') AND m.state = 'done'
				AND m.taken_ns IS NULL AND NOT m.folder AND m.lpath2 = ?1 AND m.file_key = ?3)) END`,
		[]byte(path), fileID, fileKey).Scan(&waits)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return waits, nil
}

func broughtOnceDeleted(ctx context.Context, tx *sql.Tx, disk, path string, fileID int64, fileKey string) (bool, error) {
	if fileKey == "" {
		return false, nil
	}
	var brought bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM view_ops u JOIN view_ops m ON m.id > u.id
			JOIN view_ops s ON s.id < m.id AND s.disk_id = m.disk_id AND s.file_key = m.file_key
			JOIN files p ON p.id = s.presented_id
		WHERE u.kind = 'unlink' AND u.lpath = ?1 AND u.state = 'done' AND u.taken_ns IS NULL AND NOT u.folder
			AND m.kind = 'rename' AND m.lpath2 = ?1 AND m.disk_id = ?2 AND m.file_key = ?4 AND m.state = 'done' AND m.taken_ns IS NULL AND NOT m.folder
			AND s.kind = 'replace' AND s.state = 'done' AND s.taken_ns IS NULL AND s.presented_id <> ?3 AND p.lpath <> ?1
			AND EXISTS (SELECT 1 FROM copies c JOIN disks d ON d.id = c.disk_id WHERE c.file_id = p.id
				AND c.state <> 'pending' AND d.state NOT IN ('failed', 'retired')))`, []byte(path), disk, fileID, fileKey).Scan(&brought)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return brought, nil
}

func replacedThenMade(ctx context.Context, tx *sql.Tx, disk string, fileID int64, path, key string) (bool, error) {
	var made bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM view_ops u JOIN view_ops c ON c.id > u.id
			AND (c.kind IN ('create', 'move') AND c.lpath = ?1 OR c.kind IN ('rename', 'link') AND c.lpath2 = ?1)
		WHERE u.lpath2 = ?1 AND u.presented_id = ?2 AND u.state = 'done' AND u.taken_ns IS NULL
			AND c.disk_id = ?3 AND COALESCE(c.file_key, ?4) = ?4 AND c.state IN ('done', 'open') AND c.taken_ns IS NULL AND NOT c.folder)`,
		[]byte(path), fileID, disk, key).Scan(&made)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return made, nil
}

// carriedSave says that a copy a walk found at a file's path, new to its disk, is a save of that file the view made
// elsewhere on that disk and brought back there: a replacement of the view on the disk that replaced the file, as its
// journal names it (view_ops.presented_id, migration 0039), then renames of the view on that disk that carried what it
// put there, the same inode, from name to name to the file's path, none taken in, and nothing else of the view's at
// those names between (specs.md §15.10; flaw 149 of conformance/models/README.md, the maintainer's remedy of
// 2026-12-21, "follow the save"). Before, the copy was one more of another size, a conflict with the version the save
// replaced. A replacement journaled before that migration names no file, and reads as before.
func carriedSave(ctx context.Context, tx *sql.Tx, disk string, fileID int64, path, key string) (bool, error) {
	if key == "" {
		return false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT kind, lpath, COALESCE(lpath2, x''), COALESCE(file_key, ''), presented_id FROM view_ops
		WHERE disk_id = ? AND NOT folder AND state = 'done' AND taken_ns IS NULL AND kind IN ('replace', 'rename', 'unlink', 'create', 'link', 'move')
		ORDER BY id`, disk)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	type op struct {
		kind, from, to, key string
		presented           sql.NullInt64
	}
	var list []op
	for rows.Next() {
		var o op
		var from, to []byte
		if err := rows.Scan(&o.kind, &from, &to, &o.key, &o.presented); err != nil {
			return false, fmt.Errorf("view journal: %w", err)
		}
		o.from, o.to = string(from), string(to)
		list = append(list, o)
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	for i := range list {
		r := &list[i]
		if r.kind != "replace" || r.key != key || !r.presented.Valid || r.presented.Int64 != fileID {
			continue
		}
		at := r.to
		for j := i + 1; j < len(list) && at != path; j++ {
			o := &list[j]
			switch {
			case (o.kind == "rename" || o.kind == "replace") && o.from == at && o.key == key:
				at = o.to
			case o.from == at || o.to == at:
				// Something else of the view's at the name: what it holds is no longer the save.
				at = ""
			}
			if at == "" {
				break
			}
		}
		if at == path && at != r.to {
			return true, nil
		}
	}
	return false, nil
}

// writeEntries makes the entries of a disk match a walk. A folder Atoll created stays its own, as
// only it may remove it (specs.md §6.1), and another one made at its name since is its user's (§15.10).
func writeEntries(ctx context.Context, tx *sql.Tx, disk string, entries []EntryRow, kept map[string]bool, names []string) error {
	seen := make(map[string]bool, len(entries))
	for p := range kept {
		seen[p] = true
	}
	if err := dropJobsOfOthers(ctx, tx, disk, entries); err != nil {
		return err
	}
	for i := range entries {
		e := &entries[i]
		seen[e.Path] = true
		var target []byte
		if e.Target != nil {
			target = []byte(*e.Target)
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO entries(lpath, lpath_key, disk_id, kind, mode, mtime_ns, target, created_by, file_key, btime_ns, size, uid, gid)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'user', ?, ?, ?, ?, ?)
			ON CONFLICT(lpath, disk_id) DO UPDATE SET
				created_by = CASE WHEN entries.file_key IS excluded.file_key AND COALESCE(entries.btime_ns = excluded.btime_ns, 1)
					THEN entries.created_by ELSE 'user' END,
				kind = excluded.kind, mode = excluded.mode, mtime_ns = excluded.mtime_ns, target = excluded.target,
				file_key = excluded.file_key, btime_ns = excluded.btime_ns, size = excluded.size, uid = excluded.uid, gid = excluded.gid`,
			[]byte(e.Path), keyOf(e.Path), disk, e.Kind, e.Mode, e.MtimeNS, target, e.FileKey, e.BtimeNS, e.Size, e.UID, e.GID)
		if err != nil {
			return fmt.Errorf("entry %q: %w", e.Path, err)
		}
	}
	var gone [][]byte
	if names == nil {
		var err error
		if gone, err = entriesNotSeen(ctx, tx, seen, "SELECT lpath FROM entries WHERE disk_id = ?", disk); err != nil {
			return err
		}
	}
	for _, name := range TopNames(names) {
		err := atOrBelow("SELECT lpath FROM entries WHERE disk_id = ?1 AND <cond>", "lpath", 2, name, []any{disk}, func(query string, args []any) error {
			below, err := entriesNotSeen(ctx, tx, seen, query, args...)
			gone = append(gone, below...)
			return err
		})
		if err != nil {
			return err
		}
	}
	for _, p := range gone {
		if _, err := tx.ExecContext(ctx, "DELETE FROM entries WHERE lpath = ? AND disk_id = ?", p, disk); err != nil {
			return fmt.Errorf("entry %q: %w", p, err)
		}
	}
	return nil
}

// entriesNotSeen gives the entries a query names that a walk did not see.
func entriesNotSeen(ctx context.Context, tx *sql.Tx, seen map[string]bool, query string, args ...any) ([][]byte, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var gone [][]byte
	for rows.Next() {
		var p []byte
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("entries: %w", err)
		}
		if !seen[string(p)] {
			gone = append(gone, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("entries: %w", err)
	}
	return gone, nil
}

// CopyRow is one copy of a file. OldPath, when it has one, is where it sits, as it has not followed
// its file's rename yet (specs.md §15.12).
type CopyRow struct {
	Disk        string
	CreatedBy   string
	State       string
	Size        sql.NullInt64
	MtimeNS     sql.NullInt64
	CtimeNS     sql.NullInt64
	BtimeNS     sql.NullInt64
	FirstSeenNS int64
	VerifiedNS  sql.NullInt64
	// VerifyBeganNS is when the read that last verified the copy began, at most; NULL for a row from before migration
	// 0030 (specs.md §16).
	VerifyBeganNS sql.NullInt64
	// LookedNS is when the look that gave the row its change time began, the time the kernel stamped changes with then:
	// a change of the copy not later than it is no user's; NULL for a row from before migration 0037 and for one no
	// look gave its change time (specs.md §9, §15.4).
	LookedNS sql.NullInt64
	// Restored says that the copy is the one atoll trash restore put back in place that no pass has taken in since
	// (migration 0038; specs.md §15.4, §17.4).
	Restored bool
	FileKey  sql.NullString
	Nlink    sql.NullInt64
	OldPath  *string
	GoneNS   sql.NullInt64
	GoneKind sql.NullString
	// Mode is NULL for a row recorded before modes were, and UID and GID for one recorded before owners were (specs.md
	// §9).
	Mode         sql.NullInt64
	UID, GID     sql.NullInt64
	MovedCtimeNS sql.NullInt64
}

func (c *CopyRow) MovedSinceVerified() bool {
	return !c.VerifiedNS.Valid && c.MovedCtimeNS.Valid && c.MovedCtimeNS == c.CtimeNS
}

// Place says where a copy of a file sits.
func (c *CopyRow) Place(f *FileRow) string {
	if c.OldPath != nil {
		return *c.OldPath
	}
	return f.Path
}

// FileRow is one file, with its copies.
type FileRow struct {
	ID             int64
	Path           string
	Size           int64
	MtimeNS        int64
	Hash           []byte
	ReplicasTarget int
	Rule           sql.NullString
	Mode           string
	State          string
	Original       sql.NullString
	FirstSeenNS    int64
	// ConflictHeld says that the copies of a file corrupt were also found to differ: it is a conflict once no copy of
	// it is corrupt (specs.md §4, §16).
	ConflictHeld bool
	Copies       []CopyRow
}

// filePageSize is how many files FileReader reads at a time.
const filePageSize = 1000

// FileReader reads every file with its copies, by path in byte order, a page at a time: no read
// transaction stays open, so a --full that takes days does not hold the WAL back, and nothing is
// kept that the caller does not keep (specs.md §26). Strings that repeat are shared.
type FileReader struct {
	db     *sql.DB
	after  []byte
	shared map[string]string
	// last is how many files the last page held: the next page is given room for as many at once, a full page's after
	// a full page, and the first grows from one, as a page of one file must not take a full page's room (specs.md §26).
	last int
}

// NewFileReader starts before the first file.
func NewFileReader(db *sql.DB) *FileReader {
	return &FileReader{db: db, after: []byte{}, shared: map[string]string{}}
}

func (r *FileReader) share(raw []byte) string {
	if s, ok := r.shared[string(raw)]; ok {
		return s
	}
	s := string(raw)
	r.shared[s] = s
	return s
}

func (r *FileReader) shareNull(raw []byte) sql.NullString {
	if raw == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: r.share(raw), Valid: true}
}

// Next gives the next files, and none at the end. What it gives is the caller's.
func (r *FileReader) Next(ctx context.Context) ([]FileRow, error) {
	return r.page(ctx, "SELECT * FROM files WHERE lpath > ? ORDER BY lpath LIMIT ?")
}

// NextUnhashed gives the next files that have no hash yet, and none at the end: the new files the daemon reads
// inside maintenance.window (specs.md §15.13).
func (r *FileReader) NextUnhashed(ctx context.Context) ([]FileRow, error) {
	return r.page(ctx, "SELECT * FROM files WHERE lpath > ? AND blake3 IS NULL ORDER BY lpath LIMIT ?")
}

// fileColumns are what readFiles scans.
const fileColumns = `f.id, f.lpath, f.size, f.mtime_ns, f.blake3, f.replicas_target, f.rule, f.mode, f.state, f.original_disk, f.first_seen_ns, f.conflict_held,
	c.disk_id, c.size, c.mtime_ns, c.ctime_ns, c.btime_ns, c.created_by, c.first_seen_ns, c.verified_ns, c.state, c.file_key,
	c.nlink, c.old_lpath, c.gone_ns, c.gone_kind, c.mode, c.uid, c.gid, c.verify_began_ns, c.looked_ns, coalesce(c.restored, 0), c.moved_ctime_ns`

func (r *FileReader) page(ctx context.Context, files string) ([]FileRow, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+fileColumns+" FROM ("+files+") f LEFT JOIN copies c ON c.file_id = f.id ORDER BY f.lpath, c.disk_id", r.after, filePageSize)
	if err != nil {
		return nil, fmt.Errorf("files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	list, err := r.readFiles(rows, max(r.last, 1))
	if err != nil {
		return nil, err
	}
	r.last = len(list)
	if len(list) > 0 {
		r.after = []byte(list[len(list)-1].Path)
	}
	return list, nil
}

// readFiles reads the files the rows hold, given room for that many at once: grown from one, a page's list allocated
// some three times what it held (specs.md §26).
func (r *FileReader) readFiles(rows *sql.Rows, room int) ([]FileRow, error) {
	files := make([]FileRow, 0, room)
	// RawBytes: most of these are shared, and copying each first is what took the memory.
	var p, rule, mode, state, original, disk, createdBy, copyState sql.RawBytes
	// The same variables for every row: their addresses go to Scan, so each declared in the loop went to the heap
	// at every row. Each is set whole at every row, as Scan sets each column's, NULL included.
	var f FileRow
	var c CopyRow
	var firstSeen sql.NullInt64
	var old []byte
	// The copies of the file being read, gathered here, then given to it as a list of their own count.
	var copies []CopyRow
	flush := func() {
		if len(copies) > 0 {
			files[len(files)-1].Copies = slices.Clone(copies)
		}
		copies = copies[:0]
	}
	for rows.Next() {
		f, c = FileRow{}, CopyRow{}
		err := rows.Scan(&f.ID, &p, &f.Size, &f.MtimeNS, &f.Hash, &f.ReplicasTarget, &rule, &mode, &state, &original, &f.FirstSeenNS, &f.ConflictHeld,
			&disk, &c.Size, &c.MtimeNS, &c.CtimeNS, &c.BtimeNS, &createdBy, &firstSeen, &c.VerifiedNS, &copyState, &c.FileKey,
			&c.Nlink, &old, &c.GoneNS, &c.GoneKind, &c.Mode, &c.UID, &c.GID, &c.VerifyBeganNS, &c.LookedNS, &c.Restored, &c.MovedCtimeNS)
		if err != nil {
			return nil, fmt.Errorf("files: %w", err)
		}
		if n := len(files); n == 0 || files[n-1].ID != f.ID {
			flush()
			f.Path = string(p)
			f.Rule, f.Original = r.shareNull(rule), r.shareNull(original)
			f.Mode, f.State = r.share(mode), r.share(state)
			files = append(files, f)
		}
		if disk != nil {
			c.Disk, c.CreatedBy, c.State = r.share(disk), r.share(createdBy), r.share(copyState)
			c.FirstSeenNS = firstSeen.Int64
			if old != nil {
				place := string(old)
				c.OldPath = &place
			}
			copies = append(copies, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("files: %w", err)
	}
	flush()
	return files, nil
}

// RuleSubjects gives each file a rule may reach (specs.md §11.3, §25): every file of the catalog with its size, and
// every file a rule ignores, which an entry records without one. Each path once, in no order.
func RuleSubjects(ctx context.Context, db *sql.DB, each func(path string, size *int64)) error {
	rows, err := db.QueryContext(ctx, "SELECT lpath, size FROM files UNION ALL SELECT lpath, NULL FROM entries WHERE kind = 'ignored' GROUP BY lpath")
	if err != nil {
		return fmt.Errorf("files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var path []byte
	var size sql.NullInt64
	for rows.Next() {
		if err := rows.Scan(&path, &size); err != nil {
			return fmt.Errorf("files: %w", err)
		}
		if size.Valid {
			each(string(path), &size.Int64)
		} else {
			each(string(path), nil)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("files: %w", err)
	}
	return nil
}

// EntryKey says what an entry is, for the plan.
type EntryKey struct {
	Disk string
	Path string
	Kind string
}

// Entries gives every entry.
func Entries(ctx context.Context, db *sql.DB) ([]EntryKey, error) {
	rows, err := db.QueryContext(ctx, "SELECT disk_id, lpath, kind FROM entries")
	if err != nil {
		return nil, fmt.Errorf("entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	entries := []EntryKey{}
	shared := FileReader{shared: map[string]string{}}
	var disk, p, kind []byte
	for rows.Next() {
		if err := rows.Scan(&disk, &p, &kind); err != nil {
			return nil, fmt.Errorf("entries: %w", err)
		}
		entries = append(entries, EntryKey{Disk: shared.share(disk), Path: string(p), Kind: shared.share(kind)})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("entries: %w", err)
	}
	return entries, nil
}

// Disks gives every disk, retired ones included, by position.
func Disks(ctx context.Context, db *sql.DB) ([]Disk, error) {
	return disksOf(ctx, db)
}

// disksOf is Disks, of the catalog or of a transaction on it.
func disksOf(ctx context.Context, db rowsQuerier) ([]Disk, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, fs_uuid, fs_type, mount_path, root, workdir, role, position, COALESCE(domain, ''), tags,
			capacity_bytes IS NOT NULL, COALESCE(capacity_bytes, 0), COALESCE(free_bytes, 0), state, COALESCE(last_seen_ns, 0),
			last_seen_ns IS NOT NULL, COALESCE(time_precision_ns, 0), COALESCE(smart_json, ''), names_disagree, links_unnamed, COALESCE(device, ''),
			marker_seen_ns IS NOT NULL, COALESCE(marker_seen_ns, 0)
		FROM disks ORDER BY position`)
	if err != nil {
		return nil, fmt.Errorf("disks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	list := []Disk{}
	for rows.Next() {
		var d Disk
		var tags string
		if err := rows.Scan(&d.ID, &d.UUID, &d.FS, &d.Mount, &d.Root, &d.Workdir, &d.Role, &d.Position, &d.Domain, &tags, &d.HasCapacity, &d.Capacity, &d.Free, &d.State, &d.LastSeenNS, &d.Seen, &d.TimePrecisionNS, &d.SmartJSON, &d.NamesDisagree, &d.LinksUnnamed, &d.Device,
			&d.MarkerSeen, &d.MarkerSeenNS); err != nil {
			return nil, fmt.Errorf("disks: %w", err)
		}
		if err := json.Unmarshal([]byte(tags), &d.Tags); err != nil {
			return nil, fmt.Errorf("disk %q: tags: %w", d.ID, err)
		}
		list = append(list, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("disks: %w", err)
	}
	return list, nil
}

// FileUpdate is what a file's policy, original and plan give it.
type FileUpdate struct {
	ID             int64
	Size           int64
	MtimeNS        int64
	ReplicasTarget int
	Rule           sql.NullString
	Mode           string
	State          string
	Original       sql.NullString
}

// LargestFile gives the size of the largest file, false when there is none.
func LargestFile(ctx context.Context, db *sql.DB) (int64, bool, error) {
	var size sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT MAX(size) FROM files`).Scan(&size); err != nil {
		return 0, false, fmt.Errorf("largest file: %w", err)
	}
	return size.Int64, size.Valid, nil
}

// TotalBytes adds up the sizes of every file.
func TotalBytes(ctx context.Context, db *sql.DB) (int64, error) {
	var total int64
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(sum(size), 0) FROM files").Scan(&total); err != nil {
		return 0, fmt.Errorf("files: %w", err)
	}
	return total, nil
}

// FileCount counts the file rows.
func FileCount(ctx context.Context, db *sql.DB) (int, error) {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM files").Scan(&count); err != nil {
		return 0, fmt.Errorf("files: %w", err)
	}
	return count, nil
}

// CopyMark is a new state for a copy, or MarkCanceled.
type CopyMark struct {
	FileID int64
	Disk   string
	State  string
}

// MarkCanceled cancels a pending copy that a plan no longer keeps: its row goes, with its job (specs.md
// §14.1).
const MarkCanceled = "canceled"

// StateChange is a new state for a file, and nothing else.
type StateChange struct {
	ID    int64
	State string
}

// ApplyPlan writes what the plan and the policies say, in one transaction.
func ApplyPlan(ctx context.Context, db *sql.DB, nowNS int64, files []*FileUpdate, states []StateChange, marks []CopyMark) error {
	if len(files) == 0 && len(states) == 0 && len(marks) == 0 {
		return nil
	}
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		// A conflict held goes with corrupt: it is then the state, or was resolved (specs.md §4).
		update, err := tx.PrepareContext(ctx, `
			UPDATE files SET size = ?1, mtime_ns = ?2, replicas_target = ?3, rule = ?4, mode = ?5, state = ?6, original_disk = ?7, updated_ns = ?8,
				conflict_held = conflict_held AND ?6 = 'corrupt'
			WHERE id = ?9`)
		if err != nil {
			return fmt.Errorf("prepare: %w", err)
		}
		defer func() { _ = update.Close() }()
		for _, f := range files {
			if _, err := update.ExecContext(ctx, f.Size, f.MtimeNS, f.ReplicasTarget, f.Rule, f.Mode, f.State, f.Original, nowNS, f.ID); err != nil {
				return fmt.Errorf("file %d: %w", f.ID, err)
			}
		}
		state, err := tx.PrepareContext(ctx, "UPDATE files SET state = ?1, updated_ns = ?2, conflict_held = conflict_held AND ?1 = 'corrupt' WHERE id = ?3")
		if err != nil {
			return fmt.Errorf("prepare: %w", err)
		}
		defer func() { _ = state.Close() }()
		for _, s := range states {
			if _, err := state.ExecContext(ctx, s.State, nowNS, s.ID); err != nil {
				return fmt.Errorf("file %d: %w", s.ID, err)
			}
		}
		mark, err := tx.PrepareContext(ctx, "UPDATE copies SET state = ? WHERE file_id = ? AND disk_id = ?")
		if err != nil {
			return fmt.Errorf("prepare: %w", err)
		}
		defer func() { _ = mark.Close() }()
		for _, m := range marks {
			if m.State == MarkCanceled {
				if err := cancelPlanned(ctx, tx, m.FileID, m.Disk); err != nil {
					return err
				}
				continue
			}
			if _, err := mark.ExecContext(ctx, m.State, m.FileID, m.Disk); err != nil {
				return fmt.Errorf("copy of file %d on %q: %w", m.FileID, m.Disk, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	return nil
}

// HashWrite is what reading the copies of one file gives. Hash is nil when the file already had
// one, which stays.
type HashWrite struct {
	FileID   int64
	Hash     []byte
	Chunks   []byte
	Verified []string // the disks whose copy has the file's hash
	// Unverified holds the disks of a verified copy that no longer has it: nothing may rely on such
	// a copy, and whether it is a modification or corruption is for the scrub (specs.md §15.10, §16).
	Unverified []string
	Conflict   bool
}

// WriteHashes writes what reading one file gave, in its own transaction (specs.md §15.10).
func WriteHashes(ctx context.Context, db *sql.DB, nowNS int64, w *HashWrite) error {
	return WriteHashesOf(ctx, db, nowNS, []HashWrite{*w})
}

// WriteHashesOf writes what reading several files gave, in one transaction: the files a scan reads within a second
// share one, so that an interrupted scan loses little, and a library of small files does not cost a commit for each
// (specs.md §15.10).
func WriteHashesOf(ctx context.Context, db *sql.DB, nowNS int64, list []HashWrite) error {
	if len(list) == 0 {
		return nil
	}
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		for i := range list {
			if err := writeHashes(ctx, tx, nowNS, &list[i]); err != nil {
				return fmt.Errorf("file %d: %w", list[i].FileID, err)
			}
		}
		return nil
	})
}

func writeHashes(ctx context.Context, tx *sql.Tx, nowNS int64, w *HashWrite) error {
	if w.Hash != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE files SET blake3 = ?, updated_ns = ? WHERE id = ?", w.Hash, nowNS, w.FileID); err != nil {
			return fmt.Errorf("hash: %w", err)
		}
		if len(w.Chunks) > 0 {
			if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO file_chunks(file_id, chunks) VALUES (?, ?)", w.FileID, w.Chunks); err != nil {
				return fmt.Errorf("chunks: %w", err)
			}
		}
	}
	for _, disk := range w.Verified {
		// nowNS is when the run began, before any read (racy-conflict, specs.md §16).
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET verified_ns = ?1, verify_began_ns = ?1 WHERE file_id = ?2 AND disk_id = ?3", nowNS, w.FileID, disk); err != nil {
			return fmt.Errorf("copy on %q: %w", disk, err)
		}
	}
	for _, disk := range w.Unverified {
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET verified_ns = NULL, moved_ctime_ns = NULL, verify_began_ns = NULL WHERE file_id = ? AND disk_id = ?", w.FileID, disk); err != nil {
			return fmt.Errorf("copy on %q: %w", disk, err)
		}
	}
	if w.Conflict {
		if _, err := tx.ExecContext(ctx, setConflictSQL, nowNS, w.FileID); err != nil {
			return fmt.Errorf("conflict: %w", err)
		}
	}
	return nil
}

// ConflictPaths gives every file in conflict, in byte order.
func ConflictPaths(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT lpath FROM files WHERE state = 'conflict' ORDER BY lpath")
	if err != nil {
		return nil, fmt.Errorf("conflicts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	paths := []string{}
	for rows.Next() {
		var p []byte
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("conflicts: %w", err)
		}
		paths = append(paths, string(p))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("conflicts: %w", err)
	}
	return paths, nil
}

func isNoRows(err error) bool {
	return err == sql.ErrNoRows //nolint:errorlint // database/sql returns it as is, from Scan
}

// SetLinksUnnamed records how many links of the guard a run found on a disk whose data nothing names (specs.md §17).
func SetLinksUnnamed(ctx context.Context, db *sql.DB, disk string, links int) error {
	if _, err := db.ExecContext(ctx, "UPDATE disks SET links_unnamed = ? WHERE id = ? AND links_unnamed <> ?", links, disk, links); err != nil {
		return fmt.Errorf("disk %s: %w", disk, err)
	}
	return nil
}

// SetDevice records the physical disks a disk lives on, as a start found them, by name in byte order and joined by a
// comma (specs.md §10, R-06).
func SetDevice(ctx context.Context, db *sql.DB, disk string, physical []string) error {
	text := JoinDevice(physical)
	if _, err := db.ExecContext(ctx, "UPDATE disks SET device = NULLIF(?, '') WHERE id = ?", text, disk); err != nil {
		return fmt.Errorf("disk %s: %w", disk, err)
	}
	return nil
}

// SetMarkerSeen records that a disk's own marker was seen, naming this pool, the disk and its filesystem, by a
// confirmation, by disk add once it wrote it, or by catalog rebuild (specs.md §9, §10): the first time is kept, and a
// row of another filesystem is left as it is. From then on, a confirmation that finds no marker makes the disk
// readonly, no-marker.
func SetMarkerSeen(ctx context.Context, db *sql.DB, disk, uuid string, nowNS int64) error {
	_, err := db.ExecContext(ctx, "UPDATE disks SET marker_seen_ns = ? WHERE id = ? AND fs_uuid = ? AND marker_seen_ns IS NULL", nowNS, disk, uuid)
	if err != nil {
		return fmt.Errorf("disk %s: %w", disk, err)
	}
	return nil
}

// HeldMissing gives the disks the catalog holds missing, by id: those a check that knows the catalog finds again only
// by a confirmation that passes (specs.md §10).
func HeldMissing(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT id FROM disks WHERE state = 'missing' ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("disks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	held := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("disks: %w", err)
		}
		held[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("disks: %w", err)
	}
	return held, nil
}

// MarkersSeen gives, by disk id, the identifier on which each disk's own marker was seen, for the disks whose own
// marker was: what a mount check asks of the catalog (specs.md §9, §10).
func MarkersSeen(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT id, fs_uuid FROM disks WHERE marker_seen_ns IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("disks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]string{}
	for rows.Next() {
		var id, uuid string
		if err := rows.Scan(&id, &uuid); err != nil {
			return nil, fmt.Errorf("disks: %w", err)
		}
		seen[id] = uuid
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("disks: %w", err)
	}
	return seen, nil
}

// JoinDevice gives physical disks as disks.device holds them: joined by a comma, empty for none.
func JoinDevice(physical []string) string {
	return strings.Join(physical, ",")
}

// SharedDevices groups the disks a start found on one physical disk (R-06): each disk that shares one with another
// gets the id of the first of its group by position, and the others get none. Two disks share when their physical
// disks meet, and a group holds every disk that meets another of it. A retired disk holds nothing, and is no part of it.
func SharedDevices(list []Disk) map[string]string {
	list = slices.Clone(list)
	slices.SortFunc(list, func(a, b Disk) int { return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(a.ID, b.ID)) })
	physical := make([][]string, len(list))
	for i := range list {
		if list[i].Device != "" && list[i].State != "retired" {
			physical[i] = strings.Split(list[i].Device, ",")
		}
	}
	// Each disk leads its own group at first; two groups that meet join under the first disk by position.
	lead := make([]int, len(list))
	for i := range lead {
		lead[i] = i
	}
	top := func(i int) int {
		for lead[i] != i {
			i = lead[i]
		}
		return i
	}
	for i := range list {
		for j := i + 1; j < len(list); j++ {
			if slices.ContainsFunc(physical[i], func(name string) bool { return slices.Contains(physical[j], name) }) {
				a, b := top(i), top(j)
				lead[max(a, b)] = min(a, b)
			}
		}
	}
	size := make([]int, len(list))
	for i := range list {
		size[top(i)]++
	}
	out := map[string]string{}
	for i := range list {
		if t := top(i); size[t] > 1 {
			out[list[i].ID] = list[t].ID
		}
	}
	return out
}

// SavedCopy is a copy of a file a save through Atoll's own view put at the file's path on a disk, which the view moved
// from there, or sent to the trash, before any walk found it (RecordSaved).
type SavedCopy struct {
	FileID int64
	AtNS   int64
}

// RecordSaved gives the copies saves through Atoll's own view put on a disk their rows, as a walk between the save and
// what the view did next would have: the user's, of the size of the version the view presented there, which the save
// replaced, but with no inode and no times, as the file made again has (writeCopies), so that whatever is found there
// reads as put in its place, and only the view's journal says where it went. A row of the file there stays, but a stale
// one, whose copy the save replaced, or a pending one, whose job goes, unless it runs. A file in conflict, or corrupt,
// gets none: each version it holds is its user's to choose.
func RecordSaved(ctx context.Context, db *sql.DB, disk string, copies []SavedCopy) error {
	if len(copies) == 0 {
		return nil
	}
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		for _, c := range copies {
			var running bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM jobs WHERE kind = 'replicate' AND file_id = ? AND dst_disk = ? AND state = 'running')", c.FileID, disk).Scan(&running); err != nil {
				return fmt.Errorf("file %d: job: %w", c.FileID, err)
			}
			if running {
				continue
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO copies(file_id, disk_id, size, created_by, first_seen_ns, state)
				SELECT id, ?2, size, 'user', ?3, 'ok' FROM files WHERE id = ?1 AND state NOT IN ('conflict', 'corrupt')
				ON CONFLICT(file_id, disk_id) DO UPDATE SET file_key = NULL, created_by = excluded.created_by,
					first_seen_ns = excluded.first_seen_ns, state = excluded.state, nlink = NULL, size = excluded.size, mtime_ns = NULL,
					ctime_ns = NULL, btime_ns = NULL, verified_ns = NULL, moved_ctime_ns = NULL, verify_began_ns = NULL, looked_ns = NULL, gone_ns = NULL,
					gone_kind = NULL, mode = NULL, uid = NULL, gid = NULL
				WHERE copies.state IN ('stale', 'pending') AND copies.old_lpath IS NULL`, c.FileID, disk, c.AtNS)
			if err != nil {
				return fmt.Errorf("file %d: copy: %w", c.FileID, err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("file %d: copy: %w", c.FileID, err)
			}
			if n == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'replicate' AND file_id = ? AND dst_disk = ?", c.FileID, disk); err != nil {
				return fmt.Errorf("file %d: job: %w", c.FileID, err)
			}
		}
		return nil
	})
}

func TakeAsReplacement(ctx context.Context, db *sql.DB, nowNS, fileID int64, disk string) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET file_key = NULL, ctime_ns = NULL, looked_ns = NULL WHERE file_id = ? AND disk_id = ?", fileID, disk); err != nil {
			return fmt.Errorf("copy: %w", err)
		}
		return applyFile(ctx, tx, nowNS, &FileChange{ID: fileID, ClearConflict: true})
	})
}
