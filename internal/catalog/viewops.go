package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The kinds of what Atoll's own view does on a user's behalf (specs.md §9, §21.2).
const (
	ViewCreate  = "create"
	ViewMkdir   = "mkdir"
	ViewSymlink = "symlink"
	ViewWrite   = "write"
	// ViewXattr is an extended attribute of the user. namespace set or removed on a user's behalf: on the disk a file is
	// presented from, FileKey its inode, or on every disk that holds a folder (specs.md §21.2).
	ViewXattr   = "xattr"
	ViewRename  = "rename"
	ViewReplace = "replace"
	// ViewLink is a hard link the view made on one disk: Path the name it was made from, Path2 the new name, FileKey
	// the inode both lead to (specs.md §21.2).
	ViewLink   = "link"
	ViewUnlink = "unlink"
	ViewRmdir  = "rmdir"
	// ViewMove is a new file the view moved to another disk once a write ran out of space: Disk the disk it goes to,
	// Disk2 the full disk it leaves, FileKey its inode there, and OpID the operation of ops the move runs now, the create
	// of its part on Disk, then the trash of the copy it leaves on Disk2, then the unlink that purges it (specs.md §9,
	// §21.2).
	ViewMove = "move"
)

// The states of an operation, of ops and of view_ops alike (specs.md §9).
const (
	OpPlanned = "planned"
	OpDone    = "done"
	OpUndone  = "undone"
	// ViewHeld is a write, or a new file, that the view holds open, view_ops alone: done once it lets go of its last
	// handle on the file, and never taken in before (specs.md §21.2; conformance/models/README.md, flaw 10).
	ViewHeld = "open"
)

// ViewOp is one operation of the view, as view_ops holds it.
type ViewOp struct {
	ID    int64
	Kind  string
	Disk  string
	Path  string
	Path2 string // the new path of a rename, a replacement or a hard link
	// Folder says that it names a folder.
	Folder bool
	// FileKey is the inode of what a rename, a replacement or a deletion moved, or a hard link gave a name, in decimal.
	FileKey string
	// OpID is the operation of ops that sent a copy to the trash, for a deletion or a replacement, the one a part or a
	// move runs, 0 otherwise.
	OpID int64
	// RenameOp is the operation of ops, a rename, that the rename of a file, or of a replacement, runs under on a disk
	// whose driver has no RENAME_NOREPLACE: its id names the place in <workdir>/tmp/ the file's old name goes through
	// (view_ops.rename_op_id, migration 0035; specs.md §9, §17.1). 0 on any other disk, for a folder, and for a row from
	// before that migration. ThroughTmp asks the journal for one, written in the transaction of the row.
	RenameOp   int64
	ThroughTmp bool
	// Presented is, of a replacement, the file of the catalog the view presented at the name it landed on when it ran,
	// its files.id, 0 when what it presented there was no file of the catalog but its own, until a pass begins once the
	// catalog holds that one, whose id it then is (PresentNow; view_ops.presented_id,
	// migration 0039; specs.md §9, §21.2; flaw 148, the maintainer's remedy of 2026-12-21, "journal the file
	// presented"). Not valid for any other operation, nor for a replacement from before that migration.
	Presented sql.NullInt64
	State     string
	AtNS      int64
	// Disk2 is, for a move, the full disk the file leaves; OpKind the kind of the operation of ops OpID names,
	// OpFileKey its file_key and OpDisk its disk, as OpenViewOps reads them: of a replacement, the inode of the copy it
	// sent to the trash, and the disk of that trash, which is another than Disk where the rename's disk held no copy at
	// the new name (TrashDisk; specs.md §21.2).
	Disk2     string
	OpKind    string
	OpFileKey string
	OpDisk    string
	// Asker is who asked it, as the kernel named the caller of its FUSE request: nil for a row written outside one,
	// and for one from before migration 0025 (specs.md §9, §21.2).
	Asker *ViewAsker
	// Holders are, for a folder's rename, the disks that held the folder when it was journaled, in byte order
	// (view_holders): nil for one from before migration 0028; for a folder made, its disk, and for a folder's removal,
	// the disks that held the folder, nil for one from before migration 0034; nil for any other operation (specs.md §9,
	// §21.2).
	Holders []string
	// HolderKeys gives, of those holders, the inode of the folder each held at the old name, in decimal, written before
	// the view renamed it there (view_holders.folder_key): none for a holder the view did not look at yet, and for one
	// from before migration 0029 (specs.md §9, §21.2; the maintainer's remedy of 2026-12-05, "holder-keys"). For a
	// folder made, the folder it made; for a folder's removal, the folder each holder held at the name, looked at
	// before the view removed it there, or, on a disk it held no handle on, the one its last make there made, else the
	// one the disk's entry records there (the maintainer's remedy of 2026-12-08, "keyed-left").
	HolderKeys map[string]string
}

// HeldOn says whether a disk may follow a folder's rename of the view: one that held the folder when the rename was
// journaled, or any, for a rename from before migration 0028. A disk that held none of that folder never follows it:
// a folder a user made at the old name there since is theirs (specs.md §21.2; the maintainer's remedy of 2026-12-04).
func (v *ViewOp) HeldOn(disk string) bool {
	return v.Holders == nil || slices.Contains(v.Holders, disk)
}

// ViewAsker is who asked an operation of the view: the account, and the thread, 0 when the kernel named none.
type ViewAsker struct {
	UID, PID uint32
}

// askerArgs gives what view_ops.uid and view_ops.pid hold of who asked.
func askerArgs(a *ViewAsker) (uid, pid sql.NullInt64) {
	if a == nil {
		return uid, pid
	}
	uid = sql.NullInt64{Int64: int64(a.UID), Valid: true}
	pid = sql.NullInt64{Int64: int64(a.PID), Valid: a.PID > 0}
	return uid, pid
}

// AtSource says that a move still presents the copy on the disk it leaves: planned, and the operation it names still
// the create of its part, whose copy is not at its name on the disk it goes to yet (specs.md §21.2).
func (v *ViewOp) AtSource() bool {
	return v.Kind == ViewMove && v.State == OpPlanned && v.OpKind == OpCreate
}

const insertViewOpSQL = `
	INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, op_id, rename_op_id, state, at_ns, disk2_id, uid, pid, presented_id)
	VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, 0), NULLIF(?, 0), ?, ?, NULLIF(?, ''), ?, ?, ?)`

func insertViewOp(ctx context.Context, tx *sql.Tx, v *ViewOp) error {
	var path2 any
	if v.Kind == ViewRename || v.Kind == ViewReplace || v.Kind == ViewLink {
		path2 = []byte(v.Path2)
	}
	disk2 := ""
	if v.Kind == ViewMove {
		disk2 = v.Disk2
	}
	// The rename of a file that goes through tmp/ runs under an operation of ops of its own, journaled with its row,
	// and with no event: a rename through the view writes none, on any driver (migration 0035).
	v.RenameOp = 0
	if v.ThroughTmp && !v.Folder && (v.Kind == ViewRename || v.Kind == ViewReplace) {
		result, err := tx.ExecContext(ctx, "INSERT INTO ops(disk_id, kind, path, path2, file_key, started_ns, state) VALUES (?, 'rename', ?, ?, ?, ?, 'planned')",
			v.Disk, []byte(v.Path), []byte(v.Path2), v.FileKey, v.AtNS)
		if err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		if v.RenameOp, err = result.LastInsertId(); err != nil {
			return fmt.Errorf("journal: %w", err)
		}
	}
	uid, pid := askerArgs(v.Asker)
	// The file a replacement replaced, a replacement's alone (migration 0039).
	var presented any
	if v.Kind == ViewReplace && v.Presented.Valid {
		presented = v.Presented.Int64
	}
	result, err := tx.ExecContext(ctx, insertViewOpSQL, v.Kind, v.Disk, []byte(v.Path), path2, v.Folder, v.FileKey, v.OpID, v.RenameOp, v.State, v.AtNS, disk2, uid, pid,
		presented)
	if err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	if v.ID, err = result.LastInsertId(); err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	// What it touches may change what a look read of the attributes there and below: those reads go (§21.2).
	if err := dropXattrReads(ctx, tx, v.Path, v.Path2); err != nil {
		return err
	}
	// A folder's rename, a folder made and a folder's removal name the disks they touch, each keyed with its folder
	// before the view writes there (migrations 0028, 0029 and 0034).
	if !v.Folder || v.Kind != ViewRename && v.Kind != ViewMkdir && v.Kind != ViewRmdir {
		return nil
	}
	v.Holders = slices.Compact(slices.Sorted(slices.Values(v.Holders)))
	for _, disk := range v.Holders {
		if _, err := tx.ExecContext(ctx, "INSERT INTO view_holders(view_op_id, disk_id) VALUES (?, ?)", v.ID, disk); err != nil {
			return fmt.Errorf("view journal: %w", err)
		}
	}
	return nil
}

