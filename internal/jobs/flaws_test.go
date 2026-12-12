//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 82 (conformance/models/README.md): a file replaced, through the view or directly, by a rename onto its name on a
// disk that stays, while its other disk is lost; that disk then failed, or taken out of the pool. The file replaced
// keeps its row for good, its copy on the disk failed waiting for a trash job that ends disk-unavailable at each pass:
// the file renamed waits for a name the catalog says is taken, and the view's replacement stays open.
func TestFlaw82AFileReplacedWhileItsOtherDiskIsLostThenTakenOutSettles(t *testing.T) {
	for _, by := range []string{"the view, lost first", "the view, lost after a pass", "a user on the disk"} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(by+", "+how, func(t *testing.T) {
				b := newBench(t, "t1", "t2")
				for _, id := range []string{"t1", "t2"} {
					b.write(id, "Films/a.mkv", "x")
					b.write(id, "Films/b.mkv", "the other film")
				}
				b.scan(true)
				stays, other := "t1", "t2"
				switch by {
				case "the view, lost first":
					b.gone[b.dirs[other]] = true
					if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
						t.Fatal(err)
					}
				case "the view, lost after a pass":
					stays = b.presented("Films/a.mkv")
					other = map[string]string{"t1": "t2", "t2": "t1"}[stays]
					if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
						t.Fatal(err)
					}
					b.gone[b.dirs[other]] = true
					b.settle()
					b.now += settleNS + 60_000_000_000
				case "a user on the disk":
					b.gone[b.dirs[other]] = true
					b.rename(stays, "Films/b.mkv", "Films/a.mkv")
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				b.takeOut(other, "failed")
				if how == "retired" {
					b.takeOut(other, "retired")
				}
				for range 4 {
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				if open := b.openViewOps(); len(open) != 0 {
					t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
				}
				if got := b.readMedia(stays, "Films/a.mkv"); got != "the other film" {
					t.Errorf("%s holds at a.mkv %q", stays, got)
				}
				if got := b.readMedia(stays, "Films/b.mkv"); got != "absent" {
					t.Errorf("%s still holds b.mkv: %q", stays, got)
				}
				if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/a.mkv" {
					t.Errorf("the catalog holds %s", got)
				}
				if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
					t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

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
