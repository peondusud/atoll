package ops

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
)

// A swap of two names through <workdir>/tmp/, on a disk whose driver cannot exchange two names in one step, as no NTFS
// driver can (specs.md §6.1, §15.12, A cycle, §17.2; the maintainer, 2026-12-01). Its two renames are journaled as an
// exchange's are, in one transaction before anything moves: a, the copy at the first name, to the second; b, the copy at
// the second name, to the first. b's copy waits in tmp/ between the steps, at the name of b's own id, <b id>.part,
// which only b names: the operations of a create name theirs by their own ids, and none comes back (§9). So the reprise
// of a rename finds there what its swap left, and puts it at one of its names before resolving it by the table.

// ErrWaitsInTmp says that a file waits in <workdir>/tmp/, at its operation's name, for a name that holds another file,
// which nothing may replace: the copy a swap parked there, both names it may go to taken (specs.md §15.12, Limits), or
// a file a move through tmp/ took from a name taken again since (§17.2). The operation stays planned, and each reprise
// tries again, until a name is free.
var ErrWaitsInTmp = errors.New("a file waits in tmp/ for a name that holds another file")

// errHalfMade says that a swap through tmp/ stopped between its steps, for the table of §17.2 to resolve both renames:
// what moved is not said by ErrPathTaken or ErrGone, which a caller reads as nothing moved.
var errHalfMade = errors.New("a swap through tmp/ stopped between its steps")

// parkOf gives the place in <workdir>/tmp/ of the copy a rename's swap parks there: <op id>.part.
func (d *Disk) parkOf(op *Op) []string {
	return d.tmpPlace(layout.PartName(op.ID))
}

// halfMade gives what stopped a swap once its first step moved a copy, for the table of §17.2, as the move may have
// gone through: a disk lost stays one, and anything else is said by errHalfMade alone.
func halfMade(err error) error {
	if errors.Is(err, ErrDiskLost) {
		return err
	}
	return fmt.Errorf("%w: %s", errHalfMade, err.Error())
}

// swapNames is what a swap through tmp/ holds open: the folders of its two names, and tmp/.
type swapNames struct {
	d *Disk
	// a is the swap's first rename, whose name in tmp/ the second step goes through on a driver without
	// RENAME_NOREPLACE.
	a                  *Op
	dirA, dirB, tmp    fsx.Dir
	nameA, nameB, park string
	timeA, timeB       fsx.Time
	rowA, rowB         *catalog.KnownCopy
	nowA, nowB         fsx.Stat
}

