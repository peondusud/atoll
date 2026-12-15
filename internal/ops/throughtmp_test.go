package ops

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A move on a disk whose driver has no RENAME_NOREPLACE, as ntfs-3g and lowntfs-3g, lets go of a name below the root
// through <workdir>/tmp/ (specs.md §6.1, §17.1; the maintainer, 2026-12-09): the copy gets a name there, <op id>.part,
// is looked at there and linked to where it goes, and the name it leaves is renamed into tmp/, which takes whatever that
// name holds at that instant. The move was a link, a look at the source's name, then an unlink by name: a file a program
// saved at that name between the look and the unlink was removed in silence, and the operation ended done.

// lettingGo fires fire right before the first call that takes a copy's name away, the copy at media/<name> and its
// operation's id given: the unlink of that name, or the rename of it into tmp/, at <id>.part.
func lettingGo(name, part string, fire func()) func(string, string) error {
	linked, done := false, false
	return func(call, at string) error {
		switch {
		case call == "link":
			linked = true
		case linked && !done && ((call == "unlink" && at == name) || (call == "plainrename" && at == part)):
			done = true
			fire()
		}
		return asNTFS3G(call, at)
	}
}

// A file a program saves at a copy's name right before that name goes stays at it, and the copy is where it was going:
// the save came after the move, as on a driver whose rename takes the name in one step.
func TestAFileSavedAsALinkedMoveLetsGoOfItsNameStays(t *testing.T) {
	const saved = "a file saved at a"
	for _, tc := range []struct {
		name string
		move func(d *Disk, row *catalog.KnownCopy) error
		at   string
	}{
		{"to the trash", func(d *Disk, row *catalog.KnownCopy) error {
			_, err := d.ToTrash(&Op{ID: 7, Disk: "t1", Kind: catalog.OpTrash, Path: "a", Path2: "2026-01-01/7/a", FileKey: row.FileKey.String}, row)
			return err
		}, "Atoll/trash/2026-01-01/7/a"},
		{"a rename", func(d *Disk, row *catalog.KnownCopy) error {
			_, _, err := d.RenameFile(&Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}, row)
			return err
		}, "media/b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mount := newMount(t)
			put(t, mount, "media/a", "film")
			row := rowAt(t, mount, "a")
			fired := false
			err := tc.move(openAt(t, mount, lettingGo("a", "7.part", func() { fired = true; save(t, mount, "media/a", saved) })), row)
			switch {
			case !fired:
				t.Fatal("no call took the copy's name away")
			case err != nil:
				t.Errorf("the move gave %v", err)
			}
			if !holding(mount, "media/a", saved) {
				t.Error("the file saved is not at its name")
			}
			if !holding(mount, tc.at, "film") {
				t.Errorf("the copy is not at %s", tc.at)
			}
			if !absent(mount, "Atoll/tmp/7.part") {
				t.Error("tmp/ keeps the operation's name")
			}
		})
	}
}

// The name a copy leaves is given back what the rename into tmp/ took that is not the copy, synced there, before the
// name in tmp/ goes; and when that name was taken again meanwhile, what was taken waits in tmp/, the move not said done,
// for the reprise to try again (ErrWaitsInTmp).
func TestWhatARenameIntoTmpTookThatIsNoCopyWaitsWhileItsNameIsTaken(t *testing.T) {
	const saved, later = "a file saved at a", "a file saved later at a"
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	row := rowAt(t, mount, "a")
	op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
	taken := false
	hook := lettingGo("a", "7.part", func() { taken = true; save(t, mount, "media/a", saved) })
	_, _, err := openAt(t, mount, func(call, at string) error {
		if taken && call == "link" && at == "a" {
			// The name is taken again right before what was taken goes back to it.
			put(t, mount, "media/a", later)
		}
		return hook(call, at)
	}).RenameFile(op, row)
	if !errors.Is(err, ErrWaitsInTmp) {
		t.Fatalf("the rename gave %v, want what it took waiting in tmp/", err)
	}
	if !holding(mount, "media/a", later) || !holding(mount, "Atoll/tmp/7.part", saved) || !holding(mount, "media/b", "film") {
		t.Error("a file is not where it must be: the later one at its name, the one taken in tmp/, the copy at its new name")
	}
}