// BeginViewOp journals an operation of the view before it runs, planned; a write, which moves no name, is done at
// once (specs.md §9, §21.2), or held, while the view holds the file open to write. A held write waits while a move of
// Atoll's own of the copy it writes is planned: ErrMovePlanned, checked in the transaction that journals it, as the
// transfer of the SSD cache checks the view's operations in its own (flaw 10).
func BeginViewOp(ctx context.Context, db *sql.DB, v *ViewOp) error {
	held := v.State == ViewHeld && v.Kind == ViewWrite
	v.State = OpPlanned
	if v.Kind == ViewWrite {
		v.State = OpDone
		if held {
			v.State = ViewHeld
		}
	}
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if held {
			if planned, err := movePlannedAt(ctx, tx, v.Disk, v.Path); err != nil || planned {
				return cmpErr(err, ErrMovePlanned)
			}
		}
		return insertViewOp(ctx, tx, v)
	})
	if err != nil {
		return fmt.Errorf("%q: %w", v.Path, err)
	}
	return nil
}

// BeginViewTrash journals a deletion or a replacement through the view: its own row, the operation that sends a copy
// to the trash, that copy's trash row and the event, in one transaction (specs.md §17.1, §21.2). The copy is on the
// disk s names: the row's, or, for a replacement whose disk holds no copy at the new name, the disk that name is
// presented from.
func BeginViewTrash(ctx context.Context, db *sql.DB, v *ViewOp, s *TrashStart) (*Op, error) {
	var op *Op
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		if op, err = beginTrashTx(ctx, tx, s); err != nil {
			return err
		}
		v.OpID, v.OpDisk, v.State = op.ID, s.Disk, OpPlanned
		return insertViewOp(ctx, tx, v)
	})
	if err != nil {
		return nil, fmt.Errorf("%q: %w", v.Path, err)
	}
	return op, nil
}

// FinishViewOp says what became of an operation of the view, done or undone, and of its operations of ops with it,
// the one its rename ran under too. A
// copy the view sent to the trash keeps its row: the pass that takes the operation in decides what its going means,
// as it does of a copy gone from its disk (specs.md §15.5, §21.2). An undone one loses its trash row, and warn writes
// an op-undone event, as §17.2 says.
func FinishViewOp(ctx context.Context, db *sql.DB, v *ViewOp, state string, warn bool, nowNS int64) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE view_ops SET state = ? WHERE id = ?", state, v.ID); err != nil {
			return fmt.Errorf("view journal: %w", err)
		}
		if v.RenameOp != 0 {
			if err := markOp(ctx, tx, v.RenameOp, state); err != nil {
				return err
			}
		}
		if v.OpID == 0 {
			return nil
		}
		if err := markOp(ctx, tx, v.OpID, state); err != nil {
			return err
		}
		if state != OpUndone {
			return nil
		}
		if _, err := tx.ExecContext(ctx, undoTrashSQL, []byte(v.Path2OrPath()), v.OpID); err != nil {
			return fmt.Errorf("trash: %w", err)
		}
		if warn {
			op := &Op{ID: v.OpID, Disk: v.TrashDisk(), Kind: OpTrash, Path: v.Path2OrPath(), FileKey: v.FileKey}
			return writeEvent(ctx, tx, nowNS, "warning", "op-undone", op, "")
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("%q: %w", v.Path, err)
	}
	v.State = state
	return nil
}

// GiveUpViewOp undoes an operation of Atoll's own view in its row of view_ops, and in its rename's operation of ops when
// it names one, which the caller resolved on its disk: what else it journaled in ops stays planned, the pair of states
// a command's or the daemon's reprise resolves as an operation the view gave up (PlannedOps, GivenUp), which puts back
// from the trash the copy it sent there (specs.md §17.2, §21.2). The view gives up so a replacement whose rename failed
// once its copy was in the trash, its disk showing the rename not made (flaw 77 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-12, "undone and put back").
func GiveUpViewOp(ctx context.Context, db *sql.DB, v *ViewOp) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE view_ops SET state = ? WHERE id = ? AND state = ?", OpUndone, v.ID, OpPlanned); err != nil {
			return fmt.Errorf("view journal: %w", err)
		}
		if v.RenameOp != 0 {
			return markOp(ctx, tx, v.RenameOp, OpUndone)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("%q: %w", v.Path, err)
	}
	v.State = OpUndone
	return nil
}

// ErrMovePlanned says that a move of Atoll's own of the copy at a path is planned: what would write to it waits.
var ErrMovePlanned = errors.New("a move of Atoll's own of that copy is planned")

// ErrViewHolds says that an operation of the view no pass has taken in touches a path: Atoll's own move waits.
var ErrViewHolds = errors.New("an operation of the view touches that path")

// cmpErr gives err, or want when err is nil.
func cmpErr(err, want error) error {
	if err != nil {
		return err
	}
	return want
}

// movePlannedAt says whether a move to the trash of the copy at a path on a disk is planned, of Atoll's own: an
// operation of ops no row of view_ops names, or one the view gave up, whose row is undone (giveUpViewOps).
func movePlannedAt(ctx context.Context, tx *sql.Tx, disk, path string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM ops o WHERE o.state = 'planned' AND o.kind = 'trash' AND o.disk_id = ?
		AND o.path = ? AND NOT EXISTS (SELECT 1 FROM view_ops v WHERE v.op_id = o.id AND v.state <> 'undone')`, disk, []byte(path)).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("journal: %w", err)
	}
	return n > 0, nil
}

// MovePlannedAt is movePlannedAt, on its own.
func MovePlannedAt(ctx context.Context, db *sql.DB, disk, path string) (bool, error) {
	var planned bool
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		planned, err = movePlannedAt(ctx, tx, disk, path)
		return err
	})
	return planned, err
}

// ViewWroteInto says whether the view wrote into the file at a path on a disk, its data or its attributes, or replaced
// it there with a file of its own renamed over it, as a program saves a file whole, an operation done that no pass has
// taken in: a file's last copy, corrupt, there is then taken again by the scrub of its disk (specs.md §16;
// conformance/models/README.md, flaw 108 and its second form, the maintainer's remedies of 2026-12-18, "journaled write
// taken again" and "replacement taken again"). A write still open waits for its close.
func ViewWroteInto(ctx context.Context, db *sql.DB, disk, path string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done' AND folder = 0
		AND disk_id = ? AND (kind IN ('write', 'xattr') AND lpath = ? OR kind = 'replace' AND lpath2 = ?)`,
		disk, []byte(path), []byte(path)).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return n > 0, nil
}

