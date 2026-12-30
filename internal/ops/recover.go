package ops

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// Op is one operation of the journal.
type Op = catalog.Op

// Recovered says what a reprise did on a disk.
type Recovered struct {
	// Finished says that a move finished, so that what depends on the copies must be worked out again.
	Finished bool
	// Restored holds the restores it finished: a retry of that command must not take the next older
	// entry of a path for what it asks.
	Restored []RestoredPath
	// Trashed holds the operations it finished that sent a copy to the trash: those entries could
	// not be seen until now, so the command that finished them must not purge them too.
	Trashed []int64
	// Disagree counts the operations it left planned as a name and its file's record disagree.
	Disagree int
	// Unreadable holds the repairs it left planned as a chunk of the copy cannot be read, each with its error: once the
	// disk confirms, the chunk's fault, and ResolveRepairConfirmed resolves them (specs.md §16.1, invariant 4).
	Unreadable []UnreadableRepair
}

// UnreadableRepair is a repair whose reprise could not read a chunk of its copy.
type UnreadableRepair struct {
	Op  Op
	Err error
}

// RestoredPath is a restore a reprise finished.
type RestoredPath struct {
	Path string
	Op   int64
}

// Recover resolves the operations of this disk left planned, in the order given (specs.md §17.2).
// An error wrapping ErrDiskLost means that the disk cannot go on, and any other that one operation
// stays planned, which the next run looks at again.
func (d *Disk) Recover(ctx context.Context, db *sql.DB, list []Op, nowNS int64, retention time.Duration) (*Recovered, error) {
	out := &Recovered{}
	if err := d.parksDurable(list); err != nil {
		return out, err
	}
	var stayed error
	for i := range list {
		if list[i].Disk != d.ID {
			continue
		}
		if err := ctx.Err(); err != nil {
			return out, fmt.Errorf("reprise: %w", err)
		}
		if err := d.recoverOne(ctx, db, &list[i], nowNS, retention, out); err != nil {
			if errors.Is(err, ErrDiskLost) {
				return out, err
			}
			if errors.Is(err, ErrChunkUnreadable) {
				// In out.Unreadable, for the caller to confirm the disk and resolve it.
				continue
			}
			slog.Warn("an operation stays planned", "disk", d.ID, "op", list[i].ID, "error", err)
			stayed = errors.Join(stayed, err)
			if errors.Is(err, ErrNamesDisagree) {
				out.Disagree++
			}
		}
	}
	return out, stayed
}

// ResolveNow resolves one operation at once, as a reprise would, after a move that failed, and says
// whether the look found that the move went through, and finished it.
func (d *Disk) ResolveNow(ctx context.Context, db *sql.DB, op *Op, nowNS int64, retention time.Duration) (bool, error) {
	out := &Recovered{}
	err := d.recoverOne(ctx, db, op, nowNS, retention, out)
	return out.Finished, err
}

// ResolveTrashNow is ResolveNow for a move to the trash of a copy that no row of the catalog records, as the copy a move
// of Atoll's own view leaves on a full disk (specs.md §21.2): row is what the move compared the copy with right before
// it, which the file at the target is compared with as a reprise compares it with a copy's row (§17.2). A copy that a
// row records is resolved by ResolveNow, with that row.
func (d *Disk) ResolveTrashNow(ctx context.Context, db *sql.DB, op *Op, row *catalog.KnownCopy, nowNS int64, retention time.Duration) (bool, error) {
	if op.Kind != catalog.OpTrash || op.Link != 0 {
		return false, fmt.Errorf("reprise: operation %d is no move of a copy to the trash", op.ID)
	}
	if err := d.Verify(); err != nil {
		return false, err
	}
	out := &Recovered{}
	err := d.recoverTrash(ctx, db, op, row, nowNS, retention, out)
	return out.Finished, err
}

func (d *Disk) recoverOne(ctx context.Context, db *sql.DB, op *Op, nowNS int64, retention time.Duration, out *Recovered) error {
	if err := d.Verify(); err != nil {
		return err
	}
	switch op.Kind {
	case catalog.OpTrash:
		return d.recoverTrash(ctx, db, op, nil, nowNS, retention, out)
	case catalog.OpRestore:
		return d.recoverRestore(ctx, db, op, nowNS, out)
	case catalog.OpUnlink:
		if op.Link != 0 {
			return d.recoverDropLink(ctx, db, op)
		}
		return d.recoverUnlink(ctx, db, op, nowNS)
	case catalog.OpLink:
		return d.recoverMakeLink(ctx, db, op)
	case catalog.OpMkdir:
		return d.recoverMkdir(ctx, db, op, nowNS)
	case catalog.OpRmdir:
		return d.recoverRmdir(ctx, db, op, nowNS)
	case catalog.OpRename:
		if op.GivenUp {
			return d.recoverViewRename(ctx, db, op, out)
		}
		return d.recoverRename(ctx, db, op, nowNS, out)
	case catalog.OpCreate:
		return d.recoverCreate(ctx, db, op, nowNS, out)
	case catalog.OpUtimens:
		return d.recoverUtimens(ctx, db, op, nowNS)
	case catalog.OpChmod:
		return d.recoverChmod(ctx, db, op, nowNS)
	case catalog.OpXattr:
		return d.recoverXattrs(ctx, db, op, nowNS)
	case catalog.OpChown:
		return d.recoverChown(ctx, db, op, nowNS)
	case catalog.OpRepair:
		err := d.recoverRepair(ctx, db, op, nowNS)
		if errors.Is(err, ErrChunkUnreadable) {
			out.Unreadable = append(out.Unreadable, UnreadableRepair{Op: *op, Err: err})
		}
		return err
	default:
		return fmt.Errorf("reprise: operation %d: no reprise for %q", op.ID, op.Kind)
	}
}

