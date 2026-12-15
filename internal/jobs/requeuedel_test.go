package jobs

import (
	"slices"
	"testing"
)

// A dry run, whose clocks all count as due, decides at once a copy of a file whose deletion waits saved again on a disk
// back, of the same content: a metadata change, whose replaced copy drops every queued trash job of the file, as
// catalog.applyMetadata does in a real pass (metadata-drops), the deletion's unreported (specs.md §15.4, §15.12). The
// copy on the other disk back gets its times, and goes to no trash.
func TestADryRunDropsADeletionsJobWithAFileSavedAgainOnADiskBack(t *testing.T) {
	b := threeDisks(t)
	b.gone[b.dirs["t2"]] = true
	b.gone[b.dirs["t3"]] = true
	b.remove("t1", "a")
	if out := b.settle(); !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "deleted"}}) {
		t.Fatalf("%+v", out)
	}
	delete(b.gone, b.dirs["t2"])
	delete(b.gone, b.dirs["t3"])
	b.write("t3", "a.new", "x")
	b.rename("t3", "a.new", "a")
	out := b.dryPass()
	if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "metadata"}}) {
		t.Errorf("decisions %+v, want a's metadata", out.Decisions)
	}
	if got := trashesOf(out); len(got) != 0 {
		t.Errorf("trashes listed: %+v, want none", got)
	}
}