// viewTouches says whether an operation of the view no pass has taken in touches a path: at it, above it or below it.
func viewTouches(ctx context.Context, tx *sql.Tx, path string) (bool, error) {
	return viewAt(ctx, tx, path, "SELECT lpath, COALESCE(lpath2, x'') FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone'")
}

// viewHolds says whether the view holds a write open on the copy at path on a disk, or runs an operation it has not
// finished at, below or above path on any: what atoll conflicts resolve's move waits for (TrashStart.HeldFree).
func viewHolds(ctx context.Context, tx *sql.Tx, disk, path string) (bool, error) {
	return viewAt(ctx, tx, path, "SELECT lpath, COALESCE(lpath2, x'') FROM view_ops WHERE taken_ns IS NULL AND (state = 'planned' OR state = 'open' AND disk_id = ?)", disk)
}

// viewAt says whether an operation of the view a query gives, its paths, is at, below or above path.
func viewAt(ctx context.Context, tx *sql.Tx, path, query string, args ...any) (bool, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	below := pathAtOrBelow
	for rows.Next() {
		var lpath, lpath2 []byte
		if err := rows.Scan(&lpath, &lpath2); err != nil {
			return false, fmt.Errorf("view journal: %w", err)
		}
		for _, at := range []string{string(lpath), string(lpath2)} {
			if at != "" && (below(path, at) || below(at, path)) {
				return true, nil
			}
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return false, nil
}

// ViewChain is the chain of a folder's rename of the view (ViewChainOf).
type ViewChain struct {
	// From is the rename's old name and End the name the chain ends at, as the later renames of a folder above carry
	// either; Names every name the chain passed from the rename's new name on, End last; Last the id of its last
	// rename, the rename's own with none; Steps the ids of the later renames the chain took, in order.
	From, End string
	Names     []string
	Last      int64
	Steps     []int64
	// Whole says that no other operation of the view later than the rename renames, removes or makes something at or
	// above the old name or a name the chain passed; a write and an extended attribute change no name.
	Whole bool
}

// ViewChainOf gives the chain of a folder's rename of the view among ops, which are in the order of their ids: the
// later folders' renames of the view, done, each of the folder at the name the one before left it at, or of a folder
// above it, to a name the chain has not passed (specs.md §21.2; conformance/models/README.md, flaws 44 and 45, the
// maintainer's remedy of 2026-12-05, "wait then follow"; Chain in ViewNames.tla, which holds no folder above another).
// An operation strictly inside the folder, a file's, is passed: it leaves the rename the last of the view there. So is
// one that puts something at the chain's old name, or takes away what the view put there, by that name (MadePast).
func ViewChainOf(ops []ViewOp, v *ViewOp) ViewChain {
	c := ViewChain{From: v.Path, End: v.Path2, Names: []string{v.Path2}, Last: v.ID, Whole: true}
	reads := func(at string) bool {
		return at != "" && (pathAtOrBelow(c.From, at) || slices.ContainsFunc(c.Names, func(name string) bool { return pathAtOrBelow(name, at) }))
	}
	made := false
	for i := range ops {
		w := &ops[i]
		if w.ID <= v.ID {
			continue
		}
		if w.Kind == ViewRename && w.Folder && w.State == OpDone && w.Path2 != "" && pathAtOrBelow(c.End, w.Path) {
			end, from := w.Path2+c.End[len(w.Path):], c.From
			if pathAtOrBelow(from, w.Path) {
				from = w.Path2 + from[len(w.Path):]
			}
			if !slices.Contains(c.Names, end) {
				c.From, c.End, c.Names, c.Last = from, end, append(slices.Clone(c.Names), end), w.ID
				c.Steps = append(slices.Clone(c.Steps), w.ID)
				continue
			}
		}
		if w.Kind == ViewWrite || w.Kind == ViewXattr {
			continue
		}
		past, after, rest := MadePast(w.Kind, w.Path, w.Path2, c.From, made)
		if past {
			made = after
			if reads(rest) {
				c.Whole = false
			}
			continue
		}
		for _, at := range []string{w.Path, w.Path2} {
			if reads(at) {
				c.Whole = false
			}
		}
	}
	return c
}

// MadePast reads an operation of the view later than a folder's rename against what the view put at that rename's old
// name since, name; made says whether something the view put there is there before it (specs.md §21.2; flaw 44's cases
// at the old name, the maintainer's remedy of 2026-12-05, "made-past", and its extension of that day). past says that
// the operation puts something there, a folder, a file or a symbolic link made there, or something renamed there or a
// hard link given that name, or takes away by that name what the view put there, deleted, removed or renamed
// elsewhere: the view's own, made for the user after the rename, no undoing of it. after says whether something the
// view put there is there after it; rest is the operation's other name, which still counts as any: where what it put
// there came from, or where it took it to. Its removal (a choice made without the maintainer on 2026-12-05, the
// safest) and its rename elsewhere (the maintainer's extension) would otherwise break a chain there, and leave the
// rename back to no disk, its operations never taken in.
func MadePast(kind, path, path2, name string, made bool) (past, after bool, rest string) {
	switch {
	case (kind == ViewCreate || kind == ViewMkdir || kind == ViewSymlink) && path == name:
		return true, true, ""
	case (kind == ViewLink || kind == ViewRename || kind == ViewReplace) && path2 == name:
		return true, true, path
	case made && (kind == ViewUnlink || kind == ViewRmdir) && path == name:
		return true, false, ""
	case made && (kind == ViewRename || kind == ViewReplace) && path == name:
		return true, false, path2
	}
	return false, made, ""
}

// pathAtOrBelow says whether a path is a folder or below it.
func pathAtOrBelow(path, folder string) bool {
	return path == folder || strings.HasPrefix(path, folder+"/")
}

// viewHoldsRename says whether an operation of the view no pass has taken in, of an id at since or past it, is at, below
// or above path or target, other than the rename of path to target itself, done (ViewHold), and other than one before
// such a rename not taken in: what Atoll's rename carries out then is that rename of the view, which undoes the earlier
// ones at its names (conformance/models/README.md, observation 5, the maintainer's choice, 2026-11-24). That rename
// still under way holds it as any other, as it would find nothing to rename where Atoll's had moved it (flaw 40, the
// maintainer's remedy, 2026-12-04). Past such a rename, one strictly below both names holds nothing, as it leaves that
// rename the last of the view at them (specs.md §15.12). With chain, the rename of a pass for a disk that missed a
// folder's rename of the view and the later ones that carried it on (backRenames): that rename, from path, whose chain,
// whole, ends at target, and the renames of its chain hold nothing either, nor one before the last of them, which they
// undo; past it, only one at or above path or target, which a whole chain leaves none of (conformance/models/README.md,
// flaws 44 and 45, the maintainer's remedy of 2026-12-05, "wait then follow": "a job the view's operations of that
// chain do not hold"; ViewHoldsBack in ViewNames.tla). With past, the rename of a pass for a disk that made a
// folder's rename of the view, from the end of its chain, whole, to where a user renamed that folder directly on
// another disk (jobs.pastRenames): that rename and the renames of its chain hold nothing, and every other one holds
// it as ever (observation 1 of 2026-12-05, the maintainer's remedy that day, "follow t1's direct rename";
// ViewHoldsPast in ViewNames.tla). With back, a folder's job on disk of the folder whose inode is key: while no rename
// of the view, done, goes from path to target, a folder's rename of the view, done, whose chain, whole, goes from
// target to path, which keyed that disk with that folder, and the renames of its chain hold nothing, the job carrying
// it back, as a user renamed that folder back directly on another disk, and every other one holds it as ever (flaw
// 50, the maintainer's remedy of 2026-12-06, "back-carried"; ViewHoldsCarried in ViewNames.tla). A job that carries
// out a rename of the view of its own, or that takes a folder that rename did not key there, carries nothing back.
func viewHoldsRename(ctx context.Context, tx *sql.Tx, disk, path, target, key string, hold *ViewHold) (bool, error) {
	since, chain := hold.Since, hold.Chain
	rows, err := tx.QueryContext(ctx, "SELECT id, kind, state, lpath, COALESCE(lpath2, x''), folder FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone' ORDER BY id")
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	type open struct {
		id            int64
		kind, state   string
		lpath, lpath2 string
	}
	var list []open
	var all []ViewOp
	var same int64
	for rows.Next() {
		var o open
		var lpath, lpath2 []byte
		var folder bool
		if err := rows.Scan(&o.id, &o.kind, &o.state, &lpath, &lpath2, &folder); err != nil {
			return false, fmt.Errorf("view journal: %w", err)
		}
		o.lpath, o.lpath2 = string(lpath), string(lpath2)
		all = append(all, ViewOp{ID: o.id, Kind: o.kind, State: o.state, Path: o.lpath, Path2: o.lpath2, Folder: folder})
		if o.kind == ViewRename && o.state == OpDone && o.lpath == path && o.lpath2 == target {
			same = o.id
			continue
		}
		list = append(list, o)
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	chained, start := false, int64(0)
	var steps []int64
	if chain {
		for i := range all {
			v := &all[i]
			if v.Kind != ViewRename || !v.Folder || v.State != OpDone {
				continue
			}
			if c := ViewChainOf(all, v); c.Whole && c.From == path && c.End == target {
				start = cmp.Or(start, v.ID)
				same, chained = max(same, c.Last), true
				steps = append(steps, c.Steps...)
			}
		}
	}
	var carried []int64
	if hold.Past {
		for i := range all {
			v := &all[i]
			if v.Kind != ViewRename || !v.Folder || v.State != OpDone {
				continue
			}
			if c := ViewChainOf(all, v); c.Whole && c.End == path {
				carried = append(append(carried, v.ID), c.Steps...)
			}
		}
	}
	if hold.Back && same == 0 && key != "" {
		for i := range all {
			v := &all[i]
			if v.Kind != ViewRename || !v.Folder || v.State != OpDone {
				continue
			}
			c := ViewChainOf(all, v)
			if !c.Whole || c.From != target || c.End != path {
				continue
			}
			keyed, err := viewKeyed(ctx, tx, v.ID, disk, key)
			if err != nil {
				return false, err
			}
			if !keyed {
				continue
			}
			// Only while a user's rename back of that folder stands on another holder: a job queued before a later
			// rename of the view back to the job's old name, made on every holder, carries none of it (a part the build
			// needed, found by TLC on 2026-12-06 in ViewNamesMadePast; BackCarried in ViewNames.tla).
			if keyed, err = viewKeyedElsewhere(ctx, tx, v.ID, disk, hold.BackAt); err != nil {
				return false, err
			}
			if keyed {
				carried = append(append(carried, v.ID), c.Steps...)
			}
		}
	}
	below := pathAtOrBelow
	made := false
	for _, o := range list {
		if slices.Contains(carried, o.id) {
			continue
		}
		names := []string{o.lpath, o.lpath2}
		// Past the start of a whole chain, what the view put at its old name since, or took away from it, which the
		// chain passes, by that name: the view's own, which the disk that missed the chain does not hold, its folder
		// still there (flaw 44's cases at the old name, the maintainer's remedy of 2026-12-05, "made-past"; MadePast).
		// The chain's own renames are none of it: a rename back puts the folder itself there.
		if chained && o.id > start && !slices.Contains(steps, o.id) {
			var past bool
			var rest string
			if past, made, rest = MadePast(o.kind, o.lpath, o.lpath2, path, made); past {
				names = []string{rest}
			}
		}
		if o.id < since || o.id <= same {
			continue
		}
		for _, at := range names {
			for _, p := range []string{path, target} {
				// Past that rename, only an operation at or above one of its names holds it: one strictly inside, a
				// file made, written, deleted or renamed below them, leaves it the last of the view there (specs.md
				// §15.12; the maintainer's remedy, 2026-12-04).
				if at != "" && (below(p, at) || same == 0 && below(at, p)) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// viewKeyed says whether a folder's rename of the view keyed a disk with the folder whose inode is key: the key
// view_holders gives that disk, or, with none, the one the rename journaled of its own disk (jobs.keyedHolders).
func viewKeyed(ctx context.Context, tx *sql.Tx, id int64, disk, key string) (bool, error) {
	const keyedSQL = `SELECT COALESCE(
		(SELECT NULLIF(folder_key, '') FROM view_holders WHERE view_op_id = ? AND disk_id = ?),
		(SELECT NULLIF(file_key, '') FROM view_ops WHERE id = ? AND disk_id = ?), '')`
	var got string
	if err := tx.QueryRowContext(ctx, keyedSQL, id, disk, id, disk).Scan(&got); err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return got == key, nil
}

// viewKeyedElsewhere says whether a folder's rename of the view keyed another disk than disk with the folder at says
// that disk holds, by its inode (viewKeyed).
func viewKeyedElsewhere(ctx context.Context, tx *sql.Tx, id int64, disk string, at map[string]string) (bool, error) {
	for _, other := range slices.Sorted(maps.Keys(at)) {
		if other == disk || at[other] == "" {
			continue
		}
		keyed, err := viewKeyed(ctx, tx, id, other, at[other])
		if err != nil || keyed {
			return keyed, err
		}
	}
	return false, nil
}

// ViewHoldsRename says what BeginHeldRename would read of the view's journal for that rename, before anything is made
// for it, such as the folders missing on the way to its target.
func ViewHoldsRename(ctx context.Context, db *sql.DB, disk, path, target, fileKey string, hold *ViewHold) (bool, error) {
	var held bool
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		held, err = viewHoldsRename(ctx, tx, disk, path, target, fileKey, hold)
		return err
	})
	return held, err
}

// NextViewOp gives the id the view's next operation will have, at least: one past the last journaled (specs.md §21.2).
func NextViewOp(ctx context.Context, db *sql.DB) (int64, error) {
	var next int64
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM view_ops").Scan(&next); err != nil {
		return 0, fmt.Errorf("view journal: %w", err)
	}
	return next, nil
}

// NameViewFolder says, of a folder's rename through the view still planned, the disk its next rename runs on and that
// folder's inode there, committed before that rename, so that its reprise knows the folder by its inode (specs.md
// §9, §21.2; conformance/models/README.md, flaw 19, the maintainer's remedy, 2026-11-24).
func NameViewFolder(ctx context.Context, db *sql.DB, id int64, disk, fileKey string) error {
	if _, err := db.ExecContext(ctx, "UPDATE view_ops SET disk_id = ?, file_key = ? WHERE id = ? AND state = 'planned'", disk, fileKey, id); err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	return nil
}

// KeyViewHolder says, of a folder's rename through the view still planned, the inode of the folder a holder holds at
// the old name, committed before the view renames it there: a holder that holds that folder at the new name made the
// rename, and what it holds below the old name since is a user's (specs.md §9, §21.2; conformance/models/README.md,
// flaw 42, the maintainer's remedy of 2026-12-05, "holder-keys"). Of a folder made, the folder it made, before it is
// done; of a folder's removal, the folder a holder holds at the name, before the view removes it there: a pass takes
// away from a disk the removal skipped only that folder (the maintainer's remedy of 2026-12-08, "keyed-left").
func KeyViewHolder(ctx context.Context, db *sql.DB, id int64, disk, folderKey string) error {
	const keySQL = `UPDATE view_holders SET folder_key = ?
		WHERE view_op_id = ? AND disk_id = ? AND EXISTS (SELECT 1 FROM view_ops WHERE id = ? AND state = 'planned')`
	if _, err := db.ExecContext(ctx, keySQL, folderKey, id, disk, id); err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	return nil
}

// ViewLeftKey gives the inode, in decimal, of the folder a disk holds at a name as the view's journal and the catalog
// know it, for a removal of that name, journaled as operation before, that holds no handle on that disk: the folder a
// pass takes away there once it is empty (specs.md §21.2; conformance/models/README.md, flaw 54, the maintainer's
// remedy of 2026-12-08, "keyed-left"). It is the folder the last operation of the view before it, not undone, put
// there, as it keyed it on that disk: a make there, or a folder's rename onto that name; unless a later one took a
// folder away from that name there, a removal or a folder's rename from it. Else it is the one the disk's entry there
// records, but for a folder an operation of the view took away from that name and never put back: a rename of the view
// whose disk's walk waited there leaves the entry recording it. The entry wins too where it records another folder,
// born after the operation that put the view's there was journaled: a user's, made there since. "" when none is known,
// as before migration 0034: the folder stays, as a pass takes away none it cannot know.
func ViewLeftKey(ctx context.Context, db *sql.DB, before int64, disk, path string) (string, error) {
	// The operations onto the name, then those at it, each by its index (view_ops_folders_to, view_ops_folders).
	const opsSQL = `SELECT o.id, 1, h.folder_key, o.at_ns FROM view_ops o JOIN view_holders h ON h.view_op_id = o.id
			WHERE o.folder = 1 AND o.lpath2 = ?1 AND o.kind = 'rename' AND o.id < ?2 AND h.disk_id = ?3
				AND o.state <> 'undone' AND COALESCE(h.folder_key, '') <> ''
		UNION ALL
		SELECT o.id, o.kind = 'mkdir', h.folder_key, o.at_ns FROM view_ops o JOIN view_holders h ON h.view_op_id = o.id
			WHERE o.folder = 1 AND o.lpath = ?1 AND o.kind IN ('mkdir', 'rmdir', 'rename') AND o.id < ?2 AND h.disk_id = ?3
				AND o.state <> 'undone' AND COALESCE(h.folder_key, '') <> ''
		ORDER BY 1`
	at := []byte(path)
	rows, err := db.QueryContext(ctx, opsSQL, at, before, disk)
	if err != nil {
		return "", fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var cur string
	var curAt int64
	gone := map[string]bool{}
	for rows.Next() {
		var id int64
		var put bool
		var key string
		var atNS int64
		if err := rows.Scan(&id, &put, &key, &atNS); err != nil {
			return "", fmt.Errorf("view journal: %w", err)
		}
		if put {
			cur, curAt = key, atNS
			delete(gone, key)
		} else {
			cur = ""
			gone[key] = true
		}
	}
	// Closed before the entry is read, so that the two never hold two connections at once.
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return "", fmt.Errorf("view journal: %w", err)
	}
	var entry sql.NullString
	var born sql.NullInt64
	err = db.QueryRowContext(ctx, "SELECT file_key, btime_ns FROM entries WHERE disk_id = ? AND lpath = ? AND kind = 'dir'", disk, at).Scan(&entry, &born)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("entries: %w", err)
	}
	switch e := entry.String; {
	case e == "" || gone[e]:
		return cur, nil
	case cur == "" || born.Valid && born.Int64 > curAt:
		return e, nil
	}
	return cur, nil
}

// HoldViewOp says that the view holds open again a write or a new file it journaled, done and not taken in yet. It
// waits, as a new held write does, while a move of Atoll's own of that copy is planned: ErrMovePlanned. No such move
// is journaled while the row is not taken in (TrashStart.ViewFree), and this keeps it so whatever journaled one.
func HoldViewOp(ctx context.Context, db *sql.DB, id int64) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		var disk string
		var path []byte
		switch err := tx.QueryRowContext(ctx, "SELECT disk_id, lpath FROM view_ops WHERE id = ?", id).Scan(&disk, &path); {
		case errors.Is(err, sql.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("view journal: %w", err)
		}
		if planned, err := movePlannedAt(ctx, tx, disk, string(path)); err != nil || planned {
			return cmpErr(err, ErrMovePlanned)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE view_ops SET state = 'open' WHERE id = ? AND state = 'done' AND taken_ns IS NULL", id); err != nil {
			return fmt.Errorf("view journal: %w", err)
		}
		return nil
	})
}

// ReleaseViewOp says that the view let go of its last handle on a file it held open: done.
func ReleaseViewOp(ctx context.Context, db *sql.DB, id int64) error {
	if _, err := db.ExecContext(ctx, "UPDATE view_ops SET state = 'done' WHERE id = ? AND state = 'open'", id); err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	return nil
}

// ReleaseViewOps says that the view holds nothing open, as at its start: every row held open is done.
func ReleaseViewOps(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, "UPDATE view_ops SET state = 'done' WHERE state = 'open'"); err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	return nil
}