// What stops such a move leaves nothing a user wrote without a name, and the copy at one of its names: each call of it
// failing in turn, with a file saved at the copy's name right before that name goes. And the move says so: a call that
// failed is never a move done, but for the close of a folder's handle, once what it was opened for is done.
func TestALinkedMoveThroughTmpStoppedAtEachCall(t *testing.T) {
	const saved = "a file saved at a"
	run := func(at int) (mount string, calls []string, fired bool, err error) {
		mount = newMount(t)
		put(t, mount, "media/a", "film")
		row := rowAt(t, mount, "a")
		op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
		hook := lettingGo("a", "7.part", func() { fired = true; save(t, mount, "media/a", saved) })
		_, _, err = openAt(t, mount, func(call, name string) error {
			if err := hook(call, name); err != nil {
				return err
			}
			if calls = append(calls, call+" "+name); len(calls) == at {
				return syscall.EIO
			}
			return nil
		}).RenameFile(op, row)
		return mount, calls, fired, err
	}
	_, calls, fired, err := run(0)
	if !fired || len(calls) < 8 || err != nil {
		t.Fatalf("the move made %q, a file saved: %v, %v", calls, fired, err)
	}
	for i, call := range calls {
		mount, _, fired, err := run(i + 1)
		if err == nil && !strings.HasPrefix(call, "close ") {
			t.Errorf("call %d of %d (%s) failing: the move says it is done", i+1, len(calls), call)
		}
		kept := func(text string) bool {
			return holding(mount, "media/a", text) || holding(mount, "media/b", text) || holding(mount, "Atoll/tmp/7.part", text)
		}
		if !kept("film") {
			t.Errorf("call %d of %d (%s) failing: the copy has no name", i+1, len(calls), call)
		}
		if fired && !kept(saved) {
			t.Errorf("call %d of %d (%s) failing: the file saved has no name", i+1, len(calls), call)
		}
	}
}

