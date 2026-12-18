package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
)

// MaxID is the highest id a catalog gives an operation or a file, 2^53 - 1: the largest integer a JSON number holds
// exactly, as --json gives ids, and far past what a pool ever needs. An id a name on a disk gives past it is none a
// catalog gave: moved there, a table's counter would reach SQLite's largest id, past which it gives no other, and the
// catalog could record no other row (specs.md §9; scrutineer F020, 2026-11-22).
const MaxID = 1<<53 - 1

// MaxNamedID is the highest id a name on a disk moves a catalog's counter to, MaxID less 2^32: a name of the trash, of
// tmp/ or of links/ past it moves none, so that a catalog whose counter such a name moved still gives 2^32 ids, more
// than a pool ever needs, before MaxID, up to which a rebuild lists the entries of the trash again. One at MaxID moved
// the counter there, and the operations after it got ids past MaxID, whose entries a rebuild left out (specs.md §9;
// scrutineer's finding 13, 2026-12-09). A rebuild still lists every entry up to MaxID, as one past MaxNamedID is
// Atoll's own once a name moved the counter there: under an id the catalog gives (ListTrashRenumbered), as listed under
// its own it moved the counter too (the review of 2026-12-09 of scrutineer's fixes, its finding 1).
const MaxNamedID = MaxID - 1<<32

// ReasonUnknown is the reason of an entry of the trash a catalog rebuild listed again: nothing on its disk says why it
// went there (specs.md §9, §17).
const ReasonUnknown = "unknown"

// FoundTrash is an entry of a disk's trash a catalog rebuild lists again (specs.md §9, §17): the operation whose folder
// it is, the chunks of a repair or one file, its logical path and its place in the trash, its size, and the inode of a
// file. Deleted and Expires are its times.
type FoundTrash struct {
	OpID      int64
	Chunks    bool
	Path      string
	TrashPath string
	Size      int64
	FileKey   string
	// MtimeNS is the file's modification time as the walk found it, NULL for chunks (migration 0031).
	MtimeNS   sql.NullInt64
	DeletedNS int64
	ExpiresNS int64
}

// ListTrashAgain records each entry a rebuild found on a disk's trash, in one transaction: its operation, done, with
// the id its folder has, which no new operation is given (StartOpsAfter), and its entry, of the reason repaired for the
// chunks of a repair and unknown otherwise, with no hash. An entry of an id an operation has already, another disk's or
// one listed before it, is given back, for the rebuild to list under an id the catalog gives (ListTrashRenumbered), as
// a rebuild run while a disk was missing leaves such an id once the disk is back (specs.md §9). Before, the whole
// listing was refused, and with it every rebuild (the review of 2026-12-09 of scrutineer's fixes); then such an entry
// was left out, which no restore or purge reached, until the maintainer's remedy (c) of 2026-12-09. An entry whose
// folder gives an id past MaxNamedID is refused, as it would move the operations' counter there: ListTrashRenumbered
// lists it too.
func ListTrashAgain(ctx context.Context, db *sql.DB, disk string, list []FoundTrash) ([]FoundTrash, error) {
	if len(list) == 0 {
		return nil, nil
	}
	for i := range list {
		if id := list[i].OpID; id <= 0 || id > MaxNamedID {
			return nil, fmt.Errorf("journal: operation %d: an id past those a name moves the counter to", id)
		}
	}
	var left []FoundTrash
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		left = nil
		for i := range list {
			e := &list[i]
			var taken bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ops WHERE id = ?)", e.OpID).Scan(&taken); err != nil {
				return fmt.Errorf("journal: operation %d: %w", e.OpID, err)
			}
			if taken {
				left = append(left, *e)
				continue
			}
			if _, err := relist(ctx, tx, disk, e, e.OpID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return left, nil
}

// RenumberedTrash is an entry of a disk's trash a rebuild lists under an id the catalog gives, not the one its folder
// gives (FoundTrash.OpID): one past MaxNamedID, or one an entry listed before it has already. Given is the id it took.
type RenumberedTrash struct {
	Disk string
	FoundTrash
	Given int64
}