// TrashDisk is the disk of the copy a deletion or a replacement sent to the trash: Disk, or, for a replacement whose
// disk held no copy at the new name, the disk that name was presented from, which its operation of ops names (specs.md
// §9, §21.2; the maintainer's decision 8 of 2026-12-09). Of any other operation it is Disk: a move's operation of ops
// is on the disk it leaves once its part is at its name (ViewMoveTrash), which Disk2 says.
func (v *ViewOp) TrashDisk() string {
	if v.Kind == ViewReplace && v.OpDisk != "" {
		return v.OpDisk
	}
	return v.Disk
}

// Path2OrPath is the path of the copy an operation sent to the trash: the name a replacement landed on, the path
// of a deletion.
func (v *ViewOp) Path2OrPath() string {
	if v.Kind == ViewReplace {
		return v.Path2
	}
	return v.Path
}

const openViewOpsSQL = `
	SELECT id, kind, disk_id, lpath, COALESCE(lpath2, x''), folder, COALESCE(file_key, ''), COALESCE(op_id, 0), state, at_ns,
		COALESCE(disk2_id, ''), COALESCE((SELECT o.kind FROM ops o WHERE o.id = view_ops.op_id), ''),
		COALESCE((SELECT o.file_key FROM ops o WHERE o.id = view_ops.op_id), ''), uid, pid,
		COALESCE((SELECT o.disk_id FROM ops o WHERE o.id = view_ops.op_id), ''), COALESCE(rename_op_id, 0), presented_id
	FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone' ORDER BY id`