// The reprise of a move through tmp/, on a disk that ntfs-3g mounts, loses nothing a user wrote either (specs.md
// §17.2): a copy found with both names has its source's name let go of through tmp/ as the move would have, so that a
// file saved at it as the reprise takes it goes back to it; a file the move took into tmp/ that is not the copy goes
// back to the name it left, its name in tmp/ alone going when it has that name too; and while that name holds another
// file, it waits in tmp/, the operation planned, for a later reprise.
func TestTheRepriseOfAMoveThroughTmp(t *testing.T) {
	const (
		trashed = "Atoll/trash/2026-01-01/1/Films/a"
		park    = "Atoll/tmp/1.part"
		saved   = "a file saved at a"
		later   = "another file, put at a"
	)
	film := func(mount string) { put(t, mount, "media/Films/a", "film") }
	// stopped is a move to the trash killed right before the nth call of a kind, with a file saved at the copy's name
	// right before the move renames that name into tmp/.
	stopped := func(t *testing.T, call string, nth int) (*pool, *Op) {
		t.Helper()
		p := newPool(t, film)
		p.driver = "fuseblk"
		row := p.copyRow("Films/a")
		op := p.beginTrash("Films/a", row)
		hook := lettingGo("a", "1.part", func() { save(t, p.mount, "media/Films/a", saved) })
		seen, killed := 0, false
		_, err := p.disk(func(c, name string) error {
			if c == call && !killed {
				seen++
				killed = seen == nth
			}
			if killed {
				return errKilled
			}
			return hook(c, name)
		}).ToTrash(op, row)
		if !errors.Is(err, errKilled) {
			t.Fatalf("not killed before %s %d: %v", call, nth, err)
		}
		return p, op
	}
	resume := func(p *pool, fail func(call, name string) error) error {
		p.t.Helper()
		planned, err := catalog.PlannedOps(p.t.Context(), p.db)
		if err != nil {
			p.t.Fatal(err)
		}
		_, err = p.disk(fail).Recover(p.t.Context(), p.db, planned, repriseNow, retention)
		return err
	}
	t.Run("a file saved as the reprise takes the name", func(t *testing.T) {
		p, op := stopped(t, "plainrename", 1)
		if !holding(p.mount, "media/Films/a", "film") || !holding(p.mount, trashed, "film") || !absent(p.mount, park) {
			t.Fatal("the copy is not at both its names alone")
		}
		err := resume(p, once("plainrename", func() { save(t, p.mount, "media/Films/a", saved) }, nil))
		if err != nil || p.opState(op.ID) != "done" {
			t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
		}
		if !holding(p.mount, "media/Films/a", saved) || !holding(p.mount, trashed, "film") || !absent(p.mount, park) {
			t.Error("the file saved is not at its name, the copy in the trash and nothing in tmp/")
		}
	})
	t.Run("a file the move took goes back", func(t *testing.T) {
		// The third link is the one that gives back what the rename into tmp/ took.
		p, op := stopped(t, "link", 3)
		if !holding(p.mount, park, saved) || !absent(p.mount, "media/Films/a") {
			t.Fatal("the file saved is not in tmp/ alone")
		}
		if err := resume(p, nil); err != nil || p.opState(op.ID) != "done" {
			t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
		}
		if !holding(p.mount, "media/Films/a", saved) || !holding(p.mount, trashed, "film") || !absent(p.mount, park) {
			t.Error("the file saved is not back at its name, the copy in the trash and nothing in tmp/")
		}
	})
	t.Run("a file the move took has its name back already", func(t *testing.T) {
		// The second unlink is the one of the name in tmp/ once what it holds is linked back.
		p, op := stopped(t, "unlink", 2)
		if !holding(p.mount, park, saved) || !holding(p.mount, "media/Films/a", saved) {
			t.Fatal("the file saved does not have both names")
		}
		if err := resume(p, nil); err != nil || p.opState(op.ID) != "done" {
			t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
		}
		if !holding(p.mount, "media/Films/a", saved) || !holding(p.mount, trashed, "film") || !absent(p.mount, park) {
			t.Error("the file saved is not at its name alone, the copy in the trash")
		}
	})
	t.Run("a file the move took waits while its name is taken", func(t *testing.T) {
		p, op := stopped(t, "link", 3)
		put(t, p.mount, "media/Films/a", later)
		if err := resume(p, nil); !errors.Is(err, ErrWaitsInTmp) || p.opState(op.ID) != "planned" {
			t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
		}
		if !holding(p.mount, park, saved) || !holding(p.mount, "media/Films/a", later) || !holding(p.mount, trashed, "film") {
			t.Fatal("a file moved or went while the name was taken")
		}
		if err := os.Remove(filepath.Join(p.mount, "media", "Films", "a")); err != nil {
			t.Fatal(err)
		}
		if err := resume(p, nil); err != nil || p.opState(op.ID) != "done" {
			t.Fatalf("once the name is free: %v, the operation %s", err, p.opState(op.ID))
		}
		if !holding(p.mount, "media/Films/a", saved) || !holding(p.mount, trashed, "film") || !absent(p.mount, park) {
			t.Error("the file saved is not back at its name once it is free")
		}
	})
	// The copy back at the name it left, as a user moves it there from where the move put it, does not make what the
	// move took from that name a stranger: with the operation closed, nothing would ever bring it back from tmp/.
	t.Run("a file the move took waits while the copy is back at its name", func(t *testing.T) {
		p, op := stopped(t, "link", 3)
		if err := os.Rename(filepath.Join(p.mount, filepath.FromSlash(trashed)), filepath.Join(p.mount, "media", "Films", "a")); err != nil {
			t.Fatal(err)
		}
		if err := resume(p, nil); !errors.Is(err, ErrWaitsInTmp) || p.opState(op.ID) != "planned" {
			t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
		}
		if !holding(p.mount, park, saved) || !holding(p.mount, "media/Films/a", "film") {
			t.Fatal("a file moved or went while the copy held the name")
		}
		if err := os.Rename(filepath.Join(p.mount, "media", "Films", "a"), filepath.Join(p.mount, "media", "Films", "b")); err != nil {
			t.Fatal(err)
		}
		if err := resume(p, nil); err != nil || p.opState(op.ID) != "undone" {
			t.Fatalf("once the name is free: %v, the operation %s", err, p.opState(op.ID))
		}
		if !holding(p.mount, "media/Films/a", saved) || !holding(p.mount, "media/Films/b", "film") || !absent(p.mount, park) {
			t.Error("the file saved is not back at its name once it is free")
		}
	})
}

