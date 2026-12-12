//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 79 (conformance/models/README.md): a replacement through the view onto a name it presents from another disk
// than its source's (the maintainer's decision 8 of 2026-12-09), its copy replaced sent to the trash of that other
// disk, which is then failed, or taken out of the pool, before any pass. jobs.carriedOut reads the view's operations
// done on the copy's disk, the rename's, and never the trash's: the copy of the file replaced on that disk reads
// unknown, which holds nothing back and decides nothing, the file renamed waits for a name the catalog says is taken
// (path-taken) at every pass, and the operation stays open for good. Nothing is lost.
func TestFlaw79AViewReplacementAcrossDisksWhoseTrashDiskIsThenTakenOutSettles(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := acrossPool(t, "propagate", "t1", []string{"t2"})
			if got := b.presented("Films/b.mkv"); got != "t2" {
				t.Fatalf("b.mkv presented from %q", got)
			}
			if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.takeOut("t2", how)
			for range 4 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if got := b.readMedia("t1", "Films/b.mkv"); got != "the film at a" {
				t.Errorf("t1 holds at b.mkv %q", got)
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/b.mkv" {
				t.Errorf("the catalog holds %s", got)
			}
			if got := b.text("SELECT group_concat(state, ' ') FROM files"); got != "ok" {
				t.Errorf("the file's states: %s", got)
			}
			if got := b.presented("Films/b.mkv"); got != "t1" {
				t.Errorf("the view presents b.mkv from %q, want t1", got)
			}
			if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
		})
	}
}
