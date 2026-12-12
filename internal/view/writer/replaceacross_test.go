package writer

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// acrossBench makes Films/new.mkv through the view, on t1, beside Films/a.mkv, which the view presents from t2. With
// held, t1 holds its copy of a.mkv, as the catalog says; without, it holds none there: with gone, the catalog still
// says it holds one, and without, its row is gone too.
func acrossBench(t *testing.T, held, gone bool) *bench {
	t.Helper()
	return acrossBenchWith(t, held, gone, nil)
}

// acrossBenchWith is acrossBench, first running before on the bench as it is made.
func acrossBenchWith(t *testing.T, held, gone bool, before func(b *bench)) *bench {
	t.Helper()
	b := newBench(t, "ext4")
	if before != nil {
		before(b)
	}
	b.create("Films/new.mkv", "new")
	if !held {
		if err := os.Remove(filepath.Join(b.mount["t1"], "media", "Films", "a.mkv")); err != nil {
			t.Fatal(err)
		}
		if !gone {
			if _, err := b.w.db.ExecContext(t.Context(), "DELETE FROM copies WHERE disk_id = 't1' AND file_id = 1"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if from, onto := b.lookup("Films/new.mkv").Disk, b.lookup("Films/a.mkv").Disk; from != "t1" || onto != "t2" {
		t.Fatalf("new.mkv is presented from %s and a.mkv from %s, want t1 and t2", from, onto)
	}
	return b
}

// replacement gives the view's replacement as its journal holds it, whatever became of it, and the disk of its
// operation of ops.
func (b *bench) replacement() (state, disk, opDisk string) {
	b.t.Helper()
	err := b.w.db.QueryRowContext(b.t.Context(), `SELECT v.state, v.disk_id, o.disk_id FROM view_ops v JOIN ops o ON o.id = v.op_id
		WHERE v.kind = 'replace'`).Scan(&state, &disk, &opDisk)
	if err != nil {
		b.t.Fatal(err)
	}
	return state, disk, opDisk
}

func texts(trash map[string]string) []string {
	out := []string{}
	for _, text := range trash {
		out = append(out, text)
	}
	return out
}

// A rename through the view onto a name presented from another disk than its source's replaces it, as an atomic save
// whose temporary file landed on another disk does (specs.md §21.2; the maintainer's decision 8 of 2026-12-09, "the
// code follows §21.2"): the rename is made on the source's disk, and one copy of the file replaced goes to the trash
// first, `overwritten`: the one the rename lands on, on that disk, or, where that disk holds none at the new name,
// the one presented, on its own disk. The view then presents the file renamed, from its disk. Before, the view
// answered EXDEV, and the save failed.
func TestARenameOntoANameOfAnotherDisk(t *testing.T) {
	for _, tc := range []struct {
		name       string
		held, gone bool
		trash      string
		t2         string
	}{
		{name: "the source's disk holds a copy there", held: true, trash: "t1", t2: "from t2"},
		{name: "the source's disk holds none", trash: "t2", t2: "absent"},
		{name: "the source's disk holds none, though the catalog says one", gone: true, trash: "t2", t2: "absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := acrossBench(t, tc.held, tc.gone)
			if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err != nil {
				t.Fatalf("the rename onto a name of another disk: %v", err)
			}
			if got := b.on("t1", "Films/a.mkv") + ", " + b.on("t1", "Films/new.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != "new, absent, "+tc.t2 {
				t.Errorf("t1's a.mkv, t1's new.mkv, t2's a.mkv: %s", got)
			}
			other := map[string]string{"t1": "t2", "t2": "t1"}[tc.trash]
			if got := texts(b.trashed(tc.trash)); len(got) != 1 || got[0] != "from "+tc.trash {
				t.Errorf("the trash of %s holds %v", tc.trash, got)
			}
			if got := b.trashed(other); len(got) != 0 {
				t.Errorf("the trash of %s holds %v", other, got)
			}
			if state, disk, opDisk := b.replacement(); state != catalog.OpDone || disk != "t1" || opDisk != tc.trash {
				t.Errorf("the replacement is %s, on %s, its trash on %s", state, disk, opDisk)
			}
			var reason string
			if err := b.w.db.QueryRowContext(t.Context(), "SELECT reason FROM trash WHERE disk_id = ?", tc.trash).Scan(&reason); err != nil || reason != "overwritten" {
				t.Errorf("the trash row: %q, %v", reason, err)
			}
			if n := b.lookup("Films/a.mkv"); n == nil || n.Disk != "t1" || n.Size != 3 {
				t.Errorf("a.mkv presents %+v", n)
			}
			if n, err := b.tree.Lookup(t.Context(), "Films/new.mkv"); err != nil || n != nil {
				t.Errorf("new.mkv presents %+v, %v", n, err)
			}
			if b.planned() != 0 {
				t.Errorf("%d operations left planned", b.planned())
			}
		})
	}
}

// The copy that goes on another disk goes as a deletion's does: with no handle of the view on that disk the rename is
// refused, and what its checks may not remove there is not removed; nothing changes, and nothing is journaled.
func TestARenameOntoANameOfAnotherDiskIsCheckedThere(t *testing.T) {
	unchanged := func(t *testing.T, b *bench) {
		t.Helper()
		if got := b.on("t1", "Films/new.mkv") + ", " + b.on("t1", "Films/a.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != "new, absent, from t2" {
			t.Errorf("t1's new.mkv, t1's a.mkv, t2's a.mkv: %s", got)
		}
		var n int
		if err := b.w.db.QueryRowContext(t.Context(), "SELECT count(*) FROM view_ops WHERE kind = 'replace'").Scan(&n); err != nil || n != 0 {
			t.Errorf("%d replacements journaled, %v", n, err)
		}
		if got := len(b.trashed("t1")) + len(b.trashed("t2")); got != 0 {
			t.Errorf("%d files in a trash", got)
		}
	}
	t.Run("no handle on the disk of the copy", func(t *testing.T) {
		b := acrossBench(t, false, false)
		b.w.handles.Drop("t2")
		if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); !errors.Is(err, ErrNoHandle) {
			t.Errorf("%v, want ErrNoHandle", err)
		}
		unchanged(t, b)
	})
	t.Run("a folder of the copy's disk its caller may not write to", func(t *testing.T) {
		// The catalog presents the folder 0777, as t1 holds it; t2 holds it 0755, as a chmod made directly there
		// that no pass has recorded leaves it: another account removes no name from it.
		b := acrossBenchWith(t, false, false, func(b *bench) {
			b.presentAs(0o644, 0o777, me, myGroup)
			b.chmod("t1", "Films", 0o777)
			b.chmod("t2", "Films", 0o755)
		})
		if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, another); !errors.Is(err, syscall.EACCES) {
			t.Errorf("%v, want EACCES", err)
		}
		unchanged(t, b)
	})
	t.Run("a folder of the rename's disk its caller may not make a name in", func(t *testing.T) {
		// The file comes from another folder, which its caller may write to. The catalog presents Films 0777, as t2
		// holds it; t1 holds it 0755, and no a.mkv there: the rename would make a name in it, which another account
		// may not, though it may remove the copy presented from t2's.
		b := acrossBenchWith(t, false, false, func(b *bench) {
			b.presentAs(0o644, 0o777, me, myGroup)
			b.chmod("t1", "Films", 0o755)
			b.chmod("t2", "Films", 0o777)
			if _, err := b.w.Mkdir(b.t.Context(), "Series", 0o777, root); err != nil {
				b.t.Fatal(err)
			}
			b.chmod("t1", "Series", 0o777)
			b.create("Series/new.mkv", "other")
		})
		if from := b.lookup("Series/new.mkv").Disk; from != "t1" {
			t.Fatalf("Series/new.mkv is presented from %s, want t1", from)
		}
		if err := b.w.Rename(t.Context(), "Series/new.mkv", "Films/a.mkv", false, another); !errors.Is(err, syscall.EACCES) {
			t.Errorf("%v, want EACCES", err)
		}
		unchanged(t, b)
		if got := b.on("t1", "Series/new.mkv"); got != "other" {
			t.Errorf("t1's Series/new.mkv: %s", got)
		}
		// With the folder writable there, the same rename is made.
		b.chmod("t1", "Films", 0o777)
		if err := b.w.Rename(t.Context(), "Series/new.mkv", "Films/a.mkv", false, another); err != nil {
			t.Fatal(err)
		}
		if got := b.on("t1", "Films/a.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != "other, absent" {
			t.Errorf("t1's a.mkv, t2's a.mkv: %s", got)
		}
	})
}

