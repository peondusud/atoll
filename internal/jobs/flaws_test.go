//go:build flaws

package jobs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Flaw 53 of conformance/models/README.md, open: the code's test of a trace TLC gave on 2026-12-06 once observation
// 10's remedy was in (FlawViewWaitedOldName). Shows/D/x.mkv on t1 and t2; the view renames Shows/D to Shows/E on both,
// makes a folder at Shows/D on t1, fails to remove it there, the disk lost, and makes one again on t2. A pass begins
// with the removal planned, and walks Shows/D on t1 as a name that waits (watch.Look.Planned): the folder the rename
// moved, found at Shows/E, gets an entry of its own there, and no move is found. The view's check resolves the removal
// undone, during that pass or after it. The next pass takes the rename in, the folders at Shows/D the view's own on
// both disks (filesBelow, "made-past"), while the catalog still holds Shows/D/x.mkv, which neither disk holds there:
// the view presents the file there, where it cannot be opened, until a walk decides the move, one pass later. Nothing
// is lost. It fails until the maintainer's remedy is in.
func TestFlawAPassThatBeganWithARemovalPlannedLetsTheRenameBeTakenInBeforeItsFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spare bool
		when  string
	}{
		{"resolved during the pass", false, "during"},
		{"resolved during the pass, which spared t2", true, "during"},
		{"resolved after the pass", false, "after"},
		{"resolved after the pass, which spared t2", true, "after"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rmdirLostMadePast(t, tc.spare, tc.when)
		})
	}
}

// Flaw 52 of conformance/models/README.md, open: the code's test of the trace TLC gave (FlawFolderBackThenAgain). D/x
// and D/y on t1 and t2. A user renames D to E on t1, and back once a pass walked it, before it decides: the pass
// decides the files to E, with a job D to E for t2, which is lost at its rename. Back, t2's reprise finds the folder at
// D: the operation undone, the job kept, and kept from running in that pass (Atoll killed once it is journaled again,
// or t2 read-only), as the debounce lets it run before the rename back is decided, where the model decides that at
// once. The pass that decides t1's rename back takes the files to D and ends the job; the user renames D to E on t2
// meanwhile, and Atoll is killed once the files' decisions are committed, before the folders'. With t1 away for the
// next pass, its folder's row is not caught up alone: the pass after decides t2's rename, the files to E, then the
// folders in the order of the disks: t1's row, at E, caught up to D as a rename, which gives t2 a job E to D; t2's own
// rename D to E, which that job takes back, waits (takesBack). The job takes t2's folder back to D, against the user's
// last rename, and a later pass reads that as a user's: x and y back to D on both disks. Nothing is lost. With t2
// first in the order of the disks, its rename is decided first, and t1's row waits for the job that gives t1: E on
// both. It fails until the maintainer's remedy is in.
func TestFlawAFolderRenamedBackThenAgainIsTakenBackByAtoll(t *testing.T) {
	for _, killed := range []bool{true, false} {
		name := "t2 read-only at its reprise"
		if killed {
			name = "Atoll killed at the job of t2's reprise"
		}
		t.Run(name, func(t *testing.T) { folderBackThenAgain(t, killed) })
	}
}

func folderBackThenAgain(t *testing.T, killed bool) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "D/x", "x")
		b.write(id, "D/y", "y")
	}
	b.scan(true)
	mv := func(id, from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(b.dirs[id], "media", from), filepath.Join(b.dirs[id], "media", to)); err != nil {
			t.Fatal(err)
		}
	}
	const minute = 60_000_000_000
	// 1. A user renames D to E on t1; a pass walks it, the clock running.
	mv("t1", "D", "E")
	b.pass()
	b.now += minute
	// 2. The user renames it back on t1 once the walks ran (t2's look at Atoll's folder), before the pass decides: the
	// files to E, and t2's job D to E journaled, t2 lost at its rename.
	back := false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "opendir" && name == "Atoll" && !back {
			back = true
			mv("t1", "E", "D")
		}
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}
	if out := b.pass(); len(out.Decisions) != 2 || out.Decisions[0].To != "E/x" {
		t.Fatalf("the rename to E was not decided: %+v", out.Decisions)
	}
	b.fail[b.dirs["t2"]] = nil
	b.now += minute
	// 3. t2 back: its reprise undoes the operation, and the job is kept from running in that pass.
	if killed {
		b.crashAt("journaled")
	} else {
		b.ro[b.dirs["t2"]] = true
		b.pass()
		delete(b.ro, b.dirs["t2"])
	}
	b.now += minute
	// 4. The pass that decides t1's rename back; the user renames D to E on t2 after its walk, and Atoll is killed
	// once the files' decisions are committed.
	stop := errors.New("stopped")
	b.at["decided"] = func() {
		mv("t2", "D", "E")
		panic(stop) //nolint:forbidigo // what stands for kill -9
	}
	func() {
		defer func() {
			if err, ok := recover().(error); !ok || !errors.Is(err, stop) {
				t.Fatalf("it did not stop once decided: %v", err)
			}
		}()
		_, _ = Run(t.Context(), b.db, b.config, b, true)
	}()
	delete(b.at, "decided")
	if got := b.filesOf(); got != "D/x, D/y" {
		t.Fatalf("the rename back was not decided: %s", got)
	}
	b.now += minute
	// 5. t1 away for one pass, then passes.
	b.gone[b.dirs["t1"]] = true
	b.pass()
	delete(b.gone, b.dirs["t1"])
	b.now += minute
	for range 4 {
		b.pass()
		b.now += minute
	}
	for _, id := range []string{"t1", "t2"} {
		if got, want := fmt.Sprint(b.tree(id, "media", 0)), fmt.Sprintf(`[%s media: E/x = "x 644" %s media: E/y = "y 644"]`, id, id); got != want {
			t.Errorf("%s holds %s, not the name the user gave last, %s", id, got, want)
		}
	}
	if got := b.filesOf(); got != "E/x, E/y" {
		t.Errorf("the files are at %s, not at E", got)
	}
}
