package jobs

import (
	"slices"
	"testing"
)

// A deletion decided while two of its file's copies were away no longer stands once a user moved one of them, on a disk
// back, onto another file, whose copy there it overwrote: the move waits for that name, and the deletion's job on the
// other disk back is canceled, its copy kept, in a dry run as in a real pass, the copy moved a user's act on the file
// (specs.md §15.12).
func TestADeletionWaitingNoLongerStandsPastAMoveOntoAnotherFileOnAnotherDisk(t *testing.T) {
	for _, apply := range []bool{false, true} {
		b := threeDisks(t)
		for _, id := range []string{"t1", "t3"} {
			b.write(id, "b", "another")
		}
		b.scan(true)
		b.gone[b.dirs["t2"]] = true
		b.gone[b.dirs["t3"]] = true
		b.remove("t1", "a")
		if out := b.settle(); !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "deleted"}}) {
			t.Fatalf("%+v", out)
		}
		delete(b.gone, b.dirs["t3"])
		b.ro[b.dirs["t3"]] = true
		b.rename("t3", "a", "b")
		// A first pass, t3 not writable, starts the clock of the copy moved, and runs no job there; t2 is still away.
		b.pass()
		b.now += settleNS + 60_000_000_000
		delete(b.ro, b.dirs["t3"])
		delete(b.gone, b.dirs["t2"])
		out := b.dryPass()
		if apply {
			out = b.pass()
		}
		// The move overwrote b's copy on t3: b, unchanged elsewhere, gives its name up (solver.Decide's handovers, flaw 76).
		if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "path-taken", To: "b"}, {Path: "b", Kind: "deleted"}}) {
			t.Errorf("applied %v: decisions %+v, want the move waiting for b's name, and b deleted", apply, out.Decisions)
		}
		want := Operation{Disk: "t2", Kind: KindTrash, Path: "a", Reason: reasonDeleted, Outcome: OutcomeCanceled}
		if got := trashesOf(out); !slices.Contains(got, want) {
			t.Errorf("applied %v: %+v, want %+v", apply, got, want)
		}
		if got := b.read("t2", "a"); got != "x" {
			t.Errorf("applied %v: t2 holds %q, want its copy kept", apply, got)
		}
	}
}
