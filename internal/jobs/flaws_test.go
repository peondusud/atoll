//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Observation 23 of conformance/models/README.md: the view removes Shows/A, then renames Shows/B to Shows/A, both done
// on t1 alone, as it holds no handle on t2, which is away. The removal keys t2's empty Shows/A and leaves it there.
// Back, t2 is walked; its copy's clock is due. Flaw 23's rename on the spot, Shows/B to Shows/A on t2, finds its new
// name taken by that left folder and is not made (backRenamesOn); the copy follows one by one into it, and t2's
// Shows/B stays, empty, which the view presents, though the user renamed it away through the view. With "left-first"
// read for flaw 23's renames too, the left folder goes first and the rename goes as one operation.
func TestALeftFolderAtTheNewNameOfARenameADiskMissedGoesBeforeTheRenameOnTheSpot(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.mkdir(id, "Shows/A")
		b.write(id, "Shows/B/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, handles := b.viewAndHandles()
	handles.Drop("t2")
	b.gone[b.dirs["t2"]] = true
	if err := w.Rmdir(t.Context(), "Shows/A", viewer); err != nil {
		t.Fatal(err)
	}
	if err := w.Rename(t.Context(), "Shows/B", "Shows/A", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.pass()
	delete(b.gone, b.dirs["t2"])
	for range 4 {
		b.now += 600_000_000_000
		b.pass()
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
	if !b.exists("t2", "media/Shows/A/x.mkv") {
		t.Error("t2 does not hold Shows/A/x.mkv")
	}
	if b.exists("t2", "media/Shows/B") {
		t.Error("t2 holds Shows/B, empty, which the user renamed away through the view")
	}
	if got := b.presented("Shows/B"); got != "" {
		t.Errorf("the view presents Shows/B from %s", got)
	}
}
