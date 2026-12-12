package ops

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// The copy a move of the view left on a full disk whose trash has no room leaves its path through <workdir>/tmp/
// (specs.md §21.2; the maintainer, 2026-12-10): its name is renamed into tmp/, at <op id>.part, which takes whatever
// that name holds at that instant, and what arrived is looked at there, where nothing else writes. It was a look, then
// an unlink by name: a file a program saved at that name between the two was removed in silence, on every driver
// (conformance/models/README.md, flaw 72).

const (
	leftAt   = "media/Series/e01"
	leftPart = "Atoll/tmp/6.part"
)

// leftOp is the operation that removes the copy at Series/e01.
func leftOp(row *catalog.KnownCopy) *Op {
	return &Op{ID: 6, Disk: "t1", Kind: catalog.OpUnlink, Path: "Series/e01", FileKey: row.FileKey.String}
}

// leavingItsPath fires fire right before the first call that takes the copy's name away: the unlink of that name, or
// the rename of it into tmp/, at its operation's name. Every call is then answered as then does, when one is given.
func leavingItsPath(fire func(), then func(call, at string) error) func(string, string) error {
	done := false
	return func(call, at string) error {
		if !done && ((call == "unlink" && at == "e01") || (call == "plainrename" && at == "6.part")) {
			done = true
			fire()
		}
		if then != nil {
			return then(call, at)
		}
		return nil
	}
}

// What a program does at the copy's name right before that name goes is kept, at that name: a file saved there, or
// the copy written into. The removal says ErrGone, as when its look right before finds either, and nothing stays in
// tmp/.
func TestWhatAProgramDoesAsACopyLeftLeavesItsPathIsKept(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, mount string)
		text   string
	}{
		{"a file saved at its name", func(t *testing.T, mount string) { save(t, mount, leftAt, "a file saved") }, "a file saved"},
		{"the copy written into", func(t *testing.T, mount string) {
			writeInPlace(t, filepath.Join(mount, filepath.FromSlash(leftAt)), "episode, edited")
		}, "episode, edited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mount := newMount(t)
			put(t, mount, leftAt, "episode")
			row := rowAt(t, mount, "Series/e01")
			fired := false
			err := openAt(t, mount, leavingItsPath(func() { fired = true; tc.change(t, mount) }, nil)).RemoveLeft(leftOp(row), row, nil)
			switch {
			case !fired:
				t.Fatal("no call took the copy's name away")
			case !errors.Is(err, ErrGone):
				t.Errorf("the removal gave %v, want ErrGone", err)
			}
			if !holding(mount, leftAt, tc.text) {
				t.Error("what the program wrote is not at the name")
			}
			if !absent(mount, leftPart) {
				t.Error("tmp/ keeps the operation's name")
			}
		})
	}
}

