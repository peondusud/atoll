package jobs

import "testing"

// The view removes Shows/A, then renames Shows/B to Shows/A, both done on t1 alone, as it holds no handle on t2, which
// is away: the removal keys t2's empty Shows/A and leaves it there. Back, t2 is walked, the passes ten minutes apart, its
// copy's clock due. Flaw 23's rename on the spot, Shows/B to Shows/A on t2, takes that left folder away first, as a
// folder's job does, and goes as one operation; nothing of Shows/B stays on t2 (specs.md §15.12, §21.2;
// conformance/models/README.md, observation 23, the maintainer's choice of 2026-12-17, "left-first" for these renames
// too: before, the rename was not made while that folder held the name, the copy followed one by one into it, and t2
// kept Shows/B, empty, which the view presented, though the user had renamed it away through the view).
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
