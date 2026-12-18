package jobs

import (
	"slices"
	"testing"
)

// A deletion decided while two of its file's copies were away no longer stands once a user acted on the file again: a
// copy on a disk back found moved by the pass is a user's act on it, and the job of the other disk back is canceled, its
// copy kept, in a dry run as in a real pass, under propagate as under restore (specs.md §15.12). A dry run, which
// decides the move at once, lists no job of the file.
func TestADeletionWaitingNoLongerStandsOnceAnotherCopyMoved(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, apply := range []bool{false, true} {
			b := threeDisks(t)
			b.gone[b.dirs["t2"]] = true
			b.gone[b.dirs["t3"]] = true
			b.remove("t1", "a")
			if out := b.settle(); !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "deleted"}}) {
				t.Fatalf("%+v", out)
			}
			b.reconfigure("[deletes]\ndirect = \"" + direct + "\"\n")
			delete(b.gone, b.dirs["t2"])
			delete(b.gone, b.dirs["t3"])
			b.rename("t3", "a", "c")
			out := b.dryPass()
			if apply {
				out = b.pass()
			}
			// A dry run, whose clocks all count as due, decides the move at once, which takes the job off the file; a real
			// pass, the move's clock just started, cancels it.
			got := trashesOf(out)
			if slices.ContainsFunc(got, func(o Operation) bool { return o.Outcome != OutcomeCanceled }) ||
				apply && !slices.Contains(got, Operation{Disk: "t2", Kind: KindTrash, Path: "a", Reason: reasonDeleted, Outcome: OutcomeCanceled}) {
				t.Errorf("%s, applied %v: %+v, want the deletion's job on t2 canceled", direct, apply, got)
			}
			if got := b.read("t2", "a"); got != "x" {
				t.Errorf("%s, applied %v: t2 holds %q, want its copy kept", direct, apply, got)
			}
		}
	}
}
