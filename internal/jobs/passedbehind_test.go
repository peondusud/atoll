package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// Flaw 51 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-06, "passed-behind": the
// code's test of a trace TLC gave on 2026-12-05 while observation 1's remedy was checked (FlawChainMissedSplit).
// Other/D holds a file on t1 and t2; the view renames it to Other/F on both, then to Other/E, made on t1, t2 failing
// it. t2's copy at Other/F, a name the chain passed, moved through the view too (viewMoved): it follows behind its
// file, which goes to Other/E, where the view presents it, and flaw 23's rename takes t2's folder on to Other/E, the
// copy with it. Before, it read as a user's move, no rename of the view putting it there at the chain's end, and the
// solver listed both targets, the view's Other/E and Other/F (solver.wanted): the file split in two, Other/E/e1.mkv
// t1's copy alone, and Other/F/e1.mkv t2's, and flaw 23's rename, which would have carried t2's copy onto the other
// file's path, went at each pass (landsBadly). Nothing was lost.
func TestACopyAtANameTheViewsChainPassedFollowsBehindItsFile(t *testing.T) {
	b := missedLater(t)
	b.passes(8)
	b.heldOnceAt("Other/E", "Other/D", "Other/F")
}

// Flaw 51's other form, closed by the same remedy (FlawChainBackSplit): Other/D holds a file on t1 and t2; the view
// renames it to Other/E, then to Other/F, on both; a user then renames t2's folder directly from Other/F back to
// Other/E, a name the chain passed. The journal records which disks a rename of the view reached, not which renames of
// a chain each disk made: nothing tells it from t2 having missed the rename to Other/F, above, and it is put back so,
// the file once at Other/F, where the view presents it, t2's folder taken there; only the user's rename is lost, no
// data (the maintainer, 2026-12-06: telling the two apart would need a new column, which he did not choose). Before,
// the file split in two, t2's copy at Other/E/e1.mkv a file of its own.
func TestAUserRenameBackToANameTheViewsChainPassedIsPutBackWithIt(t *testing.T) {
	b := pastPool(t, [2]string{"Other/D", "Other/E"}, [2]string{"Other/E", "Other/F"})
	b.rename("t2", "Other/F", "Other/E")
	b.passes(8)
	b.heldOnceAt("Other/F", "Other/D", "Other/E")
}

// A name passed is read only along renames of the view done when the pass began (TLC, ViewNamesSettled,
// FlawViewFileTakenInEarly, 2026-12-06, once flaw 51's remedy was built; the safest reading, to confirm): Shows/D/x.mkv
// on t1 and t2; the view renames Shows/D to Shows/E on both, then Shows/E to Shows/F, journaled of t1, and stops
// before it renames anything; t1 is away. t2's copy at Shows/E/x.mkv is where the renames done put it, the rename
// planned none of its: the file goes there, and the view, once it resolves the rename undone, presents it there too.
// Before, read as at a name the chain passed, the file went to Shows/F/x.mkv, where the view presented it while the
// rename was planned and no disk held it; the passes then moved both copies there, and the view's first rename, which
// presents the file at Shows/E/x.mkv, was never taken in.
func TestACopyAtANameOnlyARenameOfTheViewPlannedPassesStaysWhereTheDoneOnesPutIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t1"]] = func(string, string) error {
		if b.text("SELECT CAST(count(*) AS TEXT) FROM view_ops") == "2" {
			panic(errStopped) //nolint:forbidigo // what stands for kill -9
		}
		return nil
	}
	b.stopped(func() { _ = w.Rename(t.Context(), "Shows/E", "Shows/F", false, viewer) })
	b.fail[b.dirs["t1"]] = nil
	if open := b.openViewOps(); len(open) != 2 || open[1].State != catalog.OpPlanned || open[1].Disk != "t1" {
		t.Fatalf("the second rename is not left planned of t1: %+v", open)
	}
	b.gone[b.dirs["t1"]] = true
	for pass := range 3 {
		b.passes(1)
		if got := b.filesOf(); got != "Shows/D/x.mkv" && got != "Shows/E/x.mkv" {
			t.Fatalf("after pass %d, t1 away, the catalog holds %s", pass+1, got)
		}
	}
	b.gone[b.dirs["t1"]] = false
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(6)
	if got := b.filesOf(); got != "Shows/E/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/E/x.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/x.mkv") {
			t.Errorf("%s does not hold Shows/E/x.mkv: %s", id, b.tree(id, "media", 2))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}