// seen says what a name holds, compared with the file the operation moved.
func (d *Disk) seen(path []string, op *Op) (Seen, fsx.Stat, error) {
	st, there, err := d.stat(path)
	switch {
	case err != nil:
		return "", st, err
	case !there:
		return SeenAbsent, st, nil
	case st.Kind == fsx.KindFile && strconv.FormatUint(st.Ino, 10) == op.FileKey:
		return SeenSame, st, nil
	default:
		return SeenOther, st, nil
	}
}

// recoverTrash resolves a move to the trash left planned, by the table of specs.md §17.2, or, for one that Atoll's own
// view gave up (op.GivenUp), by that table as ResolveTrashGivenUp reads it. known is what the move compared the copy
// with, for a copy that no row of the catalog records; nil takes the copy's row.
func (d *Disk) recoverTrash(ctx context.Context, db *sql.DB, op *Op, known *catalog.KnownCopy, nowNS int64, retention time.Duration, out *Recovered) error {
	finish, warn, moved, err := d.trashNames(ctx, db, op, known)
	if err != nil {
		return err
	}
	if !finish {
		return d.Undo(ctx, db, op, warn, nowNS)
	}
	restart := catalog.Restart{DeletedNS: nowNS, ExpiresNS: AddRetention(nowNS, retention)}
	if err := catalog.FinishTrash(ctx, db, op, &restart, linksOf(&moved)); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	out.Finished = true
	out.Trashed = append(out.Trashed, op.ID)
	return nil
}

// ResolveViewTrash resolves a move to the trash of Atoll's own view, a deletion or a replacement, that a stop left
// planned or whose move failed, by the table of §17.2, as a reprise resolves one (specs.md §21.2): the names as the
// table says, each made durable, then whether it is done, and for one undone whether an op-undone event says so. The
// view commits it (catalog.FinishViewOp), as its copy keeps its row for the pass that takes the operation in. row is
// what the view compared the copy with right before the move, or nil for the copy's row in the catalog, the inode
// alone going for a copy that no row records.
func (d *Disk) ResolveViewTrash(ctx context.Context, db *sql.DB, op *Op, row *catalog.KnownCopy) (done, warn bool, err error) {
	if op.Kind != catalog.OpTrash || op.Link != 0 {
		return false, false, fmt.Errorf("reprise: operation %d is no move of a copy to the trash", op.ID)
	}
	if err := d.Verify(); err != nil {
		return false, false, err
	}
	done, warn, _, err = d.trashNames(ctx, db, op, row)
	if err != nil {
		return false, false, err
	}
	if !done {
		d.CleanTrash(op.Path2)
	}
	return done, warn, nil
}

// trashNames resolves the names of a move to the trash by the table of §17.2, and says whether the operation
// finishes, what the target holds then, and whether one that does not warns; it writes nothing to the catalog.
func (d *Disk) trashNames(ctx context.Context, db *sql.DB, op *Op, known *catalog.KnownCopy) (finish, warn bool, moved fsx.Stat, err error) {
	src, dst := d.rootPlace(op.Path), d.trashPlace(op.Path2)
	if op.Link != 0 {
		// The link guard's link went there, not the copy at the path (specs.md §17).
		src = d.linkPlace(op.Link)
	}
	// First, as these can be long, and nothing long may come between the looks and what they decide.
	if err := d.syncWay(dst); err != nil {
		return false, false, moved, err
	}
	// What the copy's row says of it, read before the looks, so that nothing long comes between them and what they
	// decide. A link has no row to be edited from: whatever its data holds now is what goes.
	var row catalog.KnownCopy
	switch {
	case op.Link != 0:
	case known != nil:
		row = *known
	default:
		if row, err = catalog.CopyOf(ctx, db, op.Disk, op.Path, op.FileKey); err != nil {
			return false, false, moved, fmt.Errorf("catalog: %w", err)
		}
	}
	// What a move through tmp/ left there under this operation's id goes first, the copy to one of its names, another
	// file back to the name it left (unpark, specs.md §17.2). A link of the guard goes by an unlink, never through tmp/.
	if op.Link == 0 {
		if err := d.unpark(op, &renamedCopy{KnownCopy: &row}, src, dst); err != nil {
			return false, false, moved, err
		}
	}
	source, _, err := d.seen(src, op)
	if err != nil {
		return false, false, moved, err
	}
	target, targetStat, err := d.seen(dst, op)
	if err != nil {
		return false, false, moved, err
	}
	changed, err := trashChanged(op, &row, target, source, &targetStat)
	if err != nil {
		return false, false, moved, err
	}
	// A move Atoll's own view gave up, at the removal of the disk its operation needed, puts the copy back (§25).
	resolve := ResolveTrash
	if op.GivenUp {
		resolve = ResolveTrashGivenUp
	}
	decision, err := resolve(target, source, changed)
	if err != nil {
		return false, false, moved, err
	}
	switch {
	case decision.RemoveTarget:
		if err := d.dropName(dst, op.FileKey, 0); err != nil {
			return false, false, moved, err
		}
	case decision.MoveBack:
		if err := d.moveBack(dst, src); err != nil {
			return false, false, moved, err
		}
	}
	if !decision.Finish {
		return false, decision.Warn, moved, d.syncFound(target, source, src, dst)
	}
	if err := d.finishNames(src, dst, decision.RemoveSource, op.FileKey, d.belowRoot(op)); err != nil {
		return false, false, moved, err
	}
	// Looked at again, as the source's name going moved its change time and link count.
	target, moved, err = d.seen(dst, op)
	if err != nil {
		return false, false, moved, err
	}
	if target != SeenSame {
		return false, true, moved, d.syncUndone(src, dst)
	}
	return true, false, moved, nil
}

