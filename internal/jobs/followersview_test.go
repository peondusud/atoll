package jobs

import (
	"slices"
	"testing"
	"time"
)

// Below a folder the view renamed back on one disk alone, a copy of that disk the user changes by hand where the view
// put it decides its own file, on what it did, and holds nothing else back: the folder's other files follow the rename
// back in the first pass that decides it (followers, held; specs.md §15.12, §21.2). The view renames Shows/D to Shows/E
// on both disks, then back on t1 alone, t2 missing it (renamedBackIn); then t1's copy of e2, at Shows/D/e2.mkv, is
// removed, moved out of the folder or moved within it. Taken for one that follows, that copy would carry its file into
// the folder's rename, which would wait for its clock, e1 with it.
func TestACopyChangedByHandWhereTheViewPutItHoldsBackNothingElse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(b *bench)
	}{
		{"removed", func(b *bench) { b.remove("t1", "Shows/D/e2.mkv") }},
		{"moved out", func(b *bench) {
			b.mkdir("t1", "Other")
			b.rename("t1", "Shows/D/e2.mkv", "Other/e2.mkv")
		}},
		{"moved within", func(b *bench) { b.rename("t1", "Shows/D/e2.mkv", "Shows/D/e3.mkv") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			// The change times are the machine's: the clock goes past them, so that a change settles.
			b.now = time.Now().UnixNano()
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
				b.write(id, "Shows/D/e2.mkv", "the next episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			renamedBackIn(t, b)
			tc.change(b)
			b.now += 600_000_000_000
			if got := b.pass().Decisions; !slices.Contains(got, Decision{Path: "Shows/E/e1.mkv", Kind: "renamed", To: "Shows/D/e1.mkv"}) {
				t.Errorf("the first pass decides %+v, not e1's rename back", got)
			}
			for _, id := range []string{"t1", "t2"} {
				if !b.exists(id, "media/Shows/D/e1.mkv") || b.exists(id, "media/Shows/E/e1.mkv") {
					t.Errorf("%s does not hold e1 at Shows/D alone, the name the view gave it back", id)
				}
			}
		})
	}
}