// viewOpsOnSinceSQL is openViewOpsSQL for every operation on a disk journaled at or after a time, taken in or not,
// undone or not: those made on it, and a replacement made on another whose copy went to this one's trash (TrashDisk).
var viewOpsOnSinceSQL = strings.Replace(openViewOpsSQL, "taken_ns IS NULL AND state <> 'undone'",
	"(disk_id = ?1 OR kind = 'replace' AND (SELECT o.disk_id FROM ops o WHERE o.id = view_ops.op_id) = ?1) AND at_ns >= ?2", 1)

// ViewFolderKey gives the inode, in decimal, of the folder the last folder's rename of the view from one name to
// another, done, taken in or not, keyed on a disk before it renamed it there (view_holders.folder_key): "" when no such
// rename is journaled, or when it keyed none there, as on a disk the view held no handle on; and the time that rename
// was journaled, in Unix nanoseconds UTC, 0 when there is none. A pass's rename of a folder between those names on that
// disk takes only that folder (specs.md §21.2; conformance/models/README.md, flaw 48, the maintainer's remedy of
// 2026-12-06, "keyed-rename"), and not one born after that time, whatever its inode, as a filesystem hands a freed inode
// out again (the maintainer's remedy of 2026-12-06, "born-after" everywhere).
func ViewFolderKey(ctx context.Context, db *sql.DB, disk, from, to string) (string, int64, error) {
	var id, at int64
	err := db.QueryRowContext(ctx, "SELECT id, at_ns FROM view_ops WHERE kind = ? AND folder = 1 AND state = ? AND lpath = ? AND lpath2 = ? ORDER BY id DESC LIMIT 1",
		ViewRename, OpDone, []byte(from), []byte(to)).Scan(&id, &at)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", 0, nil
	case err != nil:
		return "", 0, fmt.Errorf("view journal: %w", err)
	}
	var key sql.NullString
	err = db.QueryRowContext(ctx, "SELECT folder_key FROM view_holders WHERE view_op_id = ? AND disk_id = ?", id, disk).Scan(&key)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", at, nil
	case err != nil:
		return "", 0, fmt.Errorf("view journal: %w", err)
	}
	return key.String, at, nil
}