// trashChanged says whether the file at the target of a move to the trash, by the copy's inode, is no longer what the
// copy's row says, by its size or its modification time (specs.md §17.2): the move, or link, moved its change time, so
// only those can tell, as the look of the link path compares them (§17.1, step 4). With the source holding that inode
// too, both names lead to one file, as no other file can have its inode while a name holds it, and changed says that it
// was edited in place since. The target's alone may be another file that took the copy's name before the move with the
// inode number of the copy just removed, and changed says that it is not the copy. No row of that inode says what the
// copy is: one file with two names may have been edited, so changed; the target's alone, as for a copy no pass recorded
// (§21.2), has its inode alone to go by. A link of the guard has no row, and whatever its data holds now is what goes.
func trashChanged(op *Op, row *catalog.KnownCopy, target, source Seen, st *fsx.Stat) (bool, error) {
	if op.Link != 0 || target != SeenSame {
		return false, nil
	}
	if !row.FileKey.Valid || row.FileKey.String != op.FileKey {
		return source == SeenSame, nil
	}
	return editedInPlace(row, st)
}

// editedInPlace says whether a file both names lead to is no longer what its row says. Link moved its
// change time, so only its size and modification time can tell.
func editedInPlace(row *catalog.KnownCopy, st *fsx.Stat) (bool, error) {
	now, err := solver.TimeNS(st.Mtime.Sec, st.Mtime.Nsec)
	if err != nil {
		return false, fmt.Errorf("reprise: %w", err)
	}
	return !row.Size.Valid || !row.MtimeNS.Valid || row.Size.Int64 != st.Size || row.MtimeNS.Int64 != now, nil
}

func (d *Disk) recoverRestore(ctx context.Context, db *sql.DB, op *Op, nowNS int64, out *Recovered) error {
	src, dst := d.trashPlace(op.Path2), d.rootPlace(op.Path)
	// First, as for a copy going to the trash.
	if err := d.syncWay(dst); err != nil {
		return err
	}
	// What the entry records of its file, read before the looks, so that nothing long comes between them and what they
	// decide.
	if err := catalog.EntryOf(ctx, db, op); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	source, sourceStat, err := d.seen(src, op)
	if err != nil {
		return err
	}
	target, st, err := d.seen(dst, op)
	if err != nil {
		return err
	}
	// Of the name that alone holds the entry's inode: both lead to one file, as no other can have it while a name holds it.
	changed := false
	switch {
	case target == SeenSame && source != SeenSame:
		changed = entryChanged(op.EntrySize, op.EntryMtimeNS, &st)
	case source == SeenSame && target != SeenSame:
		changed = entryChanged(op.EntrySize, op.EntryMtimeNS, &sourceStat)
	}
	decision, err := ResolveRestore(target, source, changed)
	if err != nil {
		return err
	}
	if !decision.Finish {
		if err := d.syncFound(target, source, src, dst); err != nil {
			return err
		}
		return d.Undo(ctx, db, op, decision.Warn, nowNS)
	}
	if err := d.finishNames(src, dst, decision.RemoveSource, op.FileKey, 0); err != nil {
		return err
	}
	// Looked at again, as for a copy going to the trash: what is there now is what gets recorded.
	target, st, err = d.seen(dst, op)
	if err != nil {
		return err
	}
	if target != SeenSame {
		return d.undoMove(ctx, db, op, src, dst, true, nowNS)
	}
	found, err := watch.FileFrom(op.Path, &st)
	if err != nil {
		return fmt.Errorf("reprise: %w", err)
	}
	if err := catalog.FinishRestore(ctx, db, op, nowNS, NewCopyOf(&found), linksOf(&st)); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	d.CleanTrash(op.Path2)
	out.Finished = true
	out.Restored = append(out.Restored, RestoredPath{Path: op.Path, Op: op.ID})
	return nil
}