// A fault on either disk of a replacement that has two (specs.md §17.1, §21.2). A move to the trash that fails is
// resolved at once, undone, and nothing changed; on a disk that cannot be relied on it stays planned, and the view's
// reprise undoes it. A rename that fails once the copy is in the trash leaves the operation planned, and the reprise
// finishes it by the table of §17.2: the rename made then, or, when what was to move is gone, the operation done with
// a warning, what it replaced in the trash either way.
func TestARenameOntoANameOfAnotherDiskWithAFault(t *testing.T) {
	failing := func(b *bench, disk string, err error) {
		b.machine.setFail(b.mount[disk], func(call, _ string) error {
			if call == "rename" {
				return err
			}
			return nil
		})
	}
	for _, tc := range []struct {
		name    string
		err     error
		planned int
	}{
		{name: "the move to the trash refused", err: syscall.EACCES},
		{name: "the move to the trash on a disk that cannot be relied on", err: syscall.EIO, planned: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := acrossBench(t, false, false)
			failing(b, "t2", tc.err)
			if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err == nil {
				t.Fatal("the rename went through")
			}
			b.machine.setFail(b.mount["t2"], nil)
			if b.planned() != tc.planned {
				t.Fatalf("%d operations left planned, want %d", b.planned(), tc.planned)
			}
			if err := b.w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := b.on("t1", "Films/new.mkv") + ", " + b.on("t1", "Films/a.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != "new, absent, from t2" {
				t.Errorf("t1's new.mkv, t1's a.mkv, t2's a.mkv: %s", got)
			}
			if state, _, _ := b.replacement(); state != catalog.OpUndone {
				t.Errorf("the replacement is %s", state)
			}
			if got := b.trashed("t2"); len(got) != 0 || b.planned() != 0 {
				t.Errorf("the trash of t2 holds %v, %d operations planned", got, b.planned())
			}
			if n := b.lookup("Films/a.mkv"); n == nil || n.Disk != "t2" {
				t.Errorf("a.mkv presents %+v", n)
			}
		})
	}
	for _, gone := range []bool{false, true} {
		name := "the rename made at the reprise"
		if gone {
			name = "what was to move gone before the reprise"
		}
		t.Run(name, func(t *testing.T) {
			b := acrossBench(t, false, false)
			failing(b, "t1", syscall.EIO)
			if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); !errors.Is(err, ops.ErrDiskLost) {
				t.Fatalf("the rename: %v, want one that stays planned", err)
			}
			b.machine.setFail(b.mount["t1"], nil)
			if state, disk, opDisk := b.replacement(); state != catalog.OpPlanned || disk != "t1" || opDisk != "t2" || b.planned() != 1 {
				t.Fatalf("the replacement is %s, on %s, its trash on %s, %d operations planned", state, disk, opDisk, b.planned())
			}
			if got := texts(b.trashed("t2")); len(got) != 1 || got[0] != "from t2" {
				t.Fatalf("the trash of t2 holds %v", got)
			}
			// While it is planned, its second disk away, nothing resolves it: the copy's disk says whether it went.
			b.w.handles.Drop("t2")
			if err := b.w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			if state, _, _ := b.replacement(); state != catalog.OpPlanned {
				t.Fatalf("resolved %s with no handle on the disk of the copy", state)
			}
			h, err := ops.Open(b.machine, &b.w.config.Disks[1], 0)
			if err != nil {
				t.Fatal(err)
			}
			b.w.handles.Set("t2", h)
			if gone {
				if err := os.Remove(filepath.Join(b.mount["t1"], "media", "Films", "new.mkv")); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := "new"
			if gone {
				want = "absent"
			}
			if got := b.on("t1", "Films/a.mkv") + ", " + b.on("t1", "Films/new.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != want+", absent, absent" {
				t.Errorf("t1's a.mkv, t1's new.mkv, t2's a.mkv: %s", got)
			}
			if got := texts(b.trashed("t2")); len(got) != 1 || got[0] != "from t2" {
				t.Errorf("the trash of t2 holds %v", got)
			}
			if state, _, _ := b.replacement(); state != catalog.OpDone || b.planned() != 0 {
				t.Errorf("the replacement is %s, %d operations planned", state, b.planned())
			}
		})
	}
}

