package jobs

import "testing"

// The maintainer's remedy of 2026-12-17, "filled-kept" (conformance/models/README.md, flaw 102): Shows/A/x.mkv on t1
// and t2, an empty Shows/B on t1. A user moves x.mkv into Shows/B directly on t1; before a pass walks t1, the view,
// which presents Shows/B empty, removes it. On t1, where it holds a handle, the removal keys that folder, which the disk
// refuses, not empty. Once the passes record the file there, the removal's take-in leaves t1 out, and the view presents
// Shows/B and the user's file again. Before, the folder it keyed never emptied, the removal was never taken in, and the
// view hid the folder and the user's file for good.
func TestAFolderAUserFilledDirectlyIsPresentedAgainOnceTheViewRemovesIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/A/x.mkv", "the episode")
	}
	b.mkdir("t1", "Shows/B")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/A/x.mkv", "Shows/B/x.mkv")
	w, _ := b.viewAndHandles()
	if err := w.Rmdir(t.Context(), "Shows/B", viewer); err != nil {
		t.Fatal(err)
	}
	b.now += 60_000_000_000
	b.passes(4)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view never taken in: %+v", open)
	}
	if got := b.presented("Shows/B/x.mkv"); got == "" {
		t.Errorf("the view hides the user's file Shows/B/x.mkv: %s", b.filesOf())
	}
	if !b.exists("t1", "media/Shows/B/x.mkv") {
		t.Error("the user's file left Shows/B on t1")
	}
}
