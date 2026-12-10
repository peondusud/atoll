package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// A file in conflict leaves no disk to walk again: its changed copies count in nothing until the conflict is resolved
// (specs.md §15.4), and the command that resolves it looks at each copy itself (§15.7). Their rows never take what a
// look finds, so, counted as copies that wait, they kept their disks walked whole at every pass of the daemon, and
// the pool planned, for as long as the conflict stood.
func TestAFileInConflictLeavesNoDiskToWalkAgain(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a", "k"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	b.changeAgain("t1", "a", "one")
	b.changeAgain("t2", "a", "another")
	b.now = max(b.ctimeOf("t1", "a"), b.ctimeOf("t2", "a")) + settleNS
	out := b.pass()
	if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "conflict"}}) || b.stateOf("a") != "conflict" {
		t.Fatalf("no conflict: %+v, %s", out.Decisions, b.stateOf("a"))
	}
	if len(out.WaitDisks) != 0 {
		t.Errorf("the pass that found the conflict leaves %v to walk again", out.WaitDisks)
	}
	if out := b.pass(); len(out.WaitDisks) != 0 || len(out.Again) != 0 {
		t.Errorf("a pass over the conflict leaves %v to walk again, %v to look at again", out.WaitDisks, out.Again)
	}
	if out := b.passNames("t1", watch.Named{Path: "a"}); len(out.WaitDisks) != 0 || len(out.Again) != 0 {
		t.Errorf("a look at the name in conflict leaves %v to walk again, %v to look at again", out.WaitDisks, out.Again)
	}
	// A copy that changes beside it, later, still waits for its settle.
	b.changeAgain("t1", "k", "longer")
	if out := b.pass(); !slices.Equal(out.WaitDisks, []string{"t1"}) {
		t.Errorf("a changed copy of another file: %v to walk again", out.WaitDisks)
	}
}

// A changed copy of a corrupt file still keeps its disk to walk again, unlike one of a file in conflict: no command
// looks at the copies of a corrupt file again as the one that resolves a conflict does. A repair settles the copy
// found corrupt that changed (specs.md §16.1), and a pass takes in what another copy holds once the file is no
// longer corrupt, which only the walk that comes back finds.
func TestAChangedCopyOfACorruptFileKeepsItsDiskToWalkAgain(t *testing.T) {
	b, data, _ := foundCorrupt(t, "")
	b.changeAgain("t2", "a.mkv", string(data))
	if out := b.pass(); !slices.Equal(out.WaitDisks, []string{"t2"}) || b.stateOf("a.mkv") != "corrupt" {
		t.Fatalf("a pass over the corrupt file leaves %v to walk again, the file %s", out.WaitDisks, b.stateOf("a.mkv"))
	}
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeVerified {
		t.Fatalf("%+v", out)
	}
	if out := b.pass(); len(out.WaitDisks) != 0 || b.stateOf("a.mkv") != "ok" {
		t.Errorf("a pass after the repair leaves %v to walk again, the file %s", out.WaitDisks, b.stateOf("a.mkv"))
	}
}
