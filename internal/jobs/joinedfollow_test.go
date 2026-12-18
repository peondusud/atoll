package jobs

import (
	"slices"
	"testing"
)

// A folder renamed on t1, with its copy of d/x moved to e/x, a name a file holds on t3 alone: the copy joins that file,
// in conflict (flaw 99), and what is left of d/x on t2, never hashed, stays a file of its own, which follows the folder
// in that pass and finds e/x taken. A dry run, whose rows still hold the copy that joined, says the same as the pass
// after it (daemon-folder-path-taken-row.json); the pool then settles.
func TestWhatIsLeftOfAFileJoinedElsewhereFollowsItsFolder(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.write("t1", "d/x", "1")
	b.write("t2", "d/x", "1")
	b.write("t2", "d/y", "2")
	b.write("t3", "e/x", "9")
	b.scan(false)
	b.now += 60_000_000_000
	b.rename("t1", "d", "e")
	b.pass()
	b.now += settleNS + 60_000_000_000
	dry := b.dryPass()
	real := b.pass()
	want := []Decision{
		{Path: "d/x", Kind: "renamed", To: "e/x"}, {Path: "e/x", Kind: "conflict"}, {Path: "d/x", Kind: "path-taken", To: "e/x"},
		{Path: "d/y", Kind: "renamed", To: "e/y"},
	}
	if !slices.Equal(real.Decisions, want) {
		t.Errorf("the pass decides %+v, want %+v", real.Decisions, want)
	}
	if !slices.Equal(dry.Decisions, real.Decisions) {
		t.Errorf("the dry run decides %+v, the pass after it %+v", dry.Decisions, real.Decisions)
	}
	b.now += settleNS + 60_000_000_000
	if next := b.pass(); len(next.Decisions) != 0 || len(next.Operations) != 0 {
		t.Errorf("the next pass decides %+v and runs %+v, want a pool settled", next.Decisions, next.Operations)
	}
}