// The copy as its row says goes: nothing at its path, nothing in tmp/, and tmp/ is synced once its name there went,
// before the folder it left, so that no name of the operation stays there, durable, once it is committed.
func TestACopyLeftGoesThroughTmp(t *testing.T) {
	mount := newMount(t)
	put(t, mount, leftAt, "episode")
	put(t, mount, "media/Series/e02", "other")
	row := rowAt(t, mount, "Series/e01")
	var calls []string
	err := openAt(t, mount, func(call, at string) error {
		calls = append(calls, call+" "+at)
		return nil
	}).RemoveLeft(leftOp(row), row, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !absent(mount, leftAt) || !absent(mount, leftPart) || !holding(mount, "media/Series/e02", "other") {
		t.Error("the copy is still there, at its path or in tmp/, or its neighbor went")
	}
	taken, gone := slices.Index(calls, "plainrename 6.part"), slices.Index(calls, "unlink 6.part")
	synced, folder := slices.Index(calls, "sync tmp"), slices.Index(calls, "sync Series")
	if taken < 0 || gone < taken || synced < gone || folder < synced || slices.Contains(calls, "unlink e01") {
		t.Errorf("the calls: %v; want the name renamed into tmp/, removed there, tmp/ synced, then its folder, and no unlink of it", calls)
	}
}

// What the rename into tmp/ took that is not the copy goes back to the name it left, and waits in tmp/ while that name
// holds yet another file, the removal saying so (ErrWaitsInTmp): its reprise tries again, and puts it back once the name
// is free.
func TestWhatTheRemovalOfACopyLeftTookWaitsWhileItsNameIsTaken(t *testing.T) {
	const saved, later = "a file saved", "a file saved later"
	mount := newMount(t)
	put(t, mount, leftAt, "episode")
	row := rowAt(t, mount, "Series/e01")
	op := leftOp(row)
	taken := false
	err := openAt(t, mount, leavingItsPath(func() { taken = true; save(t, mount, leftAt, saved) }, func(call, at string) error {
		if taken && (call == "rename" || call == "link") && at == "e01" {
			// The name is taken again right before what was taken goes back to it.
			put(t, mount, leftAt, later)
		}
		return nil
	})).RemoveLeft(op, row, nil)
	if !errors.Is(err, ErrWaitsInTmp) {
		t.Fatalf("the removal gave %v, want what it took waiting in tmp/", err)
	}
	if !holding(mount, leftAt, later) || !holding(mount, leftPart, saved) {
		t.Fatal("a file is not where it must be: the later one at its name, the one taken in tmp/")
	}
	d := openAt(t, mount, nil)
	if _, _, err := d.LeftAt(op); !errors.Is(err, ErrWaitsInTmp) {
		t.Errorf("the reprise gave %v while the name is taken, want what waits in tmp/", err)
	}
	if err := os.Remove(filepath.Join(mount, filepath.FromSlash(leftAt))); err != nil {
		t.Fatal(err)
	}
	gone, other, err := d.LeftAt(op)
	if err != nil || gone || !other {
		t.Errorf("the reprise, the name free: gone %v, other %v, %v; want the file put back, another than the copy", gone, other, err)
	}
	if !holding(mount, leftAt, saved) || !absent(mount, leftPart) {
		t.Error("the file that waited is not back at its name, or tmp/ keeps the operation's name")
	}
}

// A removal stopped at any of its calls loses nothing a program wrote: its reprise puts back at the path what the
// rename took into tmp/, the copy as much as a file saved right before, and the copy stays then, as nothing says it is
// still what the move compared it with (specs.md §21.2).
func TestTheRemovalOfACopyLeftStoppedAtEachCall(t *testing.T) {
	const saved = "a file saved"
	for _, withSave := range []bool{false, true} {
		for _, stop := range []struct {
			call, at string
			n        int
		}{
			{"plainrename", "6.part", 1}, {"stat", "6.part", 2}, {"unlink", "6.part", 1}, {"sync", "tmp", 1},
			{"rename", "e01", 1}, {"syncentry", "e01", 1}, {"sync", "Series", 1},
		} {
			mount := newMount(t)
			put(t, mount, leftAt, "episode")
			row := rowAt(t, mount, "Series/e01")
			op := leftOp(row)
			seen := 0
			stopped := false
			fail := func(call, at string) error {
				if call == stop.call && at == stop.at {
					if seen++; seen == stop.n {
						stopped = true
						return syscall.EIO
					}
				}
				return nil
			}
			fire := func() {
				if withSave {
					save(t, mount, leftAt, saved)
				}
			}
			err := openAt(t, mount, leavingItsPath(fire, fail)).RemoveLeft(op, row, nil)
			name := stop.call + " " + stop.at
			if !stopped {
				continue // a call this case does not make: the give-back's without a save, the removal's with one
			}
			if err == nil {
				t.Errorf("%s, saved %v: no error", name, withSave)
			}
			gone, other, err := openAt(t, mount, nil).LeftAt(op)
			if err != nil {
				t.Errorf("%s, saved %v: the reprise gave %v", name, withSave, err)
				continue
			}
			if !absent(mount, leftPart) {
				t.Errorf("%s, saved %v: tmp/ keeps the operation's name past the reprise", name, withSave)
			}
			switch {
			case withSave:
				if !holding(mount, leftAt, saved) || gone || !other {
					t.Errorf("%s: the file saved is not at its name: gone %v, other %v", name, gone, other)
				}
			case gone:
				// The copy went before the stop: its name in tmp/ removed, which only the copy as its row says gets.
				if !absent(mount, leftAt) || stop.call == "plainrename" || name == "stat 6.part" {
					t.Errorf("%s: the copy went, at a stop before its name in tmp/ was removed", name)
				}
			default:
				if !holding(mount, leftAt, "episode") || other {
					t.Errorf("%s: the copy is not back at its path: other %v", name, other)
				}
			}
		}
	}
}

// What a reprise finds at the operation's name in tmp/ goes back to the path, by a link, which replaces nothing; a
// name there that the path leads to as well, a give-back stopped before its unlink, goes alone.
func TestTheRepriseOfTheRemovalOfACopyLeftSettlesTmpFirst(t *testing.T) {
	mount := newMount(t)
	put(t, mount, leftAt, "episode")
	row := rowAt(t, mount, "Series/e01")
	op := leftOp(row)
	if err := os.MkdirAll(filepath.Join(mount, "Atoll", "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	// The same file at both names.
	if err := os.Link(filepath.Join(mount, filepath.FromSlash(leftAt)), filepath.Join(mount, filepath.FromSlash(leftPart))); err != nil {
		t.Fatal(err)
	}
	gone, other, err := openAt(t, mount, nil).LeftAt(op)
	if err != nil || gone || other {
		t.Errorf("both names: gone %v, other %v, %v", gone, other, err)
	}
	if !holding(mount, leftAt, "episode") || !absent(mount, leftPart) {
		t.Error("both names: the copy is not at its path alone")
	}
	// The copy in tmp/ alone.
	if err := os.Rename(filepath.Join(mount, filepath.FromSlash(leftAt)), filepath.Join(mount, filepath.FromSlash(leftPart))); err != nil {
		t.Fatal(err)
	}
	gone, other, err = openAt(t, mount, nil).LeftAt(op)
	if err != nil || gone || other {
		t.Errorf("in tmp/ alone: gone %v, other %v, %v", gone, other, err)
	}
	if !holding(mount, leftAt, "episode") || !absent(mount, leftPart) {
		t.Error("in tmp/ alone: the copy is not back at its path")
	}
}

// A disk with no room for the name in tmp/, its folder to make or its entry, leaves the copy at its path: nothing
// moved, and the error is neither ErrGone nor a disk lost.
func TestACopyLeftStaysWhereTmpHasNoRoomForItsName(t *testing.T) {
	for _, call := range []string{"mkdir", "plainrename"} {
		mount := newMount(t)
		put(t, mount, leftAt, "episode")
		row := rowAt(t, mount, "Series/e01")
		err := openAt(t, mount, func(c, _ string) error {
			if c == call {
				return syscall.ENOSPC
			}
			return nil
		}).RemoveLeft(leftOp(row), row, nil)
		if err == nil || errors.Is(err, ErrGone) || errors.Is(err, ErrDiskLost) {
			t.Errorf("%s with no room: %v", call, err)
		}
		if !holding(mount, leftAt, "episode") || !absent(mount, leftPart) {
			t.Errorf("%s with no room: the copy is not at its path", call)
		}
	}
}

// The look that allows the removal is made again right before the copy's name in tmp/ goes, the one call that cannot
// be taken back: no longer wanted gone, the copy goes back to its path, ErrLeftKept, and nothing stays in tmp/.
func TestACopyLeftNoLongerWantedGoesBackToItsPath(t *testing.T) {
	mount := newMount(t)
	put(t, mount, leftAt, "episode")
	row := rowAt(t, mount, "Series/e01")
	var calls []string
	err := openAt(t, mount, func(call, at string) error {
		calls = append(calls, call+" "+at)
		return nil
	}).RemoveLeft(leftOp(row), row, func() bool {
		calls = append(calls, "wanted")
		return false
	})
	if !errors.Is(err, ErrLeftKept) {
		t.Errorf("the removal gave %v, want ErrLeftKept", err)
	}
	if !holding(mount, leftAt, "episode") || !absent(mount, leftPart) {
		t.Error("the copy is not back at its path alone")
	}
	taken, asked := slices.Index(calls, "plainrename 6.part"), slices.Index(calls, "wanted")
	if taken < 0 || asked < taken || slices.Contains(calls, "unlink e01") || slices.Index(calls, "unlink 6.part") > 0 && slices.Index(calls, "unlink 6.part") < asked {
		t.Errorf("the calls: %v; want the look once the name is in tmp/, and no name removed before it", calls)
	}
	// Wanted still, it goes, the look made once, between the rename and the unlink in tmp/.
	calls = nil
	err = openAt(t, mount, func(call, at string) error {
		calls = append(calls, call+" "+at)
		return nil
	}).RemoveLeft(leftOp(row), rowAt(t, mount, "Series/e01"), func() bool {
		calls = append(calls, "wanted")
		return true
	})
	if err != nil || !absent(mount, leftAt) || !absent(mount, leftPart) {
		t.Errorf("wanted: %v, or the copy is still there", err)
	}
	taken, asked = slices.Index(calls, "plainrename 6.part"), slices.Index(calls, "wanted")
	if gone := slices.Index(calls, "unlink 6.part"); taken < 0 || asked < taken || gone < asked {
		t.Errorf("the calls: %v; want the rename, the look, then the unlink in tmp/", calls)
	}
}

// What tmp/ already holds at the operation's name is no file of that operation: the copy stays at its path, nothing
// moves, and what is there stays as it is.
func TestACopyLeftStaysWhenItsOperationsNameInTmpIsTaken(t *testing.T) {
	mount := newMount(t)
	put(t, mount, leftAt, "episode")
	put(t, mount, leftPart, "of another time")
	row := rowAt(t, mount, "Series/e01")
	err := openAt(t, mount, nil).RemoveLeft(leftOp(row), row, nil)
	if !errors.Is(err, ErrPathTaken) || errors.Is(err, ErrGone) || errors.Is(err, ErrWaitsInTmp) {
		t.Errorf("the removal gave %v, want ErrPathTaken alone", err)
	}
	if !holding(mount, leftAt, "episode") || !holding(mount, leftPart, "of another time") {
		t.Error("a file moved")
	}
}

// EnsureTmp makes <workdir>/tmp/, closed to other accounts, on a disk that lacks it, changes nothing on one that has
// it, and says what a disk with no room for a folder answers.
func TestEnsureTmpMakesTheFolderOnce(t *testing.T) {
	mount := newMount(t)
	var made []string
	d := openAt(t, mount, func(call, at string) error {
		if call == "mkdir" {
			made = append(made, at)
		}
		return nil
	})
	if err := d.EnsureTmp(); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(mount, "Atoll", "tmp"))
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Fatalf("tmp/: %v, %v", st, err)
	}
	first := len(made)
	if err := d.EnsureTmp(); err != nil || len(made) != first {
		t.Errorf("a second time: %v, folders made %v", err, made)
	}
	full := newMount(t)
	err = openAt(t, full, func(call, _ string) error {
		if call == "mkdir" {
			return syscall.ENOSPC
		}
		return nil
	}).EnsureTmp()
	if err == nil || !absent(full, "Atoll/tmp") {
		t.Errorf("a disk with no room for a folder: %v", err)
	}
}
