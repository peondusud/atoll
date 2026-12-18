package jobs

import (
	"slices"
	"testing"
)

// A folder a user renamed on two disks, as plain mergerfs does on every branch, the third disk away: a dry run lists
// the folder's job on the third disk once, as the pass after it makes one, though both renames ask it of that disk.
func TestADryRunListsAFolderRenamedOnTwoDisksOnceOnTheThird(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "Films/a.mkv", "film a")
	}
	b.scan(true)
	b.rename("t1", "Films", "Movies")
	b.rename("t2", "Films", "Movies")
	b.gone[b.dirs["t3"]] = true
	b.pass()
	b.now += settleNS + 60_000_000_000
	dry := b.dryPass()
	real := b.pass()
	want := []Operation{
		{Disk: "t3", Kind: KindFolder, Path: "Films", To: "Movies", Outcome: OutcomeUnavailable},
		{Disk: "t3", Kind: KindRename, Path: "Films/a.mkv", To: "Movies/a.mkv", Outcome: OutcomeUnavailable},
	}
	if !slices.Equal(dry.Operations, want) {
		t.Errorf("the dry run lists %+v", dry.Operations)
	}
	if !slices.Equal(real.Operations, want) {
		t.Errorf("the pass after it makes %+v", real.Operations)
	}
}
