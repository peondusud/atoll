//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 83 (conformance/models/README.md): a file renamed through the view and back again, on the disk of the copies
// presented, that disk then failed or taken out before any pass. Carried out from the journal, the copy there comes
// back to its place, which neither rename leaves empty: neither is ever taken in, and their names stay closed to a
// folder's operation of the view for good.
func TestFlaw83AViewRenameThereAndBackOnADiskThenTakenOutSettles(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
			}
			b.scan(true)
			disk := b.presented("Films/a.mkv")
			other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
			if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/c.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			if err := b.viewOf().Rename(t.Context(), "Films/c.mkv", "Films/a.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.takeOut(disk, how)
			for range 4 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if got := b.readMedia(other, "Films/a.mkv"); got != "x" {
				t.Errorf("%s holds at a.mkv %q", other, got)
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/a.mkv" {
				t.Errorf("the catalog holds %s", got)
			}
		})
	}
}