// ViewFolderUnkeyedSince gives the time, in Unix nanoseconds UTC, at which the last folder's rename of the view from one
// name to another, done, taken in or not, was journaled, when it journaled a disk as a holder with no key and keyed
// another holder: false when no such rename is journaled, when it keyed that disk or did not hold it, or when it keyed
// none, as one journaled before holders were keyed. A folder at the old name on that disk born after that time is a
// user's, made since, which a pass's rename between those names does not take (specs.md §21.2;
// conformance/models/README.md, flaw 47, the maintainer's remedy of 2026-12-06, "born-after").
func ViewFolderUnkeyedSince(ctx context.Context, db *sql.DB, disk, from, to string) (int64, bool, error) {
	var id, at int64
	err := db.QueryRowContext(ctx, "SELECT id, at_ns FROM view_ops WHERE kind = ? AND folder = 1 AND state = ? AND lpath = ? AND lpath2 = ? ORDER BY id DESC LIMIT 1",
		ViewRename, OpDone, []byte(from), []byte(to)).Scan(&id, &at)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("view journal: %w", err)
	}
	const unkeyedSQL = `SELECT
		EXISTS (SELECT 1 FROM view_holders WHERE view_op_id = ? AND disk_id = ? AND COALESCE(folder_key, '') = '')
		AND EXISTS (SELECT 1 FROM view_holders WHERE view_op_id = ? AND COALESCE(folder_key, '') <> '')`
	var unkeyed bool
	if err := db.QueryRowContext(ctx, unkeyedSQL, id, disk, id).Scan(&unkeyed); err != nil {
		return 0, false, fmt.Errorf("view journal: %w", err)
	}
	if !unkeyed {
		return 0, false, nil
	}
	return at, true, nil
}

// OpenViewOps gives the operations of the view that no pass has taken in, planned or done, by id: what the view
// presents over the catalog's rows (specs.md §21.2).
func OpenViewOps(ctx context.Context, db *sql.DB) ([]ViewOp, error) {
	return readViewOps(ctx, db, openViewOpsSQL)
}

type putAt struct {
	disk, key string
}

func lastPutAt(ctx context.Context, db *sql.DB, open []*ViewOp) (map[int64]putAt, error) {
	at := map[string]putAt{}
	for _, v := range open {
		at[v.Path2] = putAt{}
	}
	rows, err := db.QueryContext(ctx, `
		SELECT id, kind, disk_id, lpath, COALESCE(lpath2, x''), COALESCE(file_key, '') FROM view_ops
		WHERE folder = 0 AND state = 'done' AND id < ? ORDER BY id`, open[len(open)-1].ID)
	if err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out, next := map[int64]putAt{}, 0
	for rows.Next() {
		var id int64
		var kind string
		var path, path2 []byte
		var put putAt
		if err := rows.Scan(&id, &kind, &put.disk, &path, &path2, &put.key); err != nil {
			return nil, fmt.Errorf("view journal: %w", err)
		}
		for ; open[next].ID <= id; next++ {
			out[open[next].ID] = at[open[next].Path2]
		}
		if _, asked := at[string(path)]; asked {
			at[string(path)] = putAt{}
		}
		if _, asked := at[string(path2)]; asked {
			if kind != ViewRename && kind != ViewReplace {
				put = putAt{}
			}
			at[string(path2)] = put
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	for ; next < len(open); next++ {
		out[open[next].ID] = at[open[next].Path2]
	}
	return out, nil
}

func PresentNow(ctx context.Context, db *sql.DB, open []ViewOp, apply bool) error {
	var asked []*ViewOp
	for i := range open {
		if v := &open[i]; v.Kind == ViewReplace && !v.Folder && v.Presented.Valid {
			asked = append(asked, v)
		}
	}
	if len(asked) == 0 {
		return nil
	}
	last, err := lastPutAt(ctx, db, asked)
	if err != nil {
		return err
	}
	for _, v := range asked {
		put := last[v.ID]
		if put.key == "" {
			continue
		}
		id, err := heldAt(ctx, db, v, put)
		if err != nil {
			return err
		}
		if id == 0 || id == v.Presented.Int64 {
			continue
		}
		v.Presented.Int64 = id
		if !apply {
			continue
		}
		if _, err := db.ExecContext(ctx, "UPDATE view_ops SET presented_id = ? WHERE id = ?", id, v.ID); err != nil {
			return fmt.Errorf("view journal: %w", err)
		}
	}
	return nil
}

func heldAt(ctx context.Context, db *sql.DB, v *ViewOp, put putAt) (int64, error) {
	known, err := KnownCopiesByKey(ctx, db, put.disk, []string{put.key})
	if err != nil {
		return 0, err
	}
	own, err := KnownCopiesByKey(ctx, db, v.Disk, []string{v.FileKey})
	if err != nil {
		return 0, err
	}
	var id int64
	for _, k := range known {
		if k.Path == v.Path2 && (id == 0 || k.FileID < id) && !slices.ContainsFunc(own, func(o KnownCopy) bool { return o.FileID == k.FileID }) {
			id = k.FileID
		}
	}
	return id, nil
}

func ViewPutAt(ctx context.Context, db *sql.DB, disk, path, fileKey string) (bool, error) {
	var put bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone' AND disk_id = ?1 AND folder = 0
		AND (kind IN ('rename', 'replace') AND lpath2 = ?2 AND file_key = ?3 OR kind IN ('create', 'move') AND lpath = ?2))`,
		disk, []byte(path), fileKey).Scan(&put)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return put, nil
}

func ViewPutBefore(ctx context.Context, db *sql.DB, disk, path, fileKey string, beforeNS int64) (sql.NullInt64, error) {
	var at sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT max(at_ns) FROM view_ops WHERE disk_id = ? AND file_key = ? AND lpath2 = ? AND at_ns < ?
		AND state = 'done' AND folder = 0 AND kind IN ('rename', 'replace')`, disk, fileKey, []byte(path), beforeNS).Scan(&at)
	if err != nil {
		return at, fmt.Errorf("view journal: %w", err)
	}
	return at, nil
}

// ViewOpsOnSince gives every operation of the view on a disk journaled at or after a time in Unix nanoseconds UTC, in
// the order of their ids, taken in or not, undone or not (jobs.viewTouchedOnly).
func ViewOpsOnSince(ctx context.Context, db *sql.DB, disk string, since int64) ([]ViewOp, error) {
	return readViewOps(ctx, db, viewOpsOnSinceSQL, disk, since)
}