// undoMove says that a move did not happen, once what it left is durable: a name that went back, or
// one that went, and so the file at the source, whose own record holds its names (specs.md §17.2). The
// way to the target was synced first.
func (d *Disk) undoMove(ctx context.Context, db *sql.DB, op *Op, src, dst []string, warn bool, nowNS int64) error {
	if err := d.syncUndone(src, dst); err != nil {
		return err
	}
	return d.Undo(ctx, db, op, warn, nowNS)
}

// syncFound is syncUndone for a move undone from what its two names hold: one whose file is at neither, with nothing at
// its target, left nothing there to make durable, and syncs neither folder. Another process of Atoll's may be moving that
// very file: its name here would go from the disk for good before the one it was given is there, and a power cut then
// would leave it neither, where a filesystem writes the two names of a rename apart (specs.md §17.2;
// conformance/models/README.md, flaw 119, the maintainer's remedy of 2026-12-19, "nothing moved, nothing synced").
func (d *Disk) syncFound(target, source Seen, src, dst []string) error {
	if target == SeenAbsent && source != SeenSame {
		return nil
	}
	return d.syncUndone(src, dst)
}

// syncUndone makes what an undone move left durable: the file at the source, then the folders of both names.
func (d *Disk) syncUndone(src, dst []string) error {
	if err := d.syncEntryAt(src); err != nil {
		return err
	}
	if err := d.syncFolder(src[:len(src)-1]); err != nil {
		return err
	}
	return d.syncFolder(dst[:len(dst)-1])
}

// Undo says that an operation did not happen, and clears the folders of the trash left empty: what it
// made, or those of an entry whose file is gone (specs.md §17.1).
func (d *Disk) Undo(ctx context.Context, db *sql.DB, op *Op, warn bool, nowNS int64) error {
	if err := catalog.Undo(ctx, db, op, warn, nowNS); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if op.Path2 != "" && op.Kind != catalog.OpRename && op.Kind != catalog.OpCreate {
		d.CleanTrash(op.Path2)
	}
	return nil
}

// recoverCreate resolves a copy left planned, by the table of specs.md §14.2: the target is the file's
// path now, and the source the part, both compared by inode with the operation's.
func (d *Disk) recoverCreate(ctx context.Context, db *sql.DB, op *Op, nowNS int64, out *Recovered) error {
	job, err := catalog.JobOfPart(ctx, db, op.Disk, op.Path2)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	target := op.Path
	if job != nil {
		target = job.Path
	}
	dst, part := d.rootPlace(target), d.tmpPlace(op.Path2)
	// First, as these can be long, and nothing long may come between the looks and what they decide.
	if err := d.syncWay(dst); err != nil {
		return err
	}
	if err := d.syncFolder(part[:len(part)-1]); err != nil {
		return err
	}
	atTarget, _, err := d.seen(dst, op)
	if err != nil {
		return err
	}
	inTmp, _, err := d.seen(part, op)
	if err != nil {
		return err
	}
	if atTarget != SeenSame {
		if err := d.undoMove(ctx, db, op, part, dst, false, nowNS); err != nil {
			return err
		}
		switch {
		case job != nil:
			if err := catalog.Requeue(ctx, db, job, inTmp == SeenSame); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		case inTmp == SeenSame:
			return d.DropPart(op.Path2)
		case op.FileKey == "" && inTmp != SeenAbsent:
			// A part made before its inode could be recorded: its name, of this operation's id, is this operation's
			// alone, as no id comes back (specs.md §17).
			return d.DropPart(op.Path2)
		}
		return nil
	}
	if err := d.finishNames(part, dst, inTmp == SeenSame, op.FileKey, 0); err != nil {
		return err
	}
	// Looked at again, once its names are durable.
	atTarget, st, err := d.seen(dst, op)
	if err != nil {
		return err
	}
	if atTarget != SeenSame {
		return d.undoMove(ctx, db, op, part, dst, true, nowNS)
	}
	found, err := watch.FileFrom(target, &st)
	if err != nil {
		return fmt.Errorf("reprise: %w", err)
	}
	// A copy of a trash entry to another disk is recorded as a restored copy, the user's, never as a replica of what
	// the path holds now (specs.md §17.4).
	restore := false
	if job == nil {
		if restore, err = catalog.IsRestoreTo(ctx, db, op.ID); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
	}
	if restore {
		err = catalog.FinishRestoreTo(ctx, db, op, nowNS, NewCopyOf(&found), linksOf(&st))
	} else {
		made, unverified, rowErr := createdByReprise(job, op, target, &st, &found)
		if rowErr != nil {
			return rowErr
		}
		if unverified {
			slog.Warn("a copy found after a crash or a disk lost is recorded unverified, as its change time may be a write's",
				"disk", op.Disk, "path", target, "op", op.ID)
		}
		err = catalog.FinishCreate(ctx, db, op, job, made, nowNS, unverified)
	}
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	out.Finished = true
	return nil
}

