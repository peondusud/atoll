package jobs

import (
	"slices"
	"testing"
)

// A file deleted whose copy on another disk is still behind its rename, at its old name, its rename's job queued while
// that disk was read-only: a dry run lists that rename before the copy's trash, as a real pass runs the queued rename
// first, naming the copy where it sits now (specs.md §15.12, the output of atoll daemon). A holder giving way alone
// sends its copy behind to the trash where it is (flaw 99).
func TestADryRunListsTheRenameOfACopyBehindBeforeItsTrash(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.ro[b.dirs["t2"]] = true
	b.rename("t1", "a", "a2")
	b.settle()
	b.scan(true)
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND old_lpath IS NOT NULL"); got != 1 {
		t.Fatalf("%d copies behind on t2", got)
	}
	delete(b.ro, b.dirs["t2"])
	b.remove("t1", "a2")
	dry := b.dryPass()
	if !slices.Equal(dry.Decisions, []Decision{{Path: "a2", Kind: "deleted"}}) {
		t.Fatalf("the dry run decides %+v", dry.Decisions)
	}
	if len(dry.Operations) != 2 || dry.Operations[0] != (Operation{Disk: "t2", Kind: KindRename, Path: "a", To: "a2", Outcome: OutcomeToRename}) ||
		dry.Operations[1].Disk != "t2" || dry.Operations[1].Kind != KindTrash || dry.Operations[1].Reason != reasonDeleted {
		t.Errorf("the dry run lists %+v", dry.Operations)
	}
	if out := b.pass(); !slices.Equal(out.Operations, []Operation{{Disk: "t2", Kind: KindRename, Path: "a", To: "a2", Outcome: OutcomeRenamed}}) {
		t.Errorf("the pass after it: %+v", out.Operations)
	}
}