// The view's check every 30 s resolves a replacement of two disks left planned once either of them is there again, the
// other never having left; with neither back, it stays planned (specs.md §21.2).
func TestTheRecheckResolvesAReplacementOfTwoDisks(t *testing.T) {
	for _, back := range []string{"", "t1", "t2"} {
		t.Run("back: "+back, func(t *testing.T) {
			b := acrossBench(t, false, false)
			b.machine.setFail(b.mount["t1"], func(call, _ string) error {
				if call == "rename" {
					return syscall.EIO
				}
				return nil
			})
			if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err == nil {
				t.Fatal("the rename went through")
			}
			b.machine.setFail(b.mount["t1"], nil)
			err := b.w.Recheck(t.Context(), func(disk string) (int64, bool) {
				if disk == back {
					return math.MaxInt64, true
				}
				return 0, false
			})
			if err != nil {
				t.Fatal(err)
			}
			want := catalog.OpDone
			if back == "" {
				want = catalog.OpPlanned
			}
			if state, _, _ := b.replacement(); state != want {
				t.Errorf("the replacement is %s, want %s", state, want)
			}
		})
	}
}

// acrossUntouched says that a rename onto Films/a.mkv, presented from t2, that was refused changed nothing: no
// replacement journaled, nothing in a trash, the file to rename and the copy presented where they were.
func acrossUntouched(t *testing.T, b *bench) {
	t.Helper()
	if got := b.on("t1", "Films/new.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != "new, from t2" {
		t.Errorf("t1's new.mkv, t2's a.mkv: %s", got)
	}
	var n int
	if err := b.w.db.QueryRowContext(t.Context(), "SELECT count(*) FROM view_ops WHERE kind = 'replace'").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d replacements journaled, %v", n, err)
	}
	if got := len(b.trashed("t1")) + len(b.trashed("t2")); got != 0 {
		t.Errorf("%d files in a trash", got)
	}
}

