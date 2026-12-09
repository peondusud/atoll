package jobs

import (
	"fmt"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/view/writer"
)

// flaw55Trace runs flaw 55's trace of conformance/models/README.md in the code: Shows/D/x.mkv on t1 and t2. The view
// makes a folder at Shows/E, on t2, and fails to remove it there, t2 lost at its turn; recorded, the passes take both
// in and the catalog records the folder at Shows/E on t2. Then the view renames Shows/D to Shows/E and back, t2
// missing both: they fail there, or, skipped, the view holds no handle on t2, and they skip it, keying nothing there
// (observation 14). Back, t2 holds its folder at Shows/D and the view's own at Shows/E, the rename back's old name.
func flaw55Trace(t *testing.T, recorded, skipped bool) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.realClock()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	time.Sleep(2 * time.Millisecond)
	b.realClock()
	made, handles := b.viewAndHandles()
	handles.Drop("t1")
	if _, err := made.Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	w := b.viewOf()
	if !b.exists("t2", "media/Shows/E") || b.exists("t1", "media/Shows/E") {
		t.Fatal("the view did not make Shows/E on t2 alone")
	}
	if recorded {
		if err := w.Reprise(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.passes(4)
		if open := b.openViewOps(); len(open) != 0 {
			t.Fatalf("the view's folder not taken in: %+v", open)
		}
		w = b.viewOf()
	}
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rmdir" && name == "E" {
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rmdir(t.Context(), "Shows/E", viewer); err == nil {
		t.Fatal("the removal of Shows/E went through on a disk lost")
	}
	b.fail[b.dirs["t2"]] = nil
	renaming := w
	if skipped {
		var handles *writer.Handles
		renaming, handles = b.viewAndHandles()
		handles.Drop("t2")
	} else {
		b.fail[b.dirs["t2"]] = func(call, _ string) error {
			if call == "rename" {
				return syscall.EIO
			}
			return nil
		}
	}
	for _, names := range [][2]string{{"Shows/D", "Shows/E"}, {"Shows/E", "Shows/D"}} {
		if err := renaming.Rename(t.Context(), names[0], names[1], false, viewer); err != nil {
			t.Fatal(err)
		}
	}
	b.fail[b.dirs["t2"]] = nil
	if skipped {
		for _, v := range b.openViewOps() {
			if v.Kind == catalog.ViewRename && v.HolderKeys["t2"] != "" {
				t.Fatalf("a rename keyed t2, which it skipped: %+v", v)
			}
		}
	}
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/E") {
		t.Fatalf("the disks do not hold what the view left: %+v", b.openViewOps())
	}
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(8)
	return b
}

// Flaw 55 in the code, the catalog recording the view's folder at Shows/E on t2 before the renames: the catalog
// presents Shows/D/x.mkv, where both disks hold it, never at Shows/E, and every operation of the view is taken in. The
// pass reads the rename back as undone by that folder, and takes it in as moot with the rename (back-pair): the
// catalog then presents the folder at Shows/E, an empty folder of the view's whose removal failed, and the file at
// Shows/D. Built in the code, flaw 55's remedy "view-made-before" held both renames for good here
// (conformance/models/README.md, 2026-12-08).
func TestAFolderTheViewMadeAtARenameBacksOldNameOnADiskThatMissedBothRenames(t *testing.T) {
	flaw55Ends(t, flaw55Trace(t, true, false))
}

// Observation 11 of conformance/models/README.md: flaw 55's trace with the catalog recording nothing at Shows/E on t2
// before the renames. The view's make of the folder at Shows/E is taken in as moot: the rename back keyed on t2 the
// folder the make made there, which t2 holds there still, having missed both renames (jobs.makeMissed; the maintainer's
// remedy of 2026-12-08, "make-moot"). The passes then end as when the catalog recorded the folder first. Before, the
// make, the rename and the rename back were never taken in: the view, with every operation, presented nothing at
// Shows/E, which the rename back took away, while t2 held there the view's own folder, and the make disagreed there,
// the renames waiting behind it.
func TestARenameAndItsRenameBackADiskMissedBothAreTakenIn(t *testing.T) {
	flaw55Ends(t, flaw55Trace(t, false, false))
}

// Observation 14 of conformance/models/README.md: observation 11's trace, t2 missing both renames as a disk the view
// holds no handle on, which they skip, keying nothing there, rather than one where they fail. The view's make of the
// folder at Shows/E is taken in as moot all the same: the rename back, from its name, keyed nothing on t2, which holds
// there still the folder the make made, a rename t2 missed (jobs.makeMissed; the maintainer's remedy of 2026-12-08,
// "make-moot-unkeyed"). The passes then end as when the catalog recorded the folder first. Before, make-moot asked a
// later rename to have keyed the make's folder on t2, and the make, the rename and the rename back were never taken
// in, as before make-moot. With the catalog recording the folder first, the same ends as flaw 55's.
func TestARenameAndItsRenameBackSkippingTheDiskOfAFolderTheViewMadeAreTakenIn(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		t.Run(fmt.Sprintf("recorded=%t", recorded), func(t *testing.T) {
			flaw55Ends(t, flaw55Trace(t, recorded, true))
		})
	}
}

// flaw55Ends checks what flaw 55's trace leaves: the file where both disks hold it, the view's empty folder at Shows/E,
// which t2 holds, every operation taken in.
func flaw55Ends(t *testing.T, b *bench) {
	t.Helper()
	if got := b.filesOf(); got != "Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/x.mkv", got)
	}
	if n, err := b.viewOf().Tree().Lookup(t.Context(), "Shows/D/x.mkv"); err != nil || n == nil {
		t.Errorf("the view presents nothing at Shows/D/x.mkv (%v)", err)
	}
	if n, err := b.viewOf().Tree().Lookup(t.Context(), "Shows/E"); err != nil || n == nil {
		t.Errorf("the view presents nothing at Shows/E, which t2 holds (%v)", err)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}