// createdByReprise says what the row of a copy a reprise finds at its name records, as the commit would have, and
// whether it is unverified: what its part was when verified, as its job recorded it, never what is there now, but for
// the change time, compared with the one the job recorded right after the rename, however long Atoll was down
// (specs.md §14.2, RecoveredRow). With no job, it is what is found, which FinishCreate records unverified.
func createdByReprise(job *catalog.ReplicateJob, op *Op, target string, st *fsx.Stat, found *watch.FoundFile) (*catalog.NewCopy, bool, error) {
	if job == nil {
		return NewCopyOf(found), false, nil
	}
	now, err := LookOf(st)
	if err != nil {
		return nil, false, fmt.Errorf("reprise: %w", err)
	}
	row, unverified := RecoveredRow(job.Look, job.PlacedBy(op.ID), &now)
	return NewCopyFrom(target, found.FileKey, &row), unverified, nil
}

// recoverRename resolves a rename left planned, as §17.2 does a restore: the target is a logical path,
// so what is found there stays. Finishing keeps old_lpath when the file has moved on meanwhile, so that
// a rename the user made since still reaches this copy (specs.md §17.2). A copy a swap through tmp/ parked there under
// this operation's id goes to one of its names first (unpark, §15.12).
func (d *Disk) recoverRename(ctx context.Context, db *sql.DB, op *Op, nowNS int64, out *Recovered) error {
	src, dst := d.rootPlace(op.Path), d.rootPlace(op.Path2)
	if err := d.syncWay(dst); err != nil {
		return err
	}
	row, err := catalog.CopyOf(ctx, db, op.Disk, op.Path, op.FileKey)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	others, err := namesOfOthers(ctx, db, op, &row)
	if err != nil {
		return err
	}
	renamed := &renamedCopy{KnownCopy: &row, others: others}
	if err := d.unpark(op, renamed, src, dst); err != nil {
		return err
	}
	source, _, err := d.seenRenamed(src, op, renamed)
	if err != nil {
		return err
	}
	if source == SeenAbsent {
		renamed.others = nil
	}
	target, _, err := d.seenRenamed(dst, op, renamed)
	if err != nil {
		return err
	}
	decision, err := ResolveRename(target, source)
	if err != nil {
		return err
	}
	if !decision.Finish {
		if err := d.syncFound(target, source, src, dst); err != nil {
			return err
		}
		return d.Undo(ctx, db, op, decision.Warn, nowNS)
	}
	if err := d.finishNames(src, dst, decision.RemoveSource, op.FileKey, d.belowRoot(op)); err != nil {
		return err
	}
	target, st, err := d.seenRenamed(dst, op, renamed)
	if err != nil {
		return err
	}
	if target != SeenSame {
		return d.undoMove(ctx, db, op, src, dst, true, nowNS)
	}
	if st.Kind == fsx.KindDir {
		if err := catalog.FinishFolderRename(ctx, db, op, 0); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		out.Finished = true
		return nil
	}
	if !row.FileKey.Valid {
		known, err := catalog.KnownCopiesByKey(ctx, db, op.Disk, []string{op.FileKey})
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if len(known) == 1 {
			row = known[0]
		}
	}
	if err := catalog.FinishRename(ctx, db, op, renameDone(&row, &st), linksOf(&st)); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	out.Finished = true
	return nil
}

// recoverViewRename resolves the rename a rename through Atoll's own view ran under, which the view gave up, its row
// undone when a disk it needed was taken out (catalog.DropPlannedOn): the only rename the view journals in ops, on a
// disk whose driver has no RENAME_NOREPLACE (migration 0035). What its name in tmp/ holds and both its names are
// settled as the view's own reprise settles them (ResolveViewRename), and the operation ends as found, with no row of
// a copy written: the view's journal no longer answers for the rename, and the next walk reads what the disk holds, as
// it does of a rename the view gave up on a driver where it names no operation (specs.md §17.2, §21.2).
func (d *Disk) recoverViewRename(ctx context.Context, db *sql.DB, op *Op, out *Recovered) error {
	done, err := d.ResolveViewRename(op)
	if err != nil {
		return err
	}
	state := catalog.OpUndone
	if done {
		state = catalog.OpDone
	}
	if err := catalog.EndOps(ctx, db, []int64{op.ID}, state); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	out.Finished = out.Finished || done
	return nil
}

type renamedCopy struct {
	*catalog.KnownCopy

	others []string
}

func namesOfOthers(ctx context.Context, db *sql.DB, op *Op, row *catalog.KnownCopy) ([]string, error) {
	if !row.FileKey.Valid {
		return nil, nil
	}
	known, err := catalog.KnownCopiesByKey(ctx, db, op.Disk, []string{op.FileKey})
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	var names []string
	for i := range known {
		if known[i].FileID != row.FileID && known[i].BtimeNS == row.BtimeNS {
			names = append(names, known[i].Path)
		}
	}
	return names, nil
}

// seenRenamed says what a name holds for a rename: the inode, and the identity of §15.1 where a row says
// it, so that a file that took the inode again is another file. A folder has only the inode to go by.
func (d *Disk) seenRenamed(path []string, op *Op, row *renamedCopy) (Seen, fsx.Stat, error) {
	st, there, err := d.stat(path)
	switch {
	case err != nil:
		return "", st, err
	case !there:
		return SeenAbsent, st, nil
	case keyOf(&st) != op.FileKey:
		return SeenOther, st, nil
	case st.Kind == fsx.KindDir:
		return SeenSame, st, nil
	case st.Kind == fsx.KindSymlink && !row.FileKey.Valid:
		// A rename of the view, which a look's inode alone resolves (ResolveViewRename): the link it renamed.
		return SeenSame, st, nil
	case st.Kind != fsx.KindFile:
		return SeenOther, st, nil
	}
	if row.FileKey.Valid && !isSameAsRow(row.KnownCopy, &st) {
		return SeenOther, st, nil
	}
	if slices.ContainsFunc(row.others, func(name string) bool { return slices.Equal(path, d.rootPlace(name)) }) {
		return SeenOther, st, nil
	}
	return SeenSame, st, nil
}

