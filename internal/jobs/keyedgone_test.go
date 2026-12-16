package jobs

import "testing"

// The maintainer's remedy of 2026-12-16, "keyed-gone" (conformance/models/README.md, flaw 101): the view removes the
// empty folder Shows/D, which t1 and t2 hold. Before a pass takes that removal in, a user renames a folder of t1 onto
// Shows/D directly there: Shows/E, which holds x.mkv, or Shows/N, made before the removal, into which they write y.mkv.
// The removal is taken in once the folders it keyed are gone, the user's folder another, and the view presents it, and
// the file below it. Before, the catalog presented the user's folder where the removal said there was none: the
// removal was never taken in, and the view hid the user's folder, and every file below it, for good. A folder made
// directly at that name, given the inode of the one removed by a disk that gives no creation time to tell the two
// apart, as this bench's, still reads as the removal's (a limit of the remedy, specs.md §21.2). With Shows/E, t2's copy
// follows one by one, the folder's job held by the removal until the pass that decides the rename takes it in, and
// Shows/E stays on t2, empty, as an old folder does whenever its copies follow one by one (specs.md §15.12).
func TestAFolderRenamedDirectlyOntoANameTheViewRemovedIsPresentedOnceTheRemovalIsTakenIn(t *testing.T) {
	for _, from := range []string{"Shows/E", "Shows/N"} {
		t.Run(from, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/E/x.mkv", "the episode")
				b.mkdir(id, "Shows/D")
			}
			b.mkdir("t1", "Shows/N")
			b.scan(true)
			b.now += 60_000_000_000
			w, _ := b.viewAndHandles()
			if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
				t.Fatal(err)
			}
			file := "Shows/D/x.mkv"
			if from == "Shows/N" {
				b.write("t1", "Shows/N/y.mkv", "new")
				file = "Shows/D/y.mkv"
			}
			b.rename("t1", from, "Shows/D")
			for range 6 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if got := b.presented(file); got == "" {
				t.Errorf("the view presents nothing at %s, which the catalog holds: %s", file, b.filesOf())
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}
