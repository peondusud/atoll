package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/names"
)

// The faults, the stops and a user's changes between the steps of a swap through <workdir>/tmp/ on an NTFS disk
// (specs.md §15.12, A cycle, §17.2). In ntfsSwapPool, the copy at a, "the file at a", is the first by place: it goes
// to b. The copy at b, "the file at b, longer", is parked in tmp/ first, as <id>.part of its own rename, then goes to a.
// So the three steps call rename with the new names <id>.part, b, then a.

// isPark says whether a name is the one a copy takes in tmp/ while a swap runs: <op id>.part.
func isPark(name string) bool {
	return strings.HasSuffix(name, ".part")
}

// held gives every text a file holds on the pool's disks, in media/, tmp/ or the trash.
func (b *bench) held() map[string]bool {
	b.t.Helper()
	out := map[string]bool{}
	for _, id := range []string{"t1", "t2"} {
		_ = filepath.WalkDir(b.dirs[id], func(path string, e os.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				if data, err := os.ReadFile(path); err == nil {
					out[string(data)] = true
				}
			}
			return nil
		})
	}
	return out
}

// keptAll checks that each text is on a disk, in media/, tmp/ or a trash.
func (b *bench) keptAll(texts ...string) {
	b.t.Helper()
	held := b.held()
	for _, text := range texts {
		if !held[text] {
			b.t.Errorf("%q is on no disk and in no trash", text)
		}
	}
}

// A pass stopped as kill -9 stops it at each step of a swap through tmp/, and the next pass: its reprise finishes or
// undoes both renames, a copy in tmp/ going to the name it left or to its target, whichever is free, and the swap ends
// made, each copy its inode, nothing left in tmp/ or planned. Without RENAME_NOREPLACE too, where the park is a plain
// rename, the first move goes through tmp/ at its own operation's name, stopped once linked there, once linked at its
// target and once its old name is taken into tmp/, and the second, from tmp/, is a link then an unlink, stopped
// between the two, when both names lead to the copy (specs.md §15.12, §17.1, §17.2).
func TestASwapThroughTmpStoppedAtEachStep(t *testing.T) {
	for _, tc := range []struct {
		point  string
		nth    int
		rename error
	}{
		{"journaled", 1, nil},
		{"swap-parked", 1, nil},
		{"swap-moved", 1, nil},
		{"moved", 1, nil},
		{"target-synced", 1, nil},
		{"source-synced", 1, nil},
		{"swap-parked", 1, syscall.EINVAL},
		{"tmp-linked", 1, syscall.EINVAL},
		{"linked", 1, syscall.EINVAL},
		{"taken", 1, syscall.EINVAL},
		{"swap-moved", 1, syscall.EINVAL},
		{"linked", 2, syscall.EINVAL},
		{"moved", 1, syscall.EINVAL},
	} {
		name := fmt.Sprintf("%s %d", tc.point, tc.nth)
		if tc.rename != nil {
			name += " without RENAME_NOREPLACE"
		}
		t.Run(name, func(t *testing.T) {
			b := ntfsSwapPool(t)
			inodeA, inodeB := b.inodeOf("t2", "a"), b.inodeOf("t2", "b")
			b.fail[b.dirs["t2"]] = func(call, _ string) error {
				if call == "rename" {
					return tc.rename
				}
				return nil
			}
			b.crashAtNth(tc.point, tc.nth)
			b.keptAll(fileAtA, fileAtB)
			out := b.pass()
			b.fail[b.dirs["t2"]] = nil
			if out.Partial {
				t.Errorf("partial after the reprise: %+v", out)
			}
			b.swapped(inodeA, inodeB)
			if next := b.pass(); len(next.Operations)+len(next.Decisions) != 0 {
				t.Errorf("another pass did more: %+v", next)
			}
		})
	}
}

