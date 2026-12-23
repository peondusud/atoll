package ops

import (
	"fmt"
	"log/slog"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
)

// A move through <workdir>/tmp/, on a disk whose driver has no RENAME_NOREPLACE, as ntfs-3g and lowntfs-3g, of a copy
// whose name is below the root (specs.md §6.1, §17.1, §17.2; the maintainer, 2026-12-09). No call removes a name only
// if it holds a given file: a look, then an unlink by name, removes whatever a program saved at that name between the
// two, in silence. So a name below the root never goes by an unlink there. It goes by a plain rename into tmp/, at the
// name of the operation's id, <op id>.part, which only that operation names (§9): a rename takes what the name holds
// when it runs, in one step, and what it took is looked at where nothing else writes.

// moveThroughTmp moves a file to a name without replacing anything, in these steps: a link of the source's name in
// tmp/, <id>.part; a look at it there, by is: another file than the copy, or the copy edited since the look right
// before, is not moved, the link goes, ErrGone; a link of it at the target, from the name in tmp/, which is known to
// hold the copy, where the source's name may hold another file by then, and which replaces nothing: ErrPathTaken or
// ErrNameRefused, the link in tmp/ gone, nothing moved; the syncs of the file at the target, then of its folder, so that
// the copy has a durable name before one of its names goes; the name in tmp/ removed; and the source's name taken
// (takeName). The move is done from the link at the target on: a file that takes the source's name after it is a file
// saved there after the move, as on a driver whose rename takes the name in one step. ErrWaitsInTmp says that the name
// in tmp/ is taken, by what an earlier try left there, which its reprise settles first (unpark), or by what this one
// took that could not go back.
func (d *Disk) moveThroughTmp(source fsx.Dir, name string, target fsx.Dir, newName string, is func(*fsx.Stat) bool, how leaving) error {
	place := d.tmpPlace(layout.PartName(how.through))
	tmp, err := d.makeFolders(place[:len(place)-1], nil)
	if err != nil {
		return err
	}
	defer tmp.close()
	if err := private(tmp.Dir); err != nil {
		return err
	}
	park := place[len(place)-1]
	switch err := source.Link(name, tmp.Dir, park); {
	case err == nil:
	case fsx.IsAbsent(err):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case fsx.IsExisting(err):
		return fmt.Errorf("%w: operation %d, %s", ErrWaitsInTmp, how.through, park)
	default:
		return classify(err)
	}
	d.machine.Checkpoint("tmp-linked")
	copyAt, err := holdsKind(tmp.Dir, park, how.kind, is)
	if err != nil {
		return dropPark(tmp.Dir, park, err)
	}
	switch err := tmp.Link(park, target, newName); {
	case err == nil:
	case fsx.IsExisting(err):
		return dropPark(tmp.Dir, park, fmt.Errorf("%w: %w", ErrPathTaken, err))
	case fsx.IsNameRefused(err):
		return dropPark(tmp.Dir, park, fmt.Errorf("%w: %w", ErrNameRefused, err))
	default:
		return dropPark(tmp.Dir, park, classify(err))
	}
	d.machine.Checkpoint("linked")
	if err := syncEntry(target, newName); err != nil {
		return err
	}
	if err := target.Sync(); err != nil {
		return lost(err)
	}
	// The copy has a durable name where it goes: the one in tmp/ goes, and is free for what the source's name holds.
	if err := tmp.Unlink(park); err != nil {
		return classify(err)
	}
	return d.takeName(source, name, tmp.Dir, park, copyAt.Ino)
}

// dropPark removes the name a move made in tmp/, when nothing moved, syncs tmp/, as no name may stay there, durable,
// once the operation is committed undone, and gives why nothing moved; a disk that fails there is said instead.
func dropPark(tmp fsx.Dir, park string, why error) error {
	if err := tmp.Unlink(park); err != nil && !fsx.IsAbsent(err) {
		return classify(err)
	}
	if err := syncTmp(tmp); err != nil {
		return err
	}
	return why
}