// What changed between a rename's checks and its operation, on either disk of a replacement that has two (specs.md
// §21.2): the rename's disk, which held nothing at the new name, is looked at again right before anything is journaled,
// and a file made there meanwhile, or a look that fails, refuses the rename, where the copy presented would go to the
// trash for a rename that then lands on another file; and the copy's folder on its own disk must be the one the checks
// found there. Nothing changes.
func TestARenameOntoANameOfAnotherDiskLooksAgain(t *testing.T) {
	// onceChecked runs do once, the first time t2 is asked for a.mkv: by the check of the removal there, the last
	// before the operation, after every check on t1.
	onceChecked := func(b *bench, do func()) {
		done := false
		b.machine.setFail(b.mount["t2"], func(call, name string) error {
			if call == "stat" && name == "a.mkv" && !done {
				done = true
				do()
			}
			return nil
		})
	}
	t.Run("a file made meanwhile at the new name on the rename's disk", func(t *testing.T) {
		b := acrossBench(t, false, false)
		onceChecked(b, func() { mustWrite(t, filepath.Join(b.mount["t1"], "media", "Films", "a.mkv"), "made meanwhile") })
		if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); !errors.Is(err, ops.ErrChanged) {
			t.Errorf("%v, want ErrChanged", err)
		}
		acrossUntouched(t, b)
		if got := b.on("t1", "Films/a.mkv"); got != "made meanwhile" {
			t.Errorf("t1's a.mkv: %s", got)
		}
	})
	t.Run("a look at the rename's disk that fails", func(t *testing.T) {
		b := acrossBench(t, false, false)
		fails := false
		b.machine.setFail(b.mount["t1"], func(call, name string) error {
			if fails && call == "stat" && name == "a.mkv" {
				return syscall.EIO
			}
			return nil
		})
		onceChecked(b, func() { fails = true })
		if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err == nil {
			t.Error("the rename was made though its disk could not be looked at")
		}
		acrossUntouched(t, b)
	})
	t.Run("another folder at the copy's on its disk", func(t *testing.T) {
		// Once t2's checks are made, at the operation's first look at t1: t2's Films is moved away and another put
		// at its name, which holds a name of the same file.
		b := acrossBench(t, false, false)
		checked, swapped := false, false
		onceChecked(b, func() { checked = true })
		b.machine.setFail(b.mount["t1"], func(call, name string) error {
			if !checked || swapped || call != "stat" || name != "new.mkv" {
				return nil
			}
			swapped = true
			films := filepath.Join(b.mount["t2"], "media", "Films")
			for _, err := range []error{os.Rename(films, films+".old"), os.Mkdir(films, 0o755), os.Link(filepath.Join(films+".old", "a.mkv"), filepath.Join(films, "a.mkv"))} {
				if err != nil {
					t.Error(err)
				}
			}
			return nil
		})
		if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); !errors.Is(err, ops.ErrChanged) {
			t.Errorf("%v, want ErrChanged", err)
		}
		if !swapped {
			t.Fatal("the folder was not swapped")
		}
		acrossUntouched(t, b)
	})
}