// A swap through tmp/ whose disk fails at a step, with EIO, as a USB disk that drops: the disk is lost there, both
// renames stay planned, and the next pass's reprise finishes or undoes them, the copy parked in tmp/ never left
// there; ENOSPC where the folder of tmp/ is made or the copy moved into it moves nothing, both renames undone at once
// and the swap made by the next pass (specs.md §14.2, §15.12, §17.1, §17.2).
func TestASwapThroughTmpFailingAtAStep(t *testing.T) {
	for _, tc := range []struct {
		name       string
		call       string
		at         func(string) bool
		err        error
		lost       bool
		parkedLeft bool
	}{
		{"its tmp folder made, ENOSPC", "mkdir", func(n string) bool { return n == "tmp" }, syscall.ENOSPC, false, false},
		{"parked, ENOSPC", "rename", isPark, syscall.ENOSPC, false, false},
		{"parked, EIO", "rename", isPark, syscall.EIO, true, false},
		{"its park synced, EIO", "syncentry", isPark, syscall.EIO, true, true},
		{"the first moved, EIO", "rename", func(n string) bool { return n == "b" }, syscall.EIO, true, true},
		{"the first synced, EIO", "syncentry", func(n string) bool { return n == "b" }, syscall.EIO, true, true},
		{"the second moved, EIO", "rename", func(n string) bool { return n == "a" }, syscall.EIO, true, true},
		{"the second synced, EIO", "syncentry", func(n string) bool { return n == "a" }, syscall.EIO, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ntfsSwapPool(t)
			inodeA, inodeB := b.inodeOf("t2", "a"), b.inodeOf("t2", "b")
			failed := false
			b.fail[b.dirs["t2"]] = func(call, name string) error {
				if call == tc.call && tc.at(name) && !failed {
					failed = true
					return tc.err
				}
				return nil
			}
			out := b.pass()
			b.fail[b.dirs["t2"]] = nil
			if !failed {
				t.Fatal("the fault was never met")
			}
			b.keptAll(fileAtA, fileAtB)
			planned := b.count("SELECT count(*) FROM ops WHERE state = 'planned'")
			switch {
			case tc.lost && planned != 2:
				t.Errorf("%d operations planned once the disk is lost, want both renames", planned)
			case tc.lost && !out.Partial:
				t.Errorf("a pass that lost a disk is not partial: %+v", out.Operations)
			case !tc.lost && planned != 0:
				t.Errorf("%d operations planned, want none: nothing moved", planned)
			}
			if got := len(b.tmpNames("t2")) > 0; got != tc.parkedLeft {
				t.Errorf("tmp/ holds %q", b.tmpNames("t2"))
			}
			out = b.pass()
			if out.Partial {
				t.Errorf("partial once the disk is back: %+v", out)
			}
			b.swapped(inodeA, inodeB)
		})
	}
}

// A swap through tmp/ whose disk goes away once a copy is parked, and comes back after a pass that finds it missing:
// that pass decides nothing at the two names and leaves both renames planned, and the next resolves them, the parked
// copy back at its name, then makes the swap (specs.md §15.12, §17.2, invariant 4).
func TestASwapThroughTmpOnADiskLostMidway(t *testing.T) {
	b := ntfsSwapPool(t)
	inodeA, inodeB := b.inodeOf("t2", "a"), b.inodeOf("t2", "b")
	mount := b.dirs["t2"]
	b.at["swap-parked"] = func() {
		b.fail[mount] = func(string, string) error { return syscall.EIO }
	}
	b.pass()
	b.fail[mount] = nil
	if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 2 {
		t.Fatalf("%d operations planned, want both renames", n)
	}
	b.gone[mount] = true
	out := b.pass()
	if !out.Partial {
		t.Error("a pass with a disk missing is not partial")
	}
	if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 2 {
		t.Errorf("%d operations planned while the disk is away, want both renames", n)
	}
	b.gone[mount] = false
	b.keptAll(fileAtA, fileAtB)
	if out := b.pass(); out.Partial {
		t.Errorf("partial once the disk is back: %+v", out)
	}
	b.swapped(inodeA, inodeB)
}

// A file a program saves at b between the look right before the swap and its first step goes to tmp/ in place of the
// copy: the look after finds it, it goes back to b at once, and both renames are undone, with an op-undone event
// each, as an exchange's put back (specs.md §15.12; conformance/models/README.md, flaw 13): the file saved stays at
// the name it was saved at. Stopped once put back, the reprise finds the same.
func TestAFileSavedBeforeASwapThroughTmpStaysAtItsName(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("stopped %v", stop), func(t *testing.T) {
			b := ntfsSwapPool(t)
			saved := false
			b.fail[b.dirs["t2"]] = func(call, name string) error {
				if call == "rename" && isPark(name) && !saved {
					saved = true
					b.saveAtB()
				}
				return nil
			}
			if stop {
				b.crashAt("put-back")
				b.fail[b.dirs["t2"]] = nil
				b.pass()
			} else {
				b.pass()
				b.fail[b.dirs["t2"]] = nil
			}
			if got := b.readMedia("t2", "b"); got != savedAtB {
				t.Errorf("b on t2 holds %q, want the file saved there", got)
			}
			if got := b.readMedia("t2", "a"); got != fileAtA {
				t.Errorf("a on t2 holds %q, want its copy", got)
			}
			if left := b.tmpNames("t2"); len(left) != 0 {
				t.Errorf("t2's tmp/ holds %q", left)
			}
			if n := b.count("SELECT count(*) FROM ops WHERE kind = 'rename' AND disk_id = 't2' AND state = 'undone'"); n != 2 {
				t.Errorf("%d renames undone on t2, want both", n)
			}
			if n := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); n != 2 {
				t.Errorf("%d op-undone events, want one for each rename", n)
			}
			for range 3 {
				b.now += 30_000_000_000
				b.settle()
			}
			b.keptAll(fileAtA, fileAtB, savedAtB)
			if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
				t.Errorf("%d operations left planned after the passes that follow", n)
			}
		})
	}
}