// ListTrashRenumbered records, in one transaction, the entries of the trash a rebuild lists under ids the catalog
// gives, those of every disk together: an entry whose folder gives an id past MaxNamedID, which under its own would move
// the operations' counter there, and one whose folder's id an entry ListTrashAgain listed has already. Each operation,
// done, under the next id the catalog gives but the one its folder gives, which it skips, and each entry as
// ListTrashAgain records one, its place in the trash and its operation's second path still naming its folder: such an
// entry is renumbered, its operation's id never its folder's (TrashEntry.Renumbered), and a restore never takes it for
// the newest of its path while an entry of that path that is not renumbered is there (specs.md §9, §17.4; the
// maintainer's remedy (c) of 2026-12-09). They go in the order of the ids their folders give, those of one id in the
// order given, the rebuild's: by disk as configured, then by date and by name; so they come after every entry
// ListTrashAgain listed, and the last renumbered entry of a path by operation is the one whose folder gives the highest
// id. Listed under its own id, an entry past MaxNamedID moved the operations' counter there, and one at MaxID gave every
// operation after it an id past those a catalog gives, whose entries a second rebuild left out (the review of
// 2026-12-09 of scrutineer's fixes, its finding 1). It gives them back in the order listed, each with the id it took.
func ListTrashRenumbered(ctx context.Context, db *sql.DB, list []RenumberedTrash) ([]RenumberedTrash, error) {
	if len(list) == 0 {
		return nil, nil
	}
	sorted := slices.Clone(list)
	slices.SortStableFunc(sorted, func(a, b RenumberedTrash) int { return cmp.Compare(a.OpID, b.OpID) })
	for i := range sorted {
		if id := sorted[i].OpID; id <= 0 || id > MaxID {
			return nil, fmt.Errorf("journal: operation %d: not an id a catalog gives", id)
		}
	}
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		for i := range sorted {
			e := &sorted[i]
			id, err := relist(ctx, tx, e.Disk, &e.FoundTrash, 0)
			if err != nil {
				return err
			}
			e.Given = id
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sorted, nil
}

// relist records an entry of the trash a rebuild found on a disk: its operation, done, under id, or under the next id
// the catalog gives when id is 0, past the one its folder gives when that is the next, so that the entry reads as
// renumbered (TrashEntry.Renumbered), and its entry, of the reason repaired for the chunks of a repair and unknown
// otherwise, with no hash. It gives the operation's id, never one past MaxID.
func relist(ctx context.Context, tx *sql.Tx, disk string, e *FoundTrash, id int64) (int64, error) {
	kind, reason, key := OpTrash, ReasonUnknown, sql.NullString{String: e.FileKey, Valid: e.FileKey != ""}
	if e.Chunks {
		kind, reason, key = OpRepair, ReasonRepaired, sql.NullString{}
	}
	if id == 0 {
		// The id SQLite would give, past every id the table held and past its counter (AUTOINCREMENT).
		if err := tx.QueryRowContext(ctx, nextOpIDSQL).Scan(&id); err != nil {
			return 0, fmt.Errorf("journal: operation %d: %w", e.OpID, err)
		}
		if id == e.OpID {
			id++
		}
	}
	if id > MaxID {
		return 0, fmt.Errorf("journal: operation %d: the catalog gave %d, past the ids it gives", e.OpID, id)
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES (?, ?, ?, ?, ?, ?, ?, 'done')",
		id, disk, kind, []byte(e.Path), []byte(e.TrashPath), key, e.DeletedNS)
	if err != nil {
		return 0, fmt.Errorf("journal: operation %d: %w", e.OpID, err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO trash(lpath, disk_id, trash_path, op_id, size, blake3, reason, deleted_ns, expires_ns, mtime_ns)
		VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?, ?)`,
		[]byte(e.Path), disk, []byte(e.TrashPath), id, e.Size, reason, e.DeletedNS, e.ExpiresNS, e.MtimeNS)
	if err != nil {
		return 0, fmt.Errorf("trash: operation %d: %w", e.OpID, err)
	}
	return id, nil
}

// nextOpIDSQL gives the id SQLite gives the next operation: past its counter and past every id the table holds.
const nextOpIDSQL = `SELECT max(coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'ops'), 0), coalesce((SELECT max(id) FROM ops), 0)) + 1`

// Given is the highest id a catalog ever gave an operation and a file: the counter of each table, which no row of the
// table is past. A disk that names one past it holds what the catalog never knew (specs.md §9). Newest is, read by
// OldIDsGiven alone, the newest time the catalog saw, the latest of its events, NULL with none (specs.md §15.6).
type Given struct {
	Op, File int64
	Newest   sql.NullInt64
}

const givenSQL = `SELECT
	max(coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'ops'), 0), coalesce((SELECT max(id) FROM ops), 0)),
	max(coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'files'), 0), coalesce((SELECT max(id) FROM files), 0))`

// IDsGiven reads the highest id the catalog ever gave an operation and a file, 0 for a table that gave none.
func IDsGiven(ctx context.Context, db *sql.DB) (Given, error) {
	var g Given
	if err := db.QueryRowContext(ctx, givenSQL).Scan(&g.Op, &g.File); err != nil {
		return Given{}, fmt.Errorf("ids: %w", err)
	}
	return g, nil
}

// PastUnread is how far past the highest id the disks name a new catalog starts its ids when the catalog before it
// cannot be read, 2^32: past every id a backup of that catalog may name (specs.md §9; flaw 91 of
// conformance/models/README.md, the maintainer's remedy (a), 2026-12-15).
const PastUnread = 1 << 32

// OldIDsGiven reads, read-only, the highest ids the catalog at file ever gave an operation and a file, as a rebuild
// reads the catalog it replaces before it sets it aside: the new one starts past them, so that a backup of the old
// one, put back after the rebuild, names nothing the new one made, a part it left in tmp/ among them (specs.md §9;
// flaw 91 of conformance/models/README.md); and the newest time it saw, which the new one keeps, so that the clock
// guard stands after the rebuild as before (RecordRebuild; flaw 95). An error says that the file cannot be read:
// gone, damaged, or not a catalog.
func OldIDsGiven(ctx context.Context, file string) (g Given, err error) {
	switch there, err := fsx.Exists(file); {
	case err != nil:
		return Given{}, fmt.Errorf("catalog %s: %w", file, err)
	case !there:
		return Given{}, fmt.Errorf("catalog %s: none there", file)
	}
	dsn := (&url.URL{Scheme: "file", Path: file, RawQuery: "mode=ro"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return Given{}, fmt.Errorf("catalog %s: %w", file, err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if g, err = IDsGiven(ctx, db); err != nil {
		return Given{}, fmt.Errorf("catalog %s: %w", file, err)
	}
	if g.Newest, err = newestSeen(ctx, db); err != nil {
		return Given{}, fmt.Errorf("catalog %s: %w", file, err)
	}
	return g, nil
}

// StartPast gives where a new catalog's ids start: past the highest the disks name, and past those the catalog it
// replaces gave, or PastUnread past the disks' when that catalog could not be read; never past MaxNamedID (specs.md
// §9).
func StartPast(disks Given, old Given, oldRead bool) Given {
	if !oldRead {
		return Given{Op: past(disks.Op), File: past(disks.File)}
	}
	return Given{Op: max(disks.Op, min(old.Op, MaxNamedID)), File: max(disks.File, min(old.File, MaxNamedID))}
}

// past gives id moved PastUnread further, never past MaxNamedID.
func past(id int64) int64 {
	if id > MaxNamedID-PastUnread {
		return MaxNamedID
	}
	return id + PastUnread
}

// StartOpsAfter makes the next operation's id come after id, at the least: a rebuilt catalog's operations must not
// meet the folders and parts the old ones left on the disks (specs.md §9, §17).
func StartOpsAfter(ctx context.Context, db *sql.DB, id int64) error {
	return startAfter(ctx, db, "ops", id)
}

// StartFilesAfter makes the next file's id come after id, at the least: a link of the guard an old catalog left on a
// disk must not name a new file (specs.md §9, §17).
func StartFilesAfter(ctx context.Context, db *sql.DB, id int64) error {
	return startAfter(ctx, db, "files", id)
}

// startAfter moves the counter of a table's ids past id, never back, and never past MaxNamedID, the highest id a name
// on a disk moves it to.
func startAfter(ctx context.Context, db *sql.DB, table string, id int64) error {
	if id > MaxNamedID {
		return fmt.Errorf("%s: %d is an id past those a catalog gives", table, id)
	}
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		var seq sql.NullInt64
		err := tx.QueryRowContext(ctx, "SELECT seq FROM sqlite_sequence WHERE name = ?", table).Scan(&seq)
		switch {
		case isNoRows(err):
			_, err = tx.ExecContext(ctx, "INSERT INTO sqlite_sequence(name, seq) VALUES (?, ?)", table, id)
		case err != nil:
		case seq.Int64 < id:
			_, err = tx.ExecContext(ctx, "UPDATE sqlite_sequence SET seq = ? WHERE name = ?", id, table)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
		return nil
	})
}

// Checkpoint moves what a catalog's write-ahead log holds into the catalog itself, and empties the log, without
// reading the catalog's schema: a catalog this version refuses, of a later one or damaged, is checkpointed too, when
// SQLite can. The log then holds nothing a rebuild could set aside apart from it.
func Checkpoint(ctx context.Context, file string) (err error) {
	dsn := (&url.URL{Scheme: "file", Path: file}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("catalog %s: %w", file, err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var busy, logged, moved int64
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &moved); err != nil {
		return fmt.Errorf("catalog %s: %w", file, err)
	}
	if busy != 0 {
		return fmt.Errorf("catalog %s: the checkpoint was kept from finishing", file)
	}
	return nil
}

// stamp is the UTC time a name a rebuild gives holds, YYYYMMDDTHHMMSSZ.
func stamp(nowNS int64) string {
	return time.Unix(0, nowNS).UTC().Format("20060102T150405Z")
}

// Moved is a name KeepLeftover moved, and where to.
type Moved struct {
	From, To string
}

// KeepLeftover moves what an earlier rebuild left at fresh, <catalog>.rebuild, with its write-ahead log and shared
// memory, to <catalog>.rebuild-<UTC time> beside it, never replacing a name and never removing anything: that name holds
// the old catalog when that rebuild's last rename failed past the swap, or a crash came between the two, and otherwise
// a catalog it did not finish; nothing tells which (specs.md §9). The log goes first, as in SetAside, so that it is
// never left at fresh once the catalog went. A rename that fails puts back what went, and the error says so. It says
// where each name went, the catalog first, then its log and its shared memory, without what was not there.
func KeepLeftover(fresh string, nowNS int64) ([]Moved, error) {
	kept := fresh + "-" + stamp(nowNS)
	var moved []Moved
	for _, suffix := range []string{"-wal", "-shm", ""} {
		err := fsx.RenameFileNoReplace(fresh+suffix, kept+suffix)
		switch {
		case err == nil:
			moved = append(moved, Moved{From: fresh + suffix, To: kept + suffix})
		case !fsx.IsAbsent(err):
			for _, m := range moved {
				if back := fsx.RenameFileNoReplace(m.To, m.From); back != nil {
					err = errors.Join(err, back)
				}
			}
			return nil, fmt.Errorf("catalog: %w", err)
		}
	}
	if n := len(moved); n > 0 && moved[n-1].From == fresh {
		moved = append([]Moved{moved[n-1]}, moved[:n-1]...)
	}
	return moved, nil
}

// OldNotSetAside says that a rebuilt catalog is in place, and that the old one could not take the name it was to go to,
// <catalog>.old-<UTC time>: it stays at the name the new one was made at, which a rebuild run again keeps beside the
// catalog under a name of its own (KeepLeftover), while its write-ahead log and shared memory, when it had them, went
// beside the name it was to take. Renaming it there puts them together (specs.md §9).
type OldNotSetAside struct {
	// File is the catalog's name, where the new one is.
	File string
	// At is where the old catalog stays, and Want the name it was to take.
	At, Want string
	// Log is where its log and shared memory went, in that order, without what it did not have.
	Log []string
	Err error
}

func (e *OldNotSetAside) Error() string {
	where := ""
	if len(e.Log) > 0 {
		where = ", its log at " + strings.Join(e.Log, " and ")
	}
	return fmt.Sprintf("the new catalog is in place at %s, but the old one stays at %s%s, as it could not be renamed to %s: %v",
		e.File, e.At, where, e.Want, e.Err)
}

func (e *OldNotSetAside) Unwrap() error { return e.Err }

// SetAside puts a rebuilt catalog, built at fresh, in place of the one at file, which goes to the name it gives,
// <file>.old-<UTC time>, with its write-ahead log and shared memory beside it. The swap leaves no moment with no
// catalog at file, so that a command that waits for the lock finds one, and locks it (specs.md §9). With no catalog
// at file, fresh is only renamed, and the name given is "".
func SetAside(file, fresh string, nowNS int64) (string, error) {
	there, err := fsx.Exists(file)
	if err != nil {
		return "", fmt.Errorf("catalog %s: %w", file, err)
	}
	if !there {
		if err := fsx.RenameFileNoReplace(fresh, file); err != nil {
			return "", fmt.Errorf("catalog: %w", err)
		}
		return "", nil
	}
	old := file + ".old-" + stamp(nowNS)
	// The log goes first: left beside the new catalog, SQLite would play the old one's frames into it. A swap that
	// fails puts it back: the old catalog stays at its name, and what its log holds, committed and not yet moved into
	// it when no checkpoint could run, would be lost to it.
	var moved []string
	putBack := func(err error) error {
		for _, suffix := range moved {
			if back := fsx.RenameFileNoReplace(old+suffix, file+suffix); back != nil {
				err = errors.Join(err, back)
			}
		}
		return fmt.Errorf("catalog: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		err := fsx.RenameFileNoReplace(file+suffix, old+suffix)
		switch {
		case err == nil:
			moved = append(moved, suffix)
		case !fsx.IsAbsent(err):
			return "", putBack(err)
		}
	}
	if err := fsx.ExchangeFiles(fresh, file); err != nil {
		return "", putBack(err)
	}
	// The new catalog is in place from here on. The old one, at fresh now, is left where it is should it not take its
	// name, and its log where it went: the error says where each is, and that renaming it puts them together. A
	// rebuild run again keeps it beside the catalog under a name of its own (KeepLeftover), never removed.
	if err := fsx.RenameFileNoReplace(fresh, old); err != nil {
		half := &OldNotSetAside{File: file, At: fresh, Want: old, Err: err}
		for _, suffix := range moved {
			half.Log = append(half.Log, old+suffix)
		}
		return "", fmt.Errorf("catalog: %w", half)
	}
	return old, nil
}