// A move to the trash, on the copy's disk, that answers an error though it moved the copy is resolved there at once, by
// the table of §17.2 (specs.md §17.1, §21.2): the copy is in the trash of its disk, so the replacement goes on, and
// the rename is made on the other.
func TestARenameOntoANameOfAnotherDiskWhoseMoveAnswersAnError(t *testing.T) {
	b := acrossBench(t, false, false)
	moved := false
	b.machine.setFail(b.mount["t2"], func(call, name string) error {
		if moved || call != "rename" || name != "a.mkv" {
			return nil
		}
		dirs, err := filepath.Glob(filepath.Join(b.mount["t2"], "Atoll", "trash", "*", "*", "Films"))
		if err != nil || len(dirs) != 1 {
			t.Errorf("the trash's folder for the copy: %v, %v", dirs, err)
			return nil
		}
		moved = true
		if err := os.Rename(filepath.Join(b.mount["t2"], "media", "Films", "a.mkv"), filepath.Join(dirs[0], "a.mkv")); err != nil {
			t.Error(err)
		}
		return syscall.EACCES
	})
	if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err != nil {
		t.Fatalf("%v", err)
	}
	if !moved {
		t.Fatal("the move was not made by the test")
	}
	if state, disk, opDisk := b.replacement(); state != catalog.OpDone || disk != "t1" || opDisk != "t2" {
		t.Errorf("the replacement is %s, its rename on %s, its trash on %s", state, disk, opDisk)
	}
	if got := b.on("t1", "Films/a.mkv") + ", " + b.on("t1", "Films/new.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != "new, absent, absent" {
		t.Errorf("t1's a.mkv, t1's new.mkv, t2's a.mkv: %s", got)
	}
	if got := texts(b.trashed("t2")); len(got) != 1 || got[0] != "from t2" || len(b.trashed("t1")) != 0 {
		t.Errorf("t2's trash: %v, t1's: %v", got, b.trashed("t1"))
	}
}

