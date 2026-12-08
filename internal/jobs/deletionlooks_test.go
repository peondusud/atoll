package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// Flaw 60 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-08, deletion-looks: the model
// Attribution's trace (FlawAttrSplitDeletion) in the code. Through mergerfs, an atomic save on t1 replaces the file
// there, and mergerfs removes t2's copy. t2's group ripens first: its copy found gone, its clock comes due while t1's
// group has not ripened. Before, the pass spared t1 and read its copy as its row says, there, and a peer
// (solver.isDeletion): a deletion was decided, a replacement read as a deletion (invariant 10), which the guard
// counted, and whose trash job only its identity check dropped. Now the pass looks at t1's name before it decides: the
// copy replaced makes the file a change, the new content replicated to t2.
func TestAReplacementSplitAcrossPassesIsNeverDecidedADeletion(t *testing.T) {
	b := pool(t)
	b.passLater()
	b.write("t1", "a.tmp", "y")
	b.rename("t1", "a.tmp", "a")
	b.remove("t2", "a")
	b.passNames("t2", watch.Named{Path: "a", Deleted: true})
	b.now += 30_000_000_000
	out := b.passOn()
	if slices.Contains(out.Decisions, Decision{Path: "a", Kind: "deleted"}) || slices.ContainsFunc(out.Operations, func(o Operation) bool { return o.Kind == "trash" }) {
		t.Fatalf("a replacement decided a deletion: %+v, %+v", out.Decisions, out.Operations)
	}
	if n := b.count("SELECT count(*) FROM events WHERE kind IN ('trash', 'deleted', 'guard')"); n != 0 {
		t.Errorf("%d events of a deletion", n)
	}
	b.now = b.ctimeOf("t1", "a") + settleNS
	b.settle()
	if b.read("t1", "a") != "y" || b.read("t2", "a") != "y" {
		t.Errorf("the new content: t1 %q, t2 %q", b.read("t1", "a"), b.read("t2", "a"))
	}
}

// A disk the pass spares, one copy of a file on it, the other copy gone on another disk, its clock not run out: the pass
// looks at nothing of the disk it spares, as no deletion can be decided yet.
func TestADeletionNotDueLooksAtNoDiskItSpares(t *testing.T) {
	b := pool(t)
	b.passLater()
	b.remove("t2", "a")
	b.passNames("t2", watch.Named{Path: "a", Deleted: true})
	out := b.passOn()
	if i := slices.IndexFunc(out.Disks, func(d DiskLine) bool { return d.ID == "t1" }); i < 0 || !out.Disks[i].Spared {
		t.Errorf("t1 not spared: %+v", out.Disks)
	}
	b.now += 30_000_000_000
	out = b.passOn()
	if i := slices.IndexFunc(out.Disks, func(d DiskLine) bool { return d.ID == "t1" }); i < 0 || out.Disks[i].Spared || !out.Disks[i].Partial {
		t.Errorf("t1 not looked at by name once the clock ran out: %+v", out.Disks)
	}
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "deleted"}) {
		t.Errorf("the deletion: %+v", out.Decisions)
	}
}