// On a disk whose driver has RENAME_NOREPLACE, a reprise that finds a copy with both names removes the source's by an
// unlink, as before: a rename there leaves no such copy, and what does, ntfs3 once a device failed between the syncs of a
// move's two folders, is measured for unlink alone (specs.md §17.2, TestARepriseCountsTheNamesThatDisagree).
func TestTheRepriseOfADiskWithTheFlagRenamesNothingIntoTmp(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	row := p.copyRow("Films/a")
	op := p.beginTrash("Films/a", row)
	if _, err := p.disk((&killedBefore{after: "unlink", call: "plainrename", driver: asNTFS3G}).fail).ToTrash(op, row); !errors.Is(err, errKilled) {
		t.Fatalf("not killed with both names: %v", err)
	}
	planned, err := catalog.PlannedOps(t.Context(), p.db)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	_, err = p.disk(func(call, name string) error {
		calls = append(calls, call)
		return nil
	}).Recover(t.Context(), p.db, planned, repriseNow, retention)
	if err != nil || p.opState(op.ID) != "done" || !absent(p.mount, "media/Films/a") {
		t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
	}
	for _, call := range calls {
		if call == "plainrename" {
			t.Error("the reprise renamed a name into tmp/")
		}
	}
}

// A move through tmp/ that moves nothing, the name it goes to taken since its look, takes its name in tmp/ away and
// syncs tmp/ before it says so: the operation is then committed undone, and no name of it may stay in tmp/, durable,
// where a power cut would bring it back with nothing planned that settles it, a second name of a copy that a walk
// would take for a move of Atoll's own (specs.md §17.1, invariant 11). Found by TLC once the model had the move's
// steps apart (Replication.tla, LinkEdited, Inv11_OwnOpsNotUsers; conformance/models/README.md).
func TestAMoveThroughTmpThatMovesNothingSyncsTmp(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	row := rowAt(t, mount, "a")
	op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
	var after []string
	gone := false
	_, _, err := openAt(t, mount, func(call, at string) error {
		switch {
		case call == "link" && at == "b":
			// The new name is taken between the look at it and the link.
			put(t, mount, "media/b", "another film")
		case call == "unlink" && at == "7.part":
			gone = true
		case gone:
			after = append(after, call+" "+at)
		}
		return asNTFS3G(call, at)
	}).RenameFile(op, row)
	if !errors.Is(err, ErrPathTaken) {
		t.Fatalf("the rename gave %v, want the new name taken", err)
	}
	if !gone || !absent(mount, "Atoll/tmp/7.part") {
		t.Fatal("tmp/ keeps the operation's name")
	}
	if !slices.Contains(after, "sync tmp") {
		t.Errorf("after the name in tmp/ went: %q; want tmp/ synced", after)
	}
	if !holding(mount, "media/a", "film") || !holding(mount, "media/b", "another film") {
		t.Error("a file is not where it was")
	}
}
