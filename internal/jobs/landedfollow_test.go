package jobs

import (
	"slices"
	"testing"
)

// a/x on t2 alone renamed to e/x there, and the folder d renamed to e on t1, d/x below it, no file hashed: the two
// copies at e/x are rivals and join one file there, in conflict, on a page (flaw 98); what is left of d/x on t2, not
// known to hold the version that moved, a file of its own, follows its folder after the pages and finds e/x taken. A dry
// run says the same as the pass after it, as it takes a name it gave on a page as taken when a follower wants it
// (landed; flaw 100: its rows do not say so).
func TestADryRunTakesANameItGaveOnAPageAsTakenForAFollower(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "a/x", "the file a")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "d/x", "the file d")
		b.write(id, "d/y", "the file y")
	}
	b.scan(false)
	b.now += 60_000_000_000
	b.rename("t2", "a/x", "e/x")
	b.rename("t1", "d", "e")
	b.pass()
	b.now += settleNS + 60_000_000_000
	dry := b.dryPass()
	real := b.pass()
	want := []Decision{
		{Path: "a/x", Kind: "renamed", To: "e/x"}, {Path: "d/x", Kind: "renamed", To: "e/x"}, {Path: "e/x", Kind: "conflict"},
		{Path: "d/y", Kind: "renamed", To: "e/y"}, {Path: "d/x", Kind: "path-taken", To: "e/x"},
	}
	if !slices.Equal(real.Decisions, want) {
		t.Errorf("the pass decides %+v, want %+v", real.Decisions, want)
	}
	if !slices.Equal(dry.Decisions, real.Decisions) {
		t.Errorf("the dry run decides %+v, the pass after it %+v", dry.Decisions, real.Decisions)
	}
}