// The folder of the new name, where the rename's disk holds none: it is made there as the folders above a new name
// are, after the one the copy's disk holds, and the rename lands in it once the copy presented is in the trash of
// its own disk (specs.md §21.2). Where that disk holds something else at the folder's name, the folder cannot be
// made: the rename is refused before anything is journaled, as the path is taken there, and nothing changes. Before
// the look, the copy presented went to the trash for a rename that then failed, and failed again at each reprise:
// the file hidden, its replacement planned for as long as that name was taken.
func TestARenameOntoANameOfAnotherDiskIntoAFolderItsDiskLacks(t *testing.T) {
	lacking := func(t *testing.T) *bench {
		t.Helper()
		b := newBench(t, "ext4")
		if _, err := b.w.Mkdir(t.Context(), "Series", 0o755, root); err != nil {
			t.Fatal(err)
		}
		b.create("Series/new.mkv", "new")
		if err := os.RemoveAll(filepath.Join(b.mount["t1"], "media", "Films")); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			"DELETE FROM copies WHERE disk_id = 't1' AND file_id = 1",
			"DELETE FROM entries WHERE disk_id = 't1' AND CAST(lpath AS TEXT) = 'Films'",
		} {
			if _, err := b.w.db.ExecContext(t.Context(), q); err != nil {
				t.Fatal(err)
			}
		}
		if from, onto := b.lookup("Series/new.mkv").Disk, b.lookup("Films/a.mkv").Disk; from != "t1" || onto != "t2" {
			t.Fatalf("new.mkv is presented from %s and a.mkv from %s, want t1 and t2", from, onto)
		}
		return b
	}
	t.Run("made", func(t *testing.T) {
		b := lacking(t)
		if err := b.w.Rename(t.Context(), "Series/new.mkv", "Films/a.mkv", false, root); err != nil {
			t.Fatalf("the rename into a folder its disk lacks: %v", err)
		}
		if got := b.on("t1", "Films/a.mkv") + ", " + b.on("t1", "Series/new.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != "new, absent, absent" {
			t.Errorf("t1's Films/a.mkv, t1's Series/new.mkv, t2's Films/a.mkv: %s", got)
		}
		if got := texts(b.trashed("t2")); len(got) != 1 || got[0] != "from t2" || len(b.trashed("t1")) != 0 {
			t.Errorf("t2's trash: %v, t1's: %v", got, b.trashed("t1"))
		}
		if state, disk, opDisk := b.replacement(); state != catalog.OpDone || disk != "t1" || opDisk != "t2" {
			t.Errorf("the replacement is %s, its rename on %s, its trash on %s", state, disk, opDisk)
		}
		if n := b.lookup("Films/a.mkv"); n == nil || n.Disk != "t1" || n.Size != 3 {
			t.Errorf("a.mkv presents %+v", n)
		}
		if b.planned() != 0 {
			t.Errorf("%d operations left planned", b.planned())
		}
	})
	t.Run("its name taken there by a file", func(t *testing.T) {
		b := lacking(t)
		mustWrite(t, filepath.Join(b.mount["t1"], "media", "Films"), "a file at the folder's name")
		if err := b.w.Rename(t.Context(), "Series/new.mkv", "Films/a.mkv", false, root); !errors.Is(err, ops.ErrPathTaken) {
			t.Errorf("%v, want ErrPathTaken", err)
		}
		if got := b.on("t1", "Series/new.mkv") + ", " + b.on("t2", "Films/a.mkv"); got != "new, from t2" {
			t.Errorf("t1's Series/new.mkv, t2's Films/a.mkv: %s", got)
		}
		var n int
		if err := b.w.db.QueryRowContext(t.Context(), "SELECT count(*) FROM view_ops WHERE kind = 'replace'").Scan(&n); err != nil || n != 0 {
			t.Errorf("%d replacements journaled, %v", n, err)
		}
		if got := len(b.trashed("t1")) + len(b.trashed("t2")); got != 0 || b.planned() != 0 {
			t.Errorf("%d files in a trash, %d operations planned", got, b.planned())
		}
		if n := b.lookup("Films/a.mkv"); n == nil || n.Disk != "t2" {
			t.Errorf("a.mkv presents %+v", n)
		}
	})
}