const viewTookAwaySQL = `
	SELECT v.lpath FROM view_ops v
	WHERE v.id < ?1 AND v.state = 'done' AND v.folder = 0 AND v.kind IN ('rename', 'replace') AND (v.lpath = ?2 OR v.lpath2 = ?2)
		AND (EXISTS (SELECT 1 FROM copies c WHERE c.file_id = ?3 AND c.disk_id = v.disk_id AND c.file_key = v.file_key)
			OR EXISTS (SELECT 1 FROM view_ops r WHERE r.disk_id = v.disk_id AND r.file_key = v.file_key AND r.id < v.id AND r.presented_id = ?3
				AND r.kind = 'replace' AND r.state = 'done' AND r.folder = 0))
	ORDER BY v.id DESC LIMIT 1`

func MadeThroughView(ctx context.Context, db *sql.DB, open []ViewOp) (map[string]int64, error) {
	made := map[string]int64{}
	if !slices.ContainsFunc(open, func(v ViewOp) bool { return !v.Folder && v.FileKey != "" }) {
		return made, nil
	}
	rows, err := db.QueryContext(ctx, `
		SELECT kind, disk_id, lpath, lpath2, coalesce(file_key, ''), at_ns FROM view_ops
		WHERE folder = 0 AND state = 'done' AND kind IN ('create', 'rename', 'replace', 'unlink') ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	at := map[string]int64{}
	for rows.Next() {
		var kind, disk, key string
		var path, path2 []byte
		var atNS int64
		if err := rows.Scan(&kind, &disk, &path, &path2, &key, &atNS); err != nil {
			return nil, fmt.Errorf("view journal: %w", err)
		}
		from, to := disk+"\x00"+string(path), disk+"\x00"+string(path2)
		if kind == ViewCreate {
			at[from] = atNS
			continue
		}
		since, ok := at[from]
		delete(at, from)
		if kind != ViewUnlink {
			delete(at, to)
		}
		if !ok || key == "" {
			continue
		}
		made[disk+"\x00"+key] = since
		if kind != ViewUnlink {
			at[to] = since
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	return made, nil
}

func CopySeenSince(ctx context.Context, db *sql.DB, fileID int64, disk string) (int64, error) {
	var ns int64
	if err := db.QueryRowContext(ctx, "SELECT first_seen_ns FROM copies WHERE file_id = ? AND disk_id = ?", fileID, disk).Scan(&ns); err != nil {
		return 0, fmt.Errorf("copy on %q: %w", disk, err)
	}
	return ns, nil
}

func ChangedDirectlySince(ctx context.Context, db *sql.DB, f *FileRow, c *CopyRow, sinceNS int64) (bool, error) {
	var changed bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM files WHERE id = ?5 AND updated_ns > ?4) AND NOT EXISTS(SELECT 1 FROM view_ops
		WHERE disk_id = ?1 AND folder = 0 AND state <> 'undone' AND (taken_ns IS NULL OR taken_ns > ?4) AND (at_ns > ?4 OR ?6 <= ?4)
		AND (file_key = ?3 AND kind IN ('replace', 'rename', 'link') OR lpath = ?2 AND kind IN ('create', 'write', 'move')))`,
		c.Disk, []byte(c.Place(f)), c.FileKey.String, sinceNS, f.ID, c.CtimeNS.Int64).Scan(&changed)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return changed, nil
}

func SavedFor(ctx context.Context, db *sql.DB, v *ViewOp) (int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT lpath, lpath2, COALESCE(presented_id, 0) FROM view_ops WHERE disk_id = ? AND file_key = ? AND id < ?
		AND state = 'done' AND folder = 0 AND kind IN ('rename', 'replace') ORDER BY id DESC`, v.Disk, v.FileKey, v.ID)
	if err != nil {
		return 0, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	place, saved := v.Path, int64(0)
	for rows.Next() {
		var from, to []byte
		var presented int64
		if err := rows.Scan(&from, &to, &presented); err != nil {
			return 0, fmt.Errorf("view journal: %w", err)
		}
		if string(to) != place {
			break
		}
		place, saved = string(from), presented
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("view journal: %w", err)
	}
	return saved, nil
}

func CreatedThroughView(ctx context.Context, db *sql.DB, v *ViewOp) (bool, error) {
	var made bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM view_ops WHERE id < ? AND disk_id = ? AND lpath = ? AND folder = 0
		AND kind = 'create' AND state <> 'undone')`, v.ID, v.Disk, []byte(v.Path)).Scan(&made)
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return made, nil
}

func ViewTookAway(ctx context.Context, db *sql.DB, before int64, name string, fileID int64) (bool, error) {
	var from []byte
	err := db.QueryRowContext(ctx, viewTookAwaySQL, before, []byte(name), fileID).Scan(&from)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return string(from) == name, nil
}

