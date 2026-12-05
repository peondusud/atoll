package jobs

import "testing"

// Flaw 43 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-05, journaled-since
// (readViewLater, touchedSince; specs.md §21.2): a file renamed through the view and back while two passes run, inside
// a folder the view renamed. Shows/D/x.mkv on t1 and t2; the view renames Shows/D to Shows/E; during a walk of the next
// pass, it renames Shows/E/x.mkv to Shows/E/y.mkv, and during a walk of the pass after, back. That pass read the view's
// operations when it began, the second rename's but not its rename back, which it reads again before it decides: the
// file, at a name of the rename back, waits for the next pass, which reads it, and stays whole at Shows/E/x.mkv, every
// rename taken in. Before, one copy, found at Shows/E/x.mkv, was a user's move to it, as the view's renames the pass read
// lead elsewhere on its disk, and the other the view's, its file going to Shows/E/y.mkv: two files, one copy each, and
// the rename back never taken in. The fourth order, the first rename during t1's walk and the second during t2's, ended
// as it should.
//
// The copies' times are set: the same, as the test wrote them in one tick of the clock most runs; and in one case 4 ms
// apart, as the test wrote them across a tick in one run out of thirty, a copy of one version in sync with another
// time, as one on NTFS holds a time to 100 ns. The view renames the file on t2, and the catalog presents t1's copy, the
// original: the take-in compares what the catalog holds of t2's copy with what a look finds there, not t1's time
// (view.TakenIn, specs.md §21.2). Before, it compared t1's time first, and the two renames were never taken in.
func TestAFileRenamedThroughTheViewAndBackDuringTwoPassesInsideARenamedFolderStaysWhole(t *testing.T) {
	for _, tc := range []struct {
		name, first, back string
		apart             int64
	}{
		{"during t1's walk, then t1's", "t1", "t1", 0},
		{"during t2's walk, then t1's", "t2", "t1", 0},
		{"during t2's walk, then t2's", "t2", "t2", 0},
		{"during t2's walk, then t2's, its copies 4 ms apart", "t2", "t2", 4_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/x.mkv", "the episode")
			}
			b.touch("t2", "Shows/D/x.mkv", b.mtimeOf("t1", "Shows/D/x.mkv")+tc.apart)
			b.scan(true)
			b.now += 60_000_000_000
			if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
				t.Fatal(err)
			}
			during := func(disk, from, to string) {
				t.Helper()
				done := false
				b.walkFail[b.dirs[disk]] = func(string, string) error {
					if !done {
						done = true
						if err := b.viewOf().Rename(t.Context(), from, to, false, viewer); err != nil {
							t.Errorf("%s to %s: %v", from, to, err)
						}
					}
					return nil
				}
				b.passes(1)
				b.walkFail[b.dirs[disk]] = nil
				if !done {
					t.Fatalf("no walk of %s", disk)
				}
			}
			during(tc.first, "Shows/E/x.mkv", "Shows/E/y.mkv")
			during(tc.back, "Shows/E/y.mkv", "Shows/E/x.mkv")
			b.passes(8)
			for _, id := range []string{"t1", "t2"} {
				if !b.exists(id, "media/Shows/E/x.mkv") || b.exists(id, "media/Shows/E/y.mkv") {
					t.Errorf("%s does not hold the file at Shows/E/x.mkv alone: %s", id, b.tree(id, "media", 1))
				}
			}
			if got := b.filesOf(); got != "Shows/E/x.mkv" {
				t.Errorf("the catalog holds %s", got)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}