// renameDone says what a row records once a reprise finds a file at its target: what a look found, with
// the change time only when its size and date are what the row says, so that an edit still reads as one.
// The move hid whether an edit came before it, so the copy is no longer known to hold what it did: read
// again, a mismatch is a conflict (specs.md §15.12).
func renameDone(row *catalog.KnownCopy, st *fsx.Stat) *catalog.RenameDone {
	done := &catalog.RenameDone{Nlink: int64(st.Nlink), Unverify: true}
	if changed, err := editedInPlace(row, st); err == nil && !changed {
		done.Ctime = timeOf(st.Ctime)
	}
	return done
}

// moveBack puts a file back where it was, as it is not what the operation looked at.
func (d *Disk) moveBack(from, to []string) error {
	source, err := d.open(from[:len(from)-1])
	if err != nil {
		return classify(err)
	}
	defer source.close()
	target, err := d.open(to[:len(to)-1])
	if err != nil {
		return classify(err)
	}
	defer target.close()
	name := to[len(to)-1]
	if err := source.Rename(from[len(from)-1], target.Dir, name); err != nil {
		// On the type ntfs, EINVAL is the name's, and a link would leave the file both names (specs.md §17.1).
		if !fsx.IsFlagRefused(err) || d.renameTells(err) {
			return classify(err)
		}
		if err := source.Link(from[len(from)-1], target.Dir, name); err != nil {
			return classify(err)
		}
		if err := syncEntry(target.Dir, name); err != nil {
			return err
		}
		if err := target.Sync(); err != nil {
			return lost(err)
		}
		if err := source.Unlink(from[len(from)-1]); err != nil {
			return classify(err)
		}
	}
	if err := syncEntry(target.Dir, name); err != nil {
		return err
	}
	if err := target.Sync(); err != nil {
		return lost(err)
	}
	if err := source.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// belowRoot gives the id whose name in <workdir>/tmp/ the source's name of an operation goes through when a reprise
// removes it, on a disk whose driver has no RENAME_NOREPLACE, where a move leaves both names (moveThroughTmp), and 0
// where it goes by an unlink: on any other disk, where a file with both names is what ntfs3 leaves once a device failed
// between the syncs of a move's two folders, measured for unlink alone (ErrNamesDisagree); and for a source of Atoll's
// own, the link of the guard a move to the trash went from (specs.md §17, §17.2).
func (d *Disk) belowRoot(op *Op) int64 {
	if op.Link != 0 || !d.lacksNoReplace() {
		return 0
	}
	return op.ID
}

// dropName removes one of two names of a file, after a look right before it, as the syncs before it
// can be long: a name that no longer holds the file is someone else's, and stays (specs.md §17.1, step
// 4). Its folder keeps its time, as it would have after the move. The caller syncs that folder. through is the id of
// the operation for a name below the root, which goes through <workdir>/tmp/ at <id>.part, so that a file a program
// saves at it between that look and the removal is not removed (takeName); 0 for a name of Atoll's own, in tmp/ or
// the trash, where nothing else writes, which goes by an unlink.
func (d *Disk) dropName(path []string, fileKey string, through int64) error {
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsAbsent(err):
		return nil
	case err != nil:
		return classify(err)
	}
	defer parent.close()
	name := path[len(path)-1]
	// A symbolic link the view renamed is one, and nothing else of that inode is, as its other name leads to it.
	found, err := holds(parent.Dir, name, byKey(fileKey))
	if errors.Is(err, ErrGone) {
		found, err = holdsKind(parent.Dir, name, fsx.KindSymlink, byKey(fileKey))
	}
	switch {
	case errors.Is(err, ErrGone):
		return nil
	case err != nil:
		return err
	}
	before, err := parent.Info()
	if err != nil {
		return classify(err)
	}
	if through != 0 {
		if err := d.takeBelowRoot(parent.Dir, name, through, found.Ino); err != nil {
			return err
		}
		return restoreTime(parent.Dir, before.Mtime)
	}
	switch err := parent.Unlink(name); {
	case err == nil:
	case fsx.IsAbsent(err):
		// Gone since the look, or a name its record no longer holds, which ntfs3 leaves when a device
		// fails between the syncs of a move's two folders, and answers with ENOENT, removing nothing
		// (measured). Only a look can tell, and then nothing can be concluded.
		if _, err := holds(parent.Dir, name, byKey(fileKey)); err == nil {
			return fmt.Errorf("%w: %q", ErrNamesDisagree, name)
		}
	default:
		return classify(err)
	}
	return restoreTime(parent.Dir, before.Mtime)
}