// takeName lets go of a name below the root that holds a file by its inode, the file at another name, durable, by now.
// A look first, so that a file that plainly took the name stays where it is: nothing there, or another file, and the
// name is no longer the file's. Then a plain rename of it into tmp/, at park, a name that is free, which takes what the
// name holds when it runs; what arrived is looked at there. The file: its name in tmp/ goes. Another one, which a
// program saved at the name since the look: it goes back to the name it left (giveBack). tmp/ is synced last, so that no
// name stays there once the operation is committed.
func (d *Disk) takeName(dir fsx.Dir, name string, tmp fsx.Dir, park string, ino uint64) error {
	switch st, err := dir.Stat(name); {
	case fsx.IsAbsent(err):
		return syncTmp(tmp)
	case err != nil:
		return classify(err)
	case st.Ino != ino:
		return syncTmp(tmp)
	}
	switch err := dir.RenamePlain(name, tmp, park); {
	case err == nil:
	case fsx.IsAbsent(err):
		return syncTmp(tmp)
	default:
		return classify(err)
	}
	d.machine.Checkpoint("taken")
	taken, err := tmp.Stat(park)
	if err != nil {
		return classify(err)
	}
	if taken.Ino != ino {
		return d.giveBack(dir, name, tmp, park)
	}
	if err := tmp.Unlink(park); err != nil {
		return classify(err)
	}
	return syncTmp(tmp)
}

// giveBack puts what a rename into tmp/ took that is not the file it was for back at the name it left, by a link, which
// replaces nothing, synced there, then its folder, before the name in tmp/ goes. A name taken again meanwhile keeps
// what holds it: what was taken waits in tmp/, ErrWaitsInTmp, the operation planned, and each reprise tries again
// (unpark), as nothing a user wrote is removed and nothing is replaced.
func (d *Disk) giveBack(dir fsx.Dir, name string, tmp fsx.Dir, park string) error {
	switch err := tmp.Link(park, dir, name); {
	case err == nil:
	case fsx.IsExisting(err):
		slog.Warn("a file a move took from a name waits in tmp/, as the name holds another file", "disk", d.ID, "name", name, "tmp", park)
		return fmt.Errorf("%w: %s, for %q", ErrWaitsInTmp, park, name)
	default:
		return classify(err)
	}
	d.machine.Checkpoint("given-back")
	if err := syncEntry(dir, name); err != nil {
		return err
	}
	if err := dir.Sync(); err != nil {
		return lost(err)
	}
	if err := tmp.Unlink(park); err != nil {
		return classify(err)
	}
	return syncTmp(tmp)
}

// takeBelowRoot is takeName for a reprise, which finds a file with both names of its move and removes the source's:
// through <workdir>/tmp/ at the operation's name, made where it is missing and closed to other accounts, which the
// reprise found free, or freed (unpark). A name still taken there is what waits: ErrWaitsInTmp.
func (d *Disk) takeBelowRoot(dir fsx.Dir, name string, id int64, ino uint64) error {
	place := d.tmpPlace(layout.PartName(id))
	tmp, err := d.makeFolders(place[:len(place)-1], nil)
	if err != nil {
		return err
	}
	defer tmp.close()
	if err := private(tmp.Dir); err != nil {
		return err
	}
	park := place[len(place)-1]
	switch _, err := tmp.Stat(park); {
	case err == nil:
		return fmt.Errorf("%w: operation %d, %s", ErrWaitsInTmp, id, park)
	case !fsx.IsAbsent(err):
		return classify(err)
	}
	return d.takeName(dir, name, tmp.Dir, park, ino)
}

func syncTmp(tmp fsx.Dir) error {
	if err := tmp.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// movePlain moves a file to a name of Atoll's own that only the operation names, by a plain rename, after a look that
// finds that name free: what the source's name holds when the rename runs, which the caller looks at where it arrived.
func movePlain(source fsx.Dir, name string, target fsx.Dir, newName string) error {
	switch _, err := target.Stat(newName); {
	case err == nil:
		return fmt.Errorf("%w: %q", ErrPathTaken, newName)
	case !fsx.IsAbsent(err):
		return classify(err)
	}
	switch err := source.RenamePlain(name, target, newName); {
	case err == nil:
		return nil
	case fsx.IsAbsent(err):
		return fmt.Errorf("%w: %w", ErrGone, err)
	default:
		return classify(err)
	}
}
