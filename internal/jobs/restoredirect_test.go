package jobs

import (
	"slices"
	"testing"
)

// A deletion decided with deletes.direct = "propagate", whose trash jobs wait as their disks are away, no longer stands
// once deletes.direct is "restore": the first disk back cancels its job, every job of the file with it, the one of the
// disk still away included, and its copy stays, in a dry run as in a real pass, whatever other file the pool holds
// (specs.md §15.5, §15.12). Another file renamed meanwhile changes none of that: it overwrote nothing.
func TestADeletionWaitingNoLongerStandsUnderRestore(t *testing.T) {
	for _, apply := range []bool{false, true} {
		b := threeDisks(t)
		for _, id := range []string{"t1", "t2", "t3"} {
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
		// Another file renamed meanwhile, which this pass finds moved: it overwrote nothing.
		b.rename("t1", "b", "c")
		out := b.dryPass()
		if apply {
			out = b.pass()
		}
		want := []Operation{{Disk: "t2", Kind: KindTrash, Path: "a", Reason: reasonDeleted, Outcome: OutcomeCanceled}}
		if got := trashesOf(out); !slices.Equal(got, want) {
			t.Errorf("applied %v: %+v, want %+v", apply, got, want)
		}
		if got := b.read("t2", "a"); got != "x" {
			t.Errorf("applied %v: t2 holds %q, want its copy kept", apply, got)
		}
		if !apply {
			continue
		}
		if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND reason = '" + reasonDeleted + "'"); got != 0 {
			t.Errorf("%d trash jobs of the deletion left", got)
		}
	}
}
