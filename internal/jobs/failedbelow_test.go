package jobs

import (
	"slices"
	"testing"
)

// A folder a user renamed on a disk, below which a disk failed holds a copy: the failed disk gets the folder's job as any
// disk away does, which waits for it, disk-unavailable, as the copy's own rename does. Only a failed disk whose own move
// of that folder the pass carries from the view's journal is left out, as it follows by itself (carryFolders; flaw 81).
func TestAFolderRenamedGivesADiskFailedBelowItAJobThatWaits(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "Films/a.mkv", "film a")
	}
	b.scan(true)
	b.takeOut("t3", "failed")
	b.rename("t1", "Films", "Movies")
	b.pass()
	b.now += settleNS + 60_000_000_000
	out := b.pass()
	folder := Operation{Disk: "t3", Kind: KindFolder, Path: "Films", To: "Movies", Outcome: OutcomeUnavailable}
	if !slices.Contains(out.Operations, folder) {
		t.Errorf("no folder job waits on t3: %+v", out.Operations)
	}
	if got := b.jobsLine(); got != "rename:t3/queued" {
		t.Errorf("jobs %q", got)
	}
}
