//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 101 (conformance/models/README.md): the view removes the empty folder Shows/D, which t1 and t2 hold. Before a
// pass takes that removal in, a user makes a folder at Shows/D directly on t1, with a file in it, or renames Shows/E,
// which holds x.mkv, to Shows/D there. The catalog then presents a folder at Shows/D, the user's, where the removal
// says there is none: the removal is never taken in, and the view presents nothing at Shows/D, the user's file below it
// hidden from the view for good. With the rename, t2's folder job is held by the removal still open: t2's copy follows
// one by one, and Shows/E stays on t2, empty, presented by the view.
func TestFlaw101AFolderMadeDirectlyAtANameTheViewRemovedIsHiddenForGood(t *testing.T) {
	for _, how := range []string{"made", "renamed onto"} {
		t.Run(how, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/E/x.mkv", "the episode")
				b.mkdir(id, "Shows/D")
			}
			b.scan(true)
			b.now += 60_000_000_000
			w, _ := b.viewAndHandles()
			if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
				t.Fatal(err)
			}
			file := "Shows/D/x.mkv"
			if how == "made" {
				b.mkdir("t1", "Shows/D")
				b.write("t1", "Shows/D/y.mkv", "new")
				file = "Shows/D/y.mkv"
			} else {
				b.rename("t1", "Shows/E", "Shows/D")
			}
			for range 6 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if got := b.presented(file); got == "" {
				t.Errorf("the view presents nothing at %s, which the catalog holds: %s", file, b.filesOf())
			}
			if got := b.presented("Shows/E"); how != "made" && got != "" {
				t.Errorf("the view presents Shows/E, from %s", got)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}