// One swap through tmp/ at a time on a disk: while one waits there, its rename planned as both its names are taken,
// another cycle on that disk waits as path-taken, with nothing journaled; once a name is freed, the reprise puts the
// copy back, and both swaps are made (specs.md §15.12, §17.2).
func TestASwapWaitingInTmpHoldsTheOthersBack(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.config.Disks[1].FS = names.NTFS
	texts := map[string]string{"a": fileAtA, "b": fileAtB, "c": "the file at c", "e": "the file at e, longer"}
	for _, id := range []string{"t1", "t2"} {
		for name, text := range texts {
			b.write(id, name, text)
		}
	}
	b.scan(true)
	for _, pair := range [][2]string{{"a", "b"}, {"c", "e"}} {
		b.rename("t1", pair[0], "t")
		b.rename("t1", pair[1], pair[0])
		b.rename("t1", "t", pair[1])
	}
	b.pass()
	b.now += 30_000_000_000
	made := false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rename" && name == "b" && !made {
			made = true
			b.write("t2", "b", "a new file, on t2")
		}
		return nil
	}
	b.pass()
	b.fail[b.dirs["t2"]] = nil
	journaled := b.count("SELECT count(*) FROM ops")
	dry, err := Run(b.t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := outcomeOf(dry, KindRename, "c"); got != "path-taken" {
		t.Errorf("a dry run lists the rename of c while a swap waits in tmp/ as %q, want path-taken", got)
	}
	out := b.pass()
	if got := outcomeOf(out, KindRename, "c"); got != "path-taken" {
		t.Errorf("the rename of c while a swap waits in tmp/: %q, want path-taken (%+v)", got, out.Operations)
	}
	if n := b.count("SELECT count(*) FROM ops"); n != journaled {
		t.Errorf("%d operations journaled while a swap waits in tmp/", n-journaled)
	}
	b.remove("t2", "b")
	b.pass()
	for name, want := range map[string]string{"a": fileAtB, "b": fileAtA, "c": "the file at e, longer", "e": "the file at c"} {
		if got := b.readMedia("t2", name); got != want {
			t.Errorf("%s on t2 holds %q, want %q", name, got, want)
		}
	}
	if left := b.tmpNames("t2"); len(left) != 0 {
		t.Errorf("t2's tmp/ holds %q", left)
	}
	if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
		t.Errorf("%d operations left planned", n)
	}
}