// SwapThroughTmp swaps the names of two copies in three steps, a holding the first copy and the target of b the second
// one, on a disk whose driver refuses RENAME_EXCHANGE (specs.md §15.12, A cycle): the look right before finds each name
// holding its copy as its row says, as for an exchange; then b's copy goes to <workdir>/tmp/<b id>.part, made where it
// is missing as for a part, and closed to other accounts; a's copy to b's place; and b's copy from tmp/ to a's place.
// Each move is the move of a rename, without replacing anything (RENAME_NOREPLACE, or link then unlink), the copy looked
// at right after it by the identity of §15.1, synced at its new name, then its folder, then the one it left. Both
// folders get their times back at the end, as for an exchange.
//
// A look that finds another file than the copy, as a user's change between the steps leaves it, puts things back at
// once, as an exchange is exchanged back (flaw 13): what a move brought that is not the copy goes back to the name it
// left, the copy parked to its own name, each synced, both folders given their times back, and ErrExchangedBack says
// that both renames are to be undone. ErrPathTaken, ErrGone and ErrNameRefused say that nothing moved; any other error
// once a copy moved, for the table of §17.2, which finds a copy in tmp/ by its operation (recoverRename).
func (d *Disk) SwapThroughTmp(a, b *Op, rowA, rowB *catalog.KnownCopy) (movedA, movedB *Moved, seenA, seenB *fsx.Stat, err error) {
	if err := d.refuseLeft(a.Path, b.Path); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := d.Verify(); err != nil {
		return nil, nil, nil, nil, err
	}
	placeA, placeB := d.rootPlace(a.Path), d.rootPlace(b.Path)
	dirA, err := d.open(placeA[:len(placeA)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return nil, nil, nil, nil, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, nil, nil, nil, classify(err)
	}
	defer dirA.close()
	dirB, err := d.open(placeB[:len(placeB)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return nil, nil, nil, nil, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, nil, nil, nil, classify(err)
	}
	defer dirB.close()
	s := &swapNames{d: d, a: a, dirA: dirA.Dir, dirB: dirB.Dir, nameA: placeA[len(placeA)-1], nameB: placeB[len(placeB)-1], rowA: rowA, rowB: rowB}
	lookA, err := holds(s.dirA, s.nameA, sameFileAs(rowA))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	lookB, err := holds(s.dirB, s.nameB, sameFileAs(rowB))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	timeA, err := dirA.Info()
	if err != nil {
		return nil, nil, nil, nil, classify(err)
	}
	timeB, err := dirB.Info()
	if err != nil {
		return nil, nil, nil, nil, classify(err)
	}
	s.timeA, s.timeB = timeA.Mtime, timeB.Mtime
	park := d.parkOf(b)
	tmp, err := d.makeFolders(park[:len(park)-1], nil)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer tmp.close()
	if err := private(tmp.Dir); err != nil {
		return nil, nil, nil, nil, err
	}
	s.tmp, s.park = tmp.Dir, park[len(park)-1]
	if err := s.park1(); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := s.move2(); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := s.unpark3(); err != nil {
		return nil, nil, nil, nil, err
	}
	if movedA, err = d.arrivedAs(&s.nowA, &lookA); err != nil {
		return nil, nil, nil, nil, halfMade(err)
	}
	if movedB, err = d.arrivedAs(&s.nowB, &lookB); err != nil {
		return nil, nil, nil, nil, halfMade(err)
	}
	return movedA, movedB, &lookA, &lookB, nil
}

// park1 is the first step: b's copy to tmp/. A move that fails moved nothing. What arrived there that is not the copy,
// a file a program saved at b's name since the look right before, goes back at once. What stops it once the move went
// through makes tmp/ durable first, as the table's reprise of a syncs the folder b left (parkDurable).
func (s *swapNames) park1() error {
	d := s.d
	if err := d.moveNoReplace(s.dirB, s.nameB, s.tmp, s.park, sameFileAs(s.rowB), leaving{plain: true}); err != nil {
		return err
	}
	if _, err := holds(s.tmp, s.park, sameFileAs(s.rowB)); err != nil {
		if errors.Is(err, ErrGone) && d.putBack(s.dirB, s.nameB, s.tmp, s.park, byLink) && s.settleBack() {
			return fmt.Errorf("%w: %w", ErrExchangedBack, err)
		}
		return s.parkDurable(halfMade(err))
	}
	d.machine.Checkpoint("swap-parked")
	if err := syncEntry(s.tmp, s.park); err != nil {
		return s.parkDurable(halfMade(err))
	}
	if err := s.tmp.Sync(); err != nil {
		return lost(err)
	}
	if err := s.dirB.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// parkDurable makes what tmp/ holds at the swap's name durable, the file then tmp/, before the error that stopped the
// first step goes to the table of §17.2, whose reprise of a syncs the folder of b's name first: a name made in tmp/ must
// be durable before the one it left is gone for good, or a power cut between the two leaves the copy with neither, as
// ntfs3 writes the names of each folder at its own sync (specs.md §17.1, §17.2). A disk that fails there is lost, and
// the table waits for the reprise.
func (s *swapNames) parkDurable(stopped error) error {
	if err := syncEntryIfThere(s.tmp, s.park); err != nil && errors.Is(err, ErrDiskLost) {
		return err
	}
	if err := s.tmp.Sync(); err != nil {
		return lost(err)
	}
	return stopped
}

// move2 is the second step: a's copy to b's place, once a look right before finds it still at its name. A user's
// change found there, a's copy gone from its name or another file brought by the move, puts things back: that file to
// a's name, b's copy back from tmp/.
func (s *swapNames) move2() error {
	d := s.d
	if _, err := holds(s.dirA, s.nameA, sameFileAs(s.rowA)); err != nil {
		if errors.Is(err, ErrGone) && s.parkBack() {
			return fmt.Errorf("%w: %w", ErrExchangedBack, err)
		}
		return halfMade(err)
	}
	if err := d.refuseColliding(s.dirB, s.nameB, ""); err != nil {
		return halfMade(err)
	}
	if err := d.moveNoReplace(s.dirA, s.nameA, s.dirB, s.nameB, sameFileAs(s.rowA), through(s.a)); err != nil {
		if errors.Is(err, ErrGone) && s.parkBack() {
			return fmt.Errorf("%w: %w", ErrExchangedBack, err)
		}
		return halfMade(err)
	}
	now, err := holds(s.dirB, s.nameB, sameFileAs(s.rowA))
	if err != nil {
		if errors.Is(err, ErrGone) && !d.isPutBy(s.a.Path2, s.dirB, s.nameB) && d.putBack(s.dirA, s.nameA, s.dirB, s.nameB, staying) && s.parkBack() {
			return fmt.Errorf("%w: %w", ErrExchangedBack, err)
		}
		return halfMade(err)
	}
	s.nowA = now
	d.machine.Checkpoint("swap-moved")
	if err := syncEntry(s.dirB, s.nameB); err != nil {
		return err
	}
	if err := s.dirB.Sync(); err != nil {
		return lost(err)
	}
	if err := s.dirA.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// unpark3 is the third step: b's copy from tmp/ to a's place, then the syncs and the folders' times. What took a's
// name since the second step stays, and the copy waits in tmp/ for the table; a file that took the copy's place right
// after the move, a user's atomic save at that name, stays too, as nothing a user wrote goes to tmp/.
func (s *swapNames) unpark3() error {
	d := s.d
	if err := d.refuseColliding(s.dirA, s.nameA, ""); err != nil {
		return halfMade(err)
	}
	if err := d.moveNoReplace(s.tmp, s.park, s.dirA, s.nameA, sameFileAs(s.rowB), byLink); err != nil {
		return halfMade(err)
	}
	now, err := holds(s.dirA, s.nameA, sameFileAs(s.rowB))
	if err != nil {
		return halfMade(err)
	}
	s.nowB = now
	d.machine.Checkpoint("moved")
	if err := syncEntry(s.dirA, s.nameA); err != nil {
		return err
	}
	if err := s.dirA.Sync(); err != nil {
		return lost(err)
	}
	if err := s.tmp.Sync(); err != nil {
		return lost(err)
	}
	d.machine.Checkpoint("target-synced")
	if err := d.restoreBoth(s.dirB, s.dirA, s.timeB, s.timeA); err != nil {
		return err
	}
	if err := s.dirB.Sync(); err != nil {
		return lost(err)
	}
	d.machine.Checkpoint("source-synced")
	return nil
}

// parkBack puts b's copy back from tmp/ to its own name, when that is free, without replacing anything, and makes both
// names durable, the folders given their times back. It says whether it did: what stops it leaves the copy in tmp/, for
// the table of §17.2, with a line of the log.
func (s *swapNames) parkBack() bool {
	d := s.d
	err := d.refuseColliding(s.dirB, s.nameB, "")
	if err == nil {
		err = d.moveNoReplace(s.tmp, s.park, s.dirB, s.nameB, sameFileAs(s.rowB), byLink)
	}
	if err != nil {
		slog.Warn("a copy a swap parked in tmp/ is not put back", "disk", d.ID, "name", s.nameB, "error", err)
		return false
	}
	d.machine.Checkpoint("put-back")
	return s.settleBack()
}

// settleBack makes what a swap put back durable: each name and its folder, then tmp/, which the copy left, so that its
// name back is durable before the one it leaves is gone for good (§17.1), and both folders given their times back.
func (s *swapNames) settleBack() bool {
	d := s.d
	err := syncEntry(s.dirB, s.nameB)
	if err == nil {
		err = s.dirB.Sync()
	}
	if err == nil {
		err = syncEntryIfThere(s.dirA, s.nameA)
	}
	if err == nil {
		err = s.dirA.Sync()
	}
	if err == nil {
		err = s.tmp.Sync()
	}
	if err == nil {
		err = d.restoreBoth(s.dirA, s.dirB, s.timeA, s.timeB)
	}
	if err == nil {
		err = s.dirA.Sync()
	}
	if err != nil {
		slog.Warn("what a swap put back is not synced", "disk", d.ID, "name", s.nameB, "other", s.nameA, "error", err)
		return false
	}
	return true
}

// syncEntryIfThere syncs what a name leads to, when it leads to anything.
func syncEntryIfThere(dir fsx.Dir, name string) error {
	if _, err := dir.Stat(name); fsx.IsAbsent(err) {
		return nil
	}
	return syncEntry(dir, name)
}

// parksDurable makes durable, before a reprise resolves anything on the disk, what a swap through tmp/ left there under
// a rename the reprise is given: each such file synced, then tmp/ (specs.md §17.2). The reprise of the swap's first
// rename syncs the folder of the second's copy's name first, and a stop between the first step's move and its syncs
// leaves the copy's name in tmp/ not yet durable: that sync would make the name it left gone for good before the one it
// took is, and a power cut then leaves it with neither, as ntfs3 writes the names of each folder at its own sync
// (§17.1). tmp/ is synced only when it holds such a file: a stop of the third step, the copy at its new name and gone
// from tmp/, must not have that made durable first. A disk lost is said; another error leaves that name to its reprise.
func (d *Disk) parksDurable(list []Op) error {
	held := false
	for i := range list {
		op := &list[i]
		if op.Disk != d.ID || op.Kind != catalog.OpRename {
			continue
		}
		park := d.parkOf(op)
		_, there, err := d.stat(park)
		switch {
		case errors.Is(err, ErrDiskLost):
			return err
		case err != nil:
			slog.Warn("a name in tmp/ of a rename cannot be looked at before the reprise", "disk", d.ID, "op", op.ID, "error", err)
			continue
		case !there:
			continue
		}
		if err := d.syncEntryAt(park); err != nil {
			if errors.Is(err, ErrDiskLost) {
				return err
			}
			slog.Warn("a name in tmp/ of a rename cannot be synced before the reprise", "disk", d.ID, "op", op.ID, "error", err)
		}
		held = true
	}
	if !held {
		return nil
	}
	if err := d.syncFolder(components(d.config.Workdir, layout.TmpFolder)); err != nil && errors.Is(err, ErrDiskLost) {
		return err
	}
	return nil
}

// unpark puts what a swap left in <workdir>/tmp/ under a rename's id at one of its two names, before that rename is
// resolved by the table of §17.2 (specs.md §15.12, A cycle, §17.2). The copy, by the identity its row gives: when a
// name besides tmp/ leads to it too, the link of a step stopped before its unlink, the name in tmp/ goes; otherwise it
// goes to its target when that is free, and the rename finishes, or else to the name it left when that is free, and the
// rename is undone; with both names taken it stays, ErrWaitsInTmp, the operation planned. Another file there, which only
// the first step brings, from the name the copy left, a file a program saved there right before, or which a move
// through tmp/ took from that name (takeName): when one of the two names leads to it too, a link stopped before its
// unlink, the name in tmp/ goes; otherwise it goes back to that name when it is free, and waits there while that name
// holds another file, ErrWaitsInTmp; with the copy still at that name, it is no swap's, and stays as it is, but on a
// disk whose moves go through tmp/, where it waits too. Each move is made without replacing anything, on an NTFS disk
// after the listing of its folder, synced at its new name, then its folder, whose time is restored, then tmp/. A name
// taken since the look, or its folder gone, leaves the next name to try. Nothing there: nothing to do.
func (d *Disk) unpark(op *Op, row *catalog.KnownCopy, src, dst []string) error {
	park := d.parkOf(op)
	parked, parkedStat, err := d.seenRenamed(park, op, row)
	switch {
	case err != nil:
		return err
	case parked == SeenAbsent:
		return nil
	}
	// First, as these can be long: what tmp/ holds there, and the folders up to the top.
	if err := d.syncWay(park); err != nil {
		return err
	}
	source, _, err := d.seenRenamed(src, op, row)
	if err != nil {
		return err
	}
	target, _, err := d.seenRenamed(dst, op, row)
	if err != nil {
		return err
	}
	if parked == SeenOther {
		switch other, err := d.namedToo(&parkedStat, src, dst); {
		case err != nil:
			return err
		case other != nil:
			return d.dropParked(park, keyOf(&parkedStat), other)
		}
	}
	if parked == SeenSame && (source == SeenSame || target == SeenSame) {
		other := src
		if target == SeenSame {
			other = dst
		}
		return d.dropParked(park, op.FileKey, other)
	}
	// Where it may go, the target first, as that finishes the rename: the copy to either name that is free, another
	// file only back to the name it left.
	var places [][]string
	if parked == SeenSame && target == SeenAbsent {
		places = append(places, dst)
	}
	if source == SeenAbsent {
		places = append(places, src)
	}
	for _, to := range places {
		err := d.moveParked(park, to)
		if err == nil || errors.Is(err, ErrDiskLost) {
			return err
		}
		// A name taken since the look, or the folder it goes in gone: the next place, if any.
		slog.Warn("what a swap left in tmp/ does not go to a name of its rename", "disk", d.ID, "op", op.ID, "error", err)
	}
	// With the copy at the name it left, nothing of a swap's is in tmp/: another file there stays as it is. Not where a
	// move goes through tmp/: its own rename of that name may have brought the file, one saved there, before the copy
	// took the name again from where the move put it. With the operation closed nothing would ever bring it back, so it
	// waits, as while any other file holds the name.
	if parked == SeenOther && source == SeenSame && !d.lacksNoReplace() {
		slog.Warn("a file in tmp/ at a rename's name is no copy it moved, and stays", "disk", d.ID, "op", op.ID)
		return nil
	}
	return fmt.Errorf("%w: operation %d, %s", ErrWaitsInTmp, op.ID, layout.PartName(op.ID))
}

// namedToo gives the one of two names that leads to the file a look found in tmp/, by its inode, and nil when neither
// does: a file with a name besides the one in tmp/ loses nothing when that one goes.
func (d *Disk) namedToo(parked *fsx.Stat, src, dst []string) ([]string, error) {
	for _, path := range [][]string{src, dst} {
		st, there, err := d.stat(path)
		switch {
		case err != nil:
			return nil, err
		case there && st.Kind == fsx.KindFile && st.Ino == parked.Ino:
			return path, nil
		}
	}
	return nil, nil
}

// dropParked removes the name in tmp/ of a file that another name leads to too, then syncs the file at that name, and
// tmp/.
func (d *Disk) dropParked(park []string, fileKey string, other []string) error {
	if err := d.dropName(park, fileKey, 0); err != nil {
		return err
	}
	if err := d.syncEntryAt(other); err != nil {
		return err
	}
	return d.syncFolder(park[:len(park)-1])
}

// moveParked moves what tmp/ holds at a swap's name to a logical path, without replacing anything, and makes it durable
// there: the file at its new name, then that folder, given back the time it had, then tmp/. It is known by the inode a
// look right before finds, as the look of the link path needs it: nothing but Atoll writes in tmp/.
func (d *Disk) moveParked(park, to []string) error {
	from, err := d.open(park[:len(park)-1])
	if err != nil {
		return classify(err)
	}
	defer from.close()
	target, err := d.open(to[:len(to)-1])
	if err != nil {
		return classify(err)
	}
	defer target.close()
	name, newName := park[len(park)-1], to[len(to)-1]
	st, err := from.Stat(name)
	if err != nil {
		return classify(err)
	}
	is := func(found *fsx.Stat) bool { return found.Ino == st.Ino }
	before, err := target.Info()
	if err != nil {
		return classify(err)
	}
	if err := d.refuseColliding(target.Dir, newName, ""); err != nil {
		return err
	}
	if err := d.moveNoReplace(from.Dir, name, target.Dir, newName, is, leaving{kind: st.Kind}); err != nil {
		return err
	}
	if err := syncEntry(target.Dir, newName); err != nil {
		return err
	}
	if err := restoreTime(target.Dir, before.Mtime); err != nil {
		return err
	}
	if err := target.Sync(); err != nil {
		return lost(err)
	}
	if err := from.Sync(); err != nil {
		return lost(err)
	}
	return nil
}