// syncWay syncs what a name leads to, if anything, then every folder from the one that holds it to the
// top of the disk: the operation does not say which of them were made, nor whether the move reached
// the sync of what it moved.
func (d *Disk) syncWay(path []string) error {
	if err := d.syncEntryAt(path); err != nil {
		return err
	}
	for end := len(path) - 1; end >= 0; end-- {
		if err := d.syncFolder(path[:end]); err != nil {
			return err
		}
	}
	return nil
}

// finishNames takes the source's name away, the way to the target being durable, and makes that durable
// before anything is committed on the strength of it: the file at the target, whose own record lost a
// name, then the source's folder.
func (d *Disk) finishNames(src, dst []string, removeSource bool, fileKey string, through int64) error {
	if removeSource {
		if err := d.dropName(src, fileKey, through); err != nil {
			return err
		}
		if err := d.syncEntryAt(dst); err != nil {
			return err
		}
	}
	return d.syncFolder(src[:len(src)-1])
}

// syncEntryAt syncs what a path leads to, when there is something there.
func (d *Disk) syncEntryAt(path []string) error {
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsAbsent(err):
		return nil
	case err != nil:
		return classify(err)
	}
	defer parent.close()
	return syncEntry(parent.Dir, path[len(path)-1])
}

func (d *Disk) syncFolder(path []string) error {
	f, err := d.open(path)
	switch {
	case fsx.IsAbsent(err):
		return nil
	case err != nil:
		return classify(err)
	}
	defer f.close()
	if err := f.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

func (d *Disk) recoverUnlink(ctx context.Context, db *sql.DB, op *Op, nowNS int64) error {
	if layout.IsChunks(op.Path2) {
		// Atoll's own chunks, which nobody else writes: the purge goes on, and ends.
		if err := d.PurgeChunks(op); err != nil {
			return err
		}
		if err := catalog.FinishPurge(ctx, db, op, nil); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		d.CleanTrash(op.Path2)
		return nil
	}
	path := d.trashPlace(op.Path2)
	// What the entry records of its file, read before the look.
	if err := catalog.EntryOf(ctx, db, op); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	source, sourceStat, err := d.seen(path, op)
	if err != nil {
		return err
	}
	decision, err := ResolveUnlink(source, source == SeenSame && entryChanged(op.EntrySize, op.EntryMtimeNS, &sourceStat))
	if err != nil {
		return err
	}
	if !decision.Finish {
		return d.Undo(ctx, db, op, decision.Warn, nowNS)
	}
	if err := d.syncFolder(path[:len(path)-1]); err != nil {
		return err
	}
	// It cannot tell what change time the file had before, so every name follows what is there now.
	links, err := d.LinksLeft(ctx, db, op.FileKey, sql.NullInt64{})
	if err != nil {
		return err
	}
	if err := catalog.FinishPurge(ctx, db, op, links); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	d.CleanTrash(op.Path2)
	return nil
}

func (d *Disk) recoverMkdir(ctx context.Context, db *sql.DB, op *Op, nowNS int64) error {
	path := d.rootPlace(op.Path)
	st, there, err := d.stat(path)
	if err != nil {
		return err
	}
	// The folder it made, by the inode journaled right after the mkdir: any other at that name, or one met before its
	// inode was journaled, is someone else's, as far as anything says, and stays as it is (specs.md §17.2, §17.4).
	target := SeenAbsent
	if there {
		target = SeenOther
		if st.Kind == fsx.KindDir && op.FileKey != "" && keyOf(&st) == op.FileKey {
			target = SeenSame
		}
	}
	decision, err := ResolveMkdir(target)
	if err != nil {
		return err
	}
	if !decision.Finish {
		return d.Undo(ctx, db, op, decision.Warn, nowNS)
	}
	// Made, and stopped before it was given the mode and owner of the folder it stands for: its event holds them, and
	// it takes them now, while it holds nothing. Finished as it was found, a private folder of someone's came back the
	// daemon's own, closed to them on this disk (specs.md §17.4). One that stands for none takes the mode its event
	// holds, 0755, as the umask of the process that made it may have left it closed to a media server.
	like, err := catalog.MkdirLikeOf(ctx, db, op.ID)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	switch {
	case like == nil:
	case like.UID == nil:
		if int64(st.Mode&0o777) != like.Mode&0o777 {
			if st, err = d.openUpAt(path, uint32(like.Mode)); err != nil { //nolint:gosec // a mode, journaled
				return err
			}
		}
	case int64(st.Mode) != like.Mode || int64(st.Uid) != *like.UID || int64(st.Gid) != *like.GID:
		if st, err = d.adoptAt(path, like); err != nil {
			return err
		}
	}
	if err := d.syncWay(path); err != nil {
		return err
	}
	return d.FinishMkdir(ctx, db, op, &st)
}

// LikeOf gives what a folder's operation journals of what the folder is to take: the mode and owner of the folder it
// stands for, or with none the mode FolderMode alone, as it keeps the owner mkdir gives it (specs.md §17.4).
func LikeOf(st *fsx.Stat) *catalog.MkdirLike {
	if st == nil {
		return &catalog.MkdirLike{Mode: FolderMode}
	}
	uid, gid := int64(st.Uid), int64(st.Gid)
	return &catalog.MkdirLike{Mode: int64(st.Mode), UID: &uid, GID: &gid}
}

// adoptAt gives a folder below the top the mode and owner its operation journaled, where the driver allows it, and
// says what it is then.
func (d *Disk) adoptAt(path []string, like *catalog.MkdirLike) (fsx.Stat, error) {
	want := fsx.Stat{Kind: fsx.KindDir, Mode: uint32(like.Mode), Uid: uint32(*like.UID), Gid: uint32(*like.GID)} //nolint:gosec // what a stat gave, journaled
	return d.madeFolderAt(path, func(parent fsx.Dir, name string) error { return adopt(parent, name, &want) })
}

// openUpAt gives a folder below the top that stands for none the mode its operation journaled, as openUp does, and
// says what it is then.
func (d *Disk) openUpAt(path []string, mode uint32) (fsx.Stat, error) {
	return d.madeFolderAt(path, func(parent fsx.Dir, name string) error { return openUp(parent, name, mode) })
}

// madeFolderAt gives a folder below the top what give gives it, and says what it is then.
func (d *Disk) madeFolderAt(path []string, give func(parent fsx.Dir, name string) error) (fsx.Stat, error) {
	parent, err := d.open(path[:len(path)-1])
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	defer parent.close()
	name := path[len(path)-1]
	if err := give(parent, name); err != nil {
		return fsx.Stat{}, err
	}
	st, err := parent.Stat(name)
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	return st, nil
}

// FinishMkdir records a folder made below the root as Atoll's own (specs.md §6.1).
func (d *Disk) FinishMkdir(ctx context.Context, db *sql.DB, op *Op, st *fsx.Stat) error {
	mtime, err := solver.TimeNS(st.Mtime.Sec, st.Mtime.Nsec)
	if err != nil {
		return fmt.Errorf("folder: %w", err)
	}
	// Its identity from the start: a rename of it before the next look is a folder renamed like any other.
	key := strconv.FormatUint(st.Ino, 10)
	row := catalog.EntryRow{Path: op.Path, Mode: int64(st.Mode), MtimeNS: mtime, FileKey: &key, Size: st.Size, UID: st.Uid, GID: st.Gid}
	if st.HasBirth {
		birth, ok, err := solver.CreationTimeNS(st.Birth.Sec, st.Birth.Nsec)
		if err != nil {
			return fmt.Errorf("folder: %w", err)
		}
		if ok {
			row.BtimeNS = &birth
		}
	}
	if err := catalog.FinishMkdir(ctx, db, op, &row); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// NewCopyOf says what the catalog records of a file a look at the disk found.
func NewCopyOf(f *watch.FoundFile) *catalog.NewCopy {
	return &catalog.NewCopy{
		Path: f.Path, Size: f.Size, MtimeNS: f.MtimeNS, CtimeNS: f.CtimeNS, BtimeNS: f.BtimeNS, FileKey: f.FileKey, Nlink: f.Nlink, Mode: f.Mode,
		UID: f.UID, GID: f.GID,
	}
}

// linksOf says what the other names of a file must record, when it has any: what happens to one of
// its names moves its change time and link count for all (specs.md §17.1).
func linksOf(st *fsx.Stat) *catalog.Links {
	if st.Nlink <= 1 {
		return nil
	}
	return linksFrom(st)
}

// linksFrom says what every name of a file must record, from a look at any of them. After a purge the
// last one has one link, and its row still records two.
func linksFrom(st *fsx.Stat) *catalog.Links {
	ctime, err := solver.TimeNS(st.Ctime.Sec, st.Ctime.Nsec)
	if err != nil {
		return nil
	}
	return &catalog.Links{FileKey: strconv.FormatUint(st.Ino, 10), CtimeNS: ctime, Nlink: int64(st.Nlink)}
}

// LinksLeft says what the names of a file that remain must record, from a look at the first that still
// leads to it, once one of its names is gone for good. A name that cannot be looked at says nothing,
// and the next scan reports it as changed. A disk lost here is the caller's to act on. prior is the
// change time the file had before, when that is known.
func (d *Disk) LinksLeft(ctx context.Context, db *sql.DB, fileKey string, prior sql.NullInt64) (*catalog.Links, error) {
	paths, err := catalog.LinkedPaths(ctx, db, d.ID, fileKey)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for _, path := range paths {
		st, there, err := d.StatRoot(path)
		switch {
		case errors.Is(err, ErrDiskLost):
			return nil, err
		case err != nil, !there, st.Kind != fsx.KindFile, keyOf(&st) != fileKey:
			continue
		}
		links := linksFrom(&st)
		if links != nil {
			links.PriorNS = prior
		}
		return links, nil
	}
	return nil, nil //nolint:nilnil // no other name is an answer
}

// AddRetention gives when an entry made now expires, at the largest time the catalog holds if that
// is past it (specs.md §9, §17.1): a wrapped time would make every entry due at once.
func AddRetention(nowNS int64, retention time.Duration) int64 {
	const largest = int64(^uint64(0) >> 1)
	if retention > 0 && nowNS > largest-retention.Nanoseconds() {
		return largest
	}
	return nowNS + retention.Nanoseconds()
}
