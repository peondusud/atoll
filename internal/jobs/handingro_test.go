package jobs

import (
	"slices"
	"testing"
)

// A deletion decided with deletes.direct = "propagate", whose trash jobs wait as their disks are away, no longer stands
// once deletes.direct is "restore", though the file's copy on a disk back, read-only, was moved meanwhile onto a name
// another file holds while the disk could not be written: that file has no copy there, and gives way (flaw 99), so the
// copy moved joins it once what is left on t3 is gone, the file decided deleted meanwhile, and the deletion's job on
// t2, the copy kept, is canceled, in a dry run as in a real pass (specs.md §15.5, §15.12, Rivals). Before flaw 99's
// remedy, the move waited for that name, path-taken, for good.
func TestADeletionWaitingNoLongerStandsUnderRestorePastAMoveOntoATakenName(t *testing.T) {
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
		b.reconfigure("[deletes]\ndirect = \"restore\"\n")
		delete(b.gone, b.dirs["t2"])
		b.ro[b.dirs["t2"]] = true
		b.rename("t2", "a", "b")
		// A first pass, t2 not writable, starts the clock of the copy moved, and runs no job there.
		b.pass()
		b.now += settleNS + 60_000_000_000
		delete(b.ro, b.dirs["t2"])
		out := b.dryPass()
		if apply {
			out = b.pass()
		}
		if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "deleted"}}) {
			t.Errorf("applied %v: decisions %+v, want what is left of the file going first", apply, out.Decisions)
		}
		want := Operation{Disk: "t2", Kind: KindTrash, Path: "a", Reason: reasonDeleted, Outcome: OutcomeCanceled}
		if got := trashesOf(out); !slices.Contains(got, want) {
			t.Errorf("applied %v: %+v, want %+v", apply, got, want)
		}
		if got := b.read("t2", "b"); got != "x" {
			t.Errorf("applied %v: t2 holds %q at b, want the copy moved kept", apply, got)
		}
		// Only the job of the copy kept goes: t3's, for what is left there, stands while t3 is away.
		if n := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND dst_disk = 't3' AND state = 'queued'"); n != 1 {
			t.Errorf("applied %v: %d trash jobs queued for t3, want the one of what is left there", apply, n)
		}
	}
}
