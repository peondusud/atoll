package jobs

import (
	"strconv"
	"testing"
)

// A file renamed through the view and back again, on the disk of the copies presented, that disk then failed or taken out
// before any pass: carried out from the journal, the copy there is back at its place, as that disk's walk would have
// found it, and both renames are taken in (specs.md §21.2; the maintainer's remedy of 2026-12-12, "there and back",
// flaw 83 of conformance/models/README.md: before, neither was ever taken in, their names closed to a folder's
// operation of the view for good). A third rename, there again, leaves the file at the new name.
func TestAViewRenameThereAndBackOnADiskThenTakenOutSettles(t *testing.T) {
	for _, times := range []int{2, 3} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(strconv.Itoa(times)+" renames, "+how, func(t *testing.T) {
				b := newBench(t, "t1", "t2")
				for _, id := range []string{"t1", "t2"} {
					b.write(id, "Films/a.mkv", "x")
				}
				b.scan(true)
				disk := b.presented("Films/a.mkv")
				other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
				names := []string{"Films/a.mkv", "Films/c.mkv"}
				for i := range times {
					if err := b.viewOf().Rename(t.Context(), names[i%2], names[(i+1)%2], false, viewer); err != nil {
						t.Fatal(err)
					}
				}
				want := names[times%2]
				b.takeOut(disk, how)
				for range 4 {
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				if open := b.openViewOps(); len(open) != 0 {
					t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
				}
				if got := b.readMedia(other, want); got != "x" {
					t.Errorf("%s holds at %s %q", other, want, got)
				}
				if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != want {
					t.Errorf("the catalog holds %s", got)
				}
				if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
					t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
				}
			})
		}
	}
}
