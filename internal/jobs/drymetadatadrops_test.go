package jobs

import (
	"fmt"
	"testing"
)

// A dry run says what a real pass does of the trash jobs a metadata decision drops: a copy replaced, even by the same
// content, is a change, and a real pass drops every queued trash job of its file in the same transaction
// (catalog.applyMetadata; metadata-drops, flaw 59 of conformance/models/README.md), so that a deletion decided before
// no longer stands and nothing reports it canceled. The dry run listed the deletion's job canceled, as it found the
// deletion no longer standing once its own decision was not recorded (specs.md §15.12: a dry run takes everything as
// due, and says what a real pass would do). Reached by a file made again with the content the user deleted, at the
// path of a file whose deletion waits for a disk away (made-again-replaces, flaw 68), as an import over an old one is.
func TestADryRunDropsTheJobsAMetadataDecisionDrops(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.gone[b.dirs["t2"]] = true
	b.pass()
	b.remove("t1", "a")
	b.settle()
	b.settle()
	if got := jobsOf(b); got != "trash:t2:deleted:queued" {
		t.Fatalf("jobs %s, want the deletion's for t2", got)
	}
	// The same content made again on t1: a change of the file, recorded by the walk, not due yet.
	b.write("t1", "a", "x")
	b.pass()
	if got := copiesOf(b); got != "t1:ok:0 t2:ok:1" {
		t.Fatalf("copies %s, want t1's made again, with no file key yet", got)
	}
	delete(b.gone, b.dirs["t2"])
	b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
	dry := b.dryPass()
	real := b.pass()
	if got, want := fmt.Sprint(dry.Decisions), fmt.Sprint(real.Decisions); got != want {
		t.Errorf("the dry run decides %s, a real pass %s", got, want)
	}
	if got, want := fmt.Sprint(trashesOf(dry)), fmt.Sprint(trashesOf(real)); got != want {
		t.Errorf("the dry run lists the trash jobs %s, a real pass %s", got, want)
	}
	if got := jobsOf(b); got != "" {
		t.Errorf("jobs %s, want none: the deletion's goes with the change", got)
	}
}