// A user's change between the steps of a swap through tmp/: what it can put back goes back, both renames undone with
// an op-undone event each, every version kept; the copy parked never stays in tmp/ while a name is free for it
// (specs.md §15.12, A cycle).
func TestAUserBetweenTheStepsOfASwapThroughTmp(t *testing.T) {
	t.Run("a's copy replaced before it moves", func(t *testing.T) {
		b := ntfsSwapPool(t)
		saved := false
		b.fail[b.dirs["t2"]] = func(call, name string) error {
			if call == "rename" && name == "b" && !saved {
				saved = true
				b.write("t2", "a.new", "a file a program saved at a, on t2")
				b.rename("t2", "a.new", "a")
			}
			return nil
		}
		b.pass()
		b.fail[b.dirs["t2"]] = nil
		if got := b.readMedia("t2", "a"); got != "a file a program saved at a, on t2" {
			t.Errorf("a on t2 holds %q, want the file saved there", got)
		}
		if got := b.readMedia("t2", "b"); got != fileAtB {
			t.Errorf("b on t2 holds %q, want its copy back from tmp/", got)
		}
		if left := b.tmpNames("t2"); len(left) != 0 {
			t.Errorf("t2's tmp/ holds %q", left)
		}
		if n := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); n != 2 {
			t.Errorf("%d op-undone events, want one for each rename", n)
		}
		if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
			t.Errorf("%d operations planned", n)
		}
	})
	t.Run("a's copy deleted once the other is parked", func(t *testing.T) {
		b := ntfsSwapPool(t)
		b.at["swap-parked"] = func() { b.remove("t2", "a") }
		b.pass()
		if b.exists("t2", "media/a") {
			t.Error("a is back on t2, which the user deleted")
		}
		if got := b.readMedia("t2", "b"); got != fileAtB {
			t.Errorf("b on t2 holds %q, want its copy back from tmp/", got)
		}
		if left := b.tmpNames("t2"); len(left) != 0 {
			t.Errorf("t2's tmp/ holds %q", left)
		}
		if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
			t.Errorf("%d operations planned", n)
		}
		for range 3 {
			b.now += 30_000_000_000
			b.settle()
		}
		b.keptAll(fileAtA, fileAtB)
	})
	t.Run("a's copy renamed by the user once the other is parked", func(t *testing.T) {
		b := ntfsSwapPool(t)
		b.at["swap-parked"] = func() { b.rename("t2", "a", "c") }
		b.pass()
		if got := b.readMedia("t2", "b"); got != fileAtB {
			t.Errorf("b on t2 holds %q, want its copy back from tmp/", got)
		}
		if got := b.readMedia("t2", "c"); got != fileAtA {
			t.Errorf("c on t2 holds %q, want the copy the user renamed there", got)
		}
		if left := b.tmpNames("t2"); len(left) != 0 {
			t.Errorf("t2's tmp/ holds %q", left)
		}
		if n := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); n != 2 {
			t.Errorf("%d op-undone events, want one for each rename", n)
		}
		for range 3 {
			b.now += 30_000_000_000
			b.settle()
		}
		b.keptAll(fileAtA, fileAtB)
		if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
			t.Errorf("%d operations left planned", n)
		}
	})
	t.Run("a's copy written into by the user once the other is parked", func(t *testing.T) {
		b := ntfsSwapPool(t)
		const edited = "the file at a, and what a user wrote into it on t2"
		b.at["swap-parked"] = func() {
			f, err := os.OpenFile(filepath.Join(b.dirs["t2"], "media", "a"), os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				b.t.Fatal(err)
			}
			if _, err := f.WriteString(edited[len(fileAtA):]); err != nil {
				b.t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				b.t.Fatal(err)
			}
		}
		b.pass()
		// The edit keeps the copy's identity (§15.1): the swap goes on, and the next look reads the edit as one.
		if got := b.readMedia("t2", "b"); got != edited {
			t.Errorf("b on t2 holds %q, want the copy of a as the user wrote it", got)
		}
		if got := b.readMedia("t2", "a"); got != fileAtB {
			t.Errorf("a on t2 holds %q, want the copy of b", got)
		}
		if left := b.tmpNames("t2"); len(left) != 0 {
			t.Errorf("t2's tmp/ holds %q", left)
		}
		for range 3 {
			b.now += 30_000_000_000
			b.settle()
		}
		b.keptAll(fileAtA, fileAtB, edited)
		if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
			t.Errorf("%d operations left planned", n)
		}
	})
	// Both names taken: the copy parked waits in tmp/, its rename planned, until a name is freed, as nothing may
	// replace a user's file or take its name (a limit, specs.md §15.12). Freed, the next reprise puts it there.
	for _, tc := range []struct {
		name, made, freed string
	}{
		{"a file made at b once the other is parked", "b", "b"},
		{"a file made at a once the first moved", "a", "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ntfsSwapPool(t)
			inodeA, inodeB := b.inodeOf("t2", "a"), b.inodeOf("t2", "b")
			made := false
			b.fail[b.dirs["t2"]] = func(call, name string) error {
				if call == "rename" && name == tc.made && !made {
					made = true
					b.write("t2", tc.made, "a new file, on t2")
				}
				return nil
			}
			out := b.pass()
			b.fail[b.dirs["t2"]] = nil
			if !out.Partial {
				t.Error("a swap left planned is not partial")
			}
			if left := b.tmpNames("t2"); len(left) != 1 {
				t.Errorf("t2's tmp/ holds %q, want the copy parked", left)
			}
			if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 1 {
				t.Errorf("%d operations planned, want the parked copy's rename", n)
			}
			b.keptAll(fileAtA, fileAtB, "a new file, on t2")
			if got := b.readMedia("t2", tc.made); got != "a new file, on t2" {
				t.Errorf("%s on t2 holds %q, want the user's new file", tc.made, got)
			}
			// A pass while both names are taken leaves it so.
			b.pass()
			if left := b.tmpNames("t2"); len(left) != 1 {
				t.Errorf("t2's tmp/ holds %q after a pass, want the copy parked", left)
			}
			b.keptAll(fileAtA, fileAtB, "a new file, on t2")
			b.remove("t2", tc.freed)
			out = b.pass()
			if out.Partial {
				t.Errorf("partial once a name is free: %+v", out)
			}
			b.swapped(inodeA, inodeB)
		})
	}
}
