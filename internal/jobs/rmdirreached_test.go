package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// Observation 10 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-06, "rmdir-reached":
// TLC's trace in FlawViewRmdirLostMadePast, in the code. Shows/D/x.mkv on t1 and t2; the view renames Shows/D to
// Shows/E on both, then makes a folder at Shows/D, on t1 (t2 the fuller); the view's removal of that folder fails
// there, the disk lost, and stays planned; the view makes a folder at Shows/D again, on t2 (t1 the fuller now). The
// view's check resolves the removal undone, before a pass, as t1 still holds its folder at Shows/D: both folders are
// the view's own, no user's undoing of the rename, and the passes take the rename in once the catalog holds
// Shows/E/x.mkv, which both disks hold; the first pass walks both disks, or t1 alone. A pass that begins with the
// removal planned reaches flaw 53, open (TestFlawAPassThatBeganWithARemovalPlannedLetsTheRenameBeTakenInBeforeItsFiles,
// behind the build tag flaws). Before, the removal was resolved done, as every folder's removal left planned
// (writer.resolve): t1's folder at Shows/D, which the journal said the view took away, read as a user's undoing of the
// rename on t1, taken in while the catalog still held Shows/D/x.mkv, which neither disk held, and the view presented
// the file there, where it could not be opened, until a walk decided the move. Nothing was lost.
func TestAFolderTheViewMadeWhoseRemovalADiskLostLeftPlannedStaysTheViewsOwn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spare bool
	}{
		{"every disk walked", false},
		{"t2 spared", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rmdirLostMadePast(t, tc.spare, "before")
		})
	}
}

// rmdirLostMadePast drives observation 10's trace: spare, the first pass walks t1 alone; the view's check resolves the
// removal before that pass, during it, before its walk of t1, or after it, as when says, the last two the pass reading
// it planned as it began (flaw 53, open, its test behind the build tag flaws).
func rmdirLostMadePast(t *testing.T, spare bool, when string) {
	t.Helper()
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.spaces = map[string][2]int64{b.dirs["t2"]: {1 << 30, 1 << 28}}
	if _, err := b.viewOf().Mkdir(t.Context(), "Shows/D", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/D") || b.exists("t2", "media/Shows/D") {
		t.Fatal("the view's first folder at Shows/D is not on t1 alone")
	}
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "rmdir" && name == "D" {
			return syscall.EIO
		}
		return nil
	}
	if err := b.viewOf().Rmdir(t.Context(), "Shows/D", viewer); err == nil {
		t.Fatal("the removal of Shows/D went through on a disk lost")
	}
	b.fail[b.dirs["t1"]] = nil
	if open := b.openViewOps(); len(open) != 3 || open[2].Kind != catalog.ViewRmdir || open[2].State != catalog.OpPlanned {
		t.Fatalf("the removal is not left planned: %+v", open)
	}
	b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 30, 1 << 28}}
	if _, err := b.viewOf().Mkdir(t.Context(), "Shows/D", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t2", "media/Shows/D") {
		t.Fatal("the view's second folder at Shows/D is not on t2")
	}
	reprised := false
	reprise := func() {
		reprised = true
		if err := b.viewOf().Reprise(t.Context()); err != nil {
			t.Error(err)
		}
	}
	switch when {
	case "during":
		b.fail[b.dirs["t1"]] = func(call, name string) error {
			if !reprised && call == "opendir" && name == "Shows" {
				reprise()
			}
			return nil
		}
	case "before":
		reprise()
	}
	for pass := range 4 {
		if pass == 0 && spare {
			b.passOn("t1")
			b.now += 31_000_000_000
		} else {
			b.passes(1)
		}
		if pass == 0 {
			b.fail[b.dirs["t1"]] = nil
			if when == "after" {
				reprise()
			}
			if got := b.viewStateOf(3); !reprised || got != catalog.OpUndone {
				t.Errorf("the removal, its folder still on t1, is resolved %s, not undone", got)
			}
		}
		taken := !slices.ContainsFunc(b.openViewOps(), func(v catalog.ViewOp) bool { return v.ID == 1 })
		if got := b.filesOf(); taken && got != "Shows/E/x.mkv" {
			t.Errorf("after pass %d, the rename is taken in while the catalog holds %s", pass+1, got)
		}
	}
	if got := b.filesOf(); got != "Shows/E/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/E/x.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/x.mkv") || !b.exists(id, "media/Shows/D") {
			t.Errorf("%s does not hold Shows/E/x.mkv and the view's folder at Shows/D", id)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// A folder's removal through the view left planned, a disk lost at its turn, is resolved done once its folder is gone
// from the disk its journal names, the first it went to, and undone while that disk still holds it ("rmdir-reached",
// the maintainer, 2026-12-06; specs.md §21.2): Shows/Empty, an empty folder on t1 and t2; its removal fails on one of
// them. A file a user made at its name on t1 since, the folder removed there directly, is no folder: done.
func TestAFolderRemovalLeftPlannedIsDoneOnceItReachedTheDiskItNames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lost  string
		file  bool // a user's file made at the name on t1 since, its folder removed
		state string
		left  []string // the disks that still hold something at Shows/Empty
	}{
		{"t1 lost", "t1", false, catalog.OpUndone, []string{"t1", "t2"}},
		{"t2 lost", "t2", false, catalog.OpDone, []string{"t2"}},
		{"t1 lost, a file there since", "t1", true, catalog.OpDone, []string{"t1", "t2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.mkdir(id, "Shows/Empty")
				b.write(id, "Shows/x.mkv", "the episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			b.fail[b.dirs[tc.lost]] = func(call, name string) error {
				if call == "rmdir" && name == "Empty" {
					return syscall.EIO
				}
				return nil
			}
			if err := b.viewOf().Rmdir(t.Context(), "Shows/Empty", viewer); err == nil {
				t.Fatal("the removal of Shows/Empty went through on a disk lost")
			}
			b.fail[b.dirs[tc.lost]] = nil
			open := b.openViewOps()
			if len(open) != 1 || open[0].Disk != "t1" || open[0].State != catalog.OpPlanned {
				t.Fatalf("the removal is not left planned, of t1: %+v", open)
			}
			if tc.file {
				if err := os.Remove(filepath.Join(b.dirs["t1"], "media", "Shows", "Empty")); err != nil {
					t.Fatal(err)
				}
				b.write("t1", "Shows/Empty", "a user's file")
			}
			if err := b.viewOf().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := b.viewStateOf(open[0].ID); got != tc.state {
				t.Errorf("the removal is resolved %s, not %s", got, tc.state)
			}
			for _, id := range []string{"t1", "t2"} {
				if got := b.exists(id, "media/Shows/Empty"); got != slices.Contains(tc.left, id) {
					t.Errorf("%s holds Shows/Empty: %v", id, got)
				}
			}
		})
	}
}