func readViewOps(ctx context.Context, db *sql.DB, query string, args ...any) ([]ViewOp, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	list := []ViewOp{}
	for rows.Next() {
		var v ViewOp
		var path, path2 []byte
		var uid, pid sql.NullInt64
		if err := rows.Scan(&v.ID, &v.Kind, &v.Disk, &path, &path2, &v.Folder, &v.FileKey, &v.OpID, &v.State, &v.AtNS, &v.Disk2, &v.OpKind, &v.OpFileKey, &uid, &pid, &v.OpDisk, &v.RenameOp, &v.Presented); err != nil {
			return nil, fmt.Errorf("view journal: %w", err)
		}
		v.Path, v.Path2 = string(path), string(path2)
		if uid.Valid {
			v.Asker = &ViewAsker{UID: uint32(uid.Int64), PID: uint32(pid.Int64)} //nolint:gosec // the schema keeps both in range
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	if err := readHolders(ctx, db, list); err != nil {
		return nil, err
	}
	return list, nil
}

// readHolders gives each folder's rename of a list of the view's open operations, in the order of their ids, the disks
// journaled as holding the folder, and the folder's inode the view journaled on each before it renamed it there. Those rows never change once their rename is journaled, so it reads them from the
// first id of the list on, whatever a pass took in since the list was read.
func readHolders(ctx context.Context, db *sql.DB, list []ViewOp) error {
	if len(list) == 0 {
		return nil
	}
	rows, err := db.QueryContext(ctx, "SELECT view_op_id, disk_id, folder_key FROM view_holders WHERE view_op_id >= ? ORDER BY view_op_id, disk_id", list[0].ID)
	if err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var disk string
		var key sql.NullString
		if err := rows.Scan(&id, &disk, &key); err != nil {
			return fmt.Errorf("view journal: %w", err)
		}
		at, found := slices.BinarySearchFunc(list, id, func(v ViewOp, id int64) int { return cmp.Compare(v.ID, id) })
		if !found {
			continue
		}
		list[at].Holders = append(list[at].Holders, disk)
		if key.String != "" {
			if list[at].HolderKeys == nil {
				list[at].HolderKeys = map[string]string{}
			}
			list[at].HolderKeys[disk] = key.String
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	return nil
}

const dropLinksTakenAwaySQL = `
	DELETE FROM entries WHERE kind = 'symlink' AND EXISTS(SELECT 1 FROM view_ops v JOIN disks d ON d.id = v.disk_id
		WHERE v.disk_id = entries.disk_id AND v.lpath = entries.lpath AND d.state = 'missing' AND v.state = 'done' AND NOT v.folder
			AND v.kind IN ('unlink', 'rename', 'replace')
			AND NOT EXISTS(SELECT 1 FROM view_ops w WHERE w.id > v.id AND w.disk_id = v.disk_id AND w.state <> 'undone'
				AND (w.lpath = v.lpath OR w.lpath2 = v.lpath))
			AND v.id IN `

// TakeViewOps says that a pass took operations of the view in (specs.md §21.2).
func TakeViewOps(ctx context.Context, db *sql.DB, ids []int64, nowNS int64) error {
	if len(ids) == 0 {
		return nil
	}
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		for chunk := range slices.Chunk(ids, 500) {
			args := []any{nowNS}
			for _, id := range chunk {
				args = append(args, id)
			}
			list := "(?" + strings.Repeat(", ?", len(chunk)-1) + ")"
			if _, err := tx.ExecContext(ctx, "UPDATE view_ops SET taken_ns = ? WHERE taken_ns IS NULL AND id IN "+list, args...); err != nil {
				return fmt.Errorf("view journal: %w", err)
			}
			if _, err := tx.ExecContext(ctx, dropLinksTakenAwaySQL+list+")", args[1:]...); err != nil {
				return fmt.Errorf("entries: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("view journal: %w", err)
	}
	return nil
}

// longestBelowSQL reads the copies below a folder through files' unique index on lpath, those behind at an old path
// through copies_old, and the entries through their key, as each holds the paths in byte order: ?2 is the folder
// followed by "/", ?3 by "0", the byte after it.
const longestBelowSQL = `
	SELECT COALESCE(max(n), 0) FROM (
		SELECT length(f.lpath) AS n FROM files f JOIN copies c ON c.file_id = f.id
			WHERE f.lpath >= ?2 AND f.lpath < ?3 AND c.disk_id = ?1 AND c.old_lpath IS NULL
		UNION ALL SELECT length(old_lpath) FROM copies WHERE disk_id = ?1 AND old_lpath >= ?2 AND old_lpath < ?3
		UNION ALL SELECT length(lpath) FROM entries WHERE disk_id = ?1 AND lpath >= ?2 AND lpath < ?3)`

// LongestBelow gives the length in bytes of the longest path a disk holds below a folder, 0 when it holds none: what a
// rename of that folder must still fit in its branch (specs.md §15.8, §21.2).
func LongestBelow(ctx context.Context, db *sql.DB, disk, folder string) (int, error) {
	var n int
	if err := db.QueryRowContext(ctx, longestBelowSQL, disk, []byte(folder+"/"), []byte(folder+"0")).Scan(&n); err != nil {
		return 0, fmt.Errorf("catalog: %w", err)
	}
	return n, nil
}

// OpByID gives an operation of the journal, and false when there is none of that id.
func OpByID(ctx context.Context, db *sql.DB, id int64) (Op, bool, error) {
	var op Op
	var path, path2 []byte
	err := db.QueryRowContext(ctx, "SELECT id, disk_id, kind, path, COALESCE(path2, x''), COALESCE(file_key, ''), COALESCE(link, 0) FROM ops WHERE id = ?", id).
		Scan(&op.ID, &op.Disk, &op.Kind, &path, &path2, &op.FileKey, &op.Link)
	switch {
	case isNoRows(err):
		return Op{}, false, nil
	case err != nil:
		return Op{}, false, fmt.Errorf("journal: %w", err)
	}
	op.Path, op.Path2 = string(path), string(path2)
	return op, true, nil
}

// FolderDisks gives the disks whose entry says a folder is at a path, in byte order.
func FolderDisks(ctx context.Context, db *sql.DB, path string) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT disk_id FROM entries WHERE lpath = ? AND kind = 'dir' ORDER BY disk_id", []byte(path))
	if err != nil {
		return nil, fmt.Errorf("entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var disk string
		if err := rows.Scan(&disk); err != nil {
			return nil, fmt.Errorf("entries: %w", err)
		}
		out = append(out, disk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("entries: %w", err)
	}
	return out, nil
}

const copyPlacedOnSQL = `SELECT EXISTS (SELECT 1 FROM copies AS c JOIN files AS f ON f.id = c.file_id
		WHERE c.disk_id = ?1 AND c.file_id IN (SELECT file_id FROM copies WHERE disk_id = ?1 AND old_lpath = ?2 UNION SELECT id FROM files WHERE lpath = ?2)
			AND (c.old_lpath = ?2 OR (c.old_lpath IS NULL AND f.lpath = ?2)))`

// CopyPlacedOn says whether a copy on a disk sits at a path by the catalog: its old path while it has not followed its
// file's rename, its file's path otherwise.
func CopyPlacedOn(ctx context.Context, db *sql.DB, disk, path string) (bool, error) {
	var there bool
	err := db.QueryRowContext(ctx, copyPlacedOnSQL, disk, []byte(path)).Scan(&there)
	if err != nil {
		return false, fmt.Errorf("copies: %w", err)
	}
	return there, nil
}

// FileHeldOn says whether a disk holds a copy of the file at a path by the catalog, at that path: one that sits there
// behind, its file renamed since, is another file's.
func FileHeldOn(ctx context.Context, db *sql.DB, disk, path string) (bool, error) {
	var there bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM copies AS c JOIN files AS f ON f.id = c.file_id
		WHERE c.disk_id = ?1 AND c.old_lpath IS NULL AND f.lpath = ?2)`, disk, []byte(path)).Scan(&there)
	if err != nil {
		return false, fmt.Errorf("copies: %w", err)
	}
	return there, nil
}

// viewDeletionOf says that an operation of ops sent a copy to the trash for a deletion or a replacement through the
// view, which a user made: ?1 the operation's id.
const viewDeletionOf = "SELECT 1 FROM view_ops v WHERE v.op_id = ?1 AND v.kind IN ('unlink', 'replace')"

// IsViewDeletion says whether an operation of the journal sent a copy to the trash for a deletion or a replacement a
// user made through Atoll's own view: a user's, never Atoll's own. What a move of the view sent there is Atoll's own
// (specs.md §15.5, §21.2).
func IsViewDeletion(ctx context.Context, db *sql.DB, opID int64) (bool, error) {
	var is bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS("+viewDeletionOf+")", opID).Scan(&is); err != nil {
		return false, fmt.Errorf("view journal: %w", err)
	}
	return is, nil
}

// groupHoldersSQL reads the files below a folder through files' unique index on lpath, ?1 the folder followed by "/",
// ?2 by "0", the byte after it.
const groupHoldersSQL = `
	SELECT c.disk_id, f.lpath FROM files f JOIN copies c ON c.file_id = f.id
	WHERE f.lpath >= ?1 AND f.lpath < ?2 AND c.state <> 'pending'`

// GroupHolders counts, for each disk, the files below a folder with a copy there that is not pending: those directly in
// it, or those at any depth below it when deep says so, that in says are of the group. It is what colocate weighs of a
// disk for a file new in that folder (specs.md §12.4).
func GroupHolders(ctx context.Context, db *sql.DB, folder string, deep bool, in func(path string) bool) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, groupHoldersSQL, []byte(folder+"/"), []byte(folder+"0"))
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var disk string
		var path []byte
		if err := rows.Scan(&disk, &path); err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if (deep || !strings.Contains(string(path[len(folder)+1:]), "/")) && in(string(path)) {
			out[disk]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return out, nil
}

func CopyMadeAgainAt(ctx context.Context, db *sql.DB, disk, name, last string, fromNS, toNS int64) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `SELECT c.file_id FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ?1 AND f.lpath = ?2 AND COALESCE(c.old_lpath, f.lpath) IN (?2, ?3) AND c.file_key IS NULL AND c.state <> 'pending'
			AND c.first_seen_ns BETWEEN ?4 AND ?5`, disk, []byte(name), []byte(last), fromNS, toNS).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("copy on %q: %w", disk, err)
	}
	return id, nil
}
