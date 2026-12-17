//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 102 (conformance/models/README.md): the view removes a folder it presents empty, on a disk it holds a handle on,
// where a user moved a file directly since that disk's last walk. The disk refuses it, not empty, and the removal,
// which keyed that folder, leaves it there for a pass; it never empties, the removal is never taken in, and the view
// hides the folder and the user's file for good.
func TestFlaw102AFolderAUserFilledDirectlyIsHiddenForGoodOnceTheViewRemovesIt(t *testing.T) {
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
		t.Logf("the view refuses the removal: %v", err)
	}
	b.now += 60_000_000_000
	b.passes(4)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("%d operations of the view are never taken in", len(open))
	}
	if got := b.presented("Shows/B/x.mkv"); got == "" {
		t.Error("the view hides the user's file Shows/B/x.mkv")
	}
}
