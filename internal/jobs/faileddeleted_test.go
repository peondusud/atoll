package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/config"
)

// failedDiskDeletion gives a pool of t1 and t2, t2 failed (specs.md §18), and a file a whose copies were on both, that
// the user deleted on t1: the pass decided the deletion, and t2's copy, which no trash job reaches on a failed disk, left
// the catalog with its file (§15.5; the maintainer's remedy of 2026-12-12, "gone with its disk, deletions too", flaw
// 82; before, it kept its row ok, waiting for a trash job that never ran). The copy stays on t2 as it was.
func failedDiskDeletion(t *testing.T) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.config.Disks[1].State = config.DiskFailed
	b.pass()
	if got := b.presented("a"); got != "t1" {
		t.Fatalf("the view presents a from %q, want t1", got)
	}
	b.remove("t1", "a")
	b.settle()
	b.settle()
	if got := b.count("SELECT count(*) FROM jobs") + b.count("SELECT count(*) FROM files"); got != 0 {
		t.Fatalf("%d jobs and files left, want a gone with t2's copy: copies %s", got, copiesOf(b))
	}
	if got := b.readMedia("t2", "a"); got != "x" {
		t.Fatalf("t2 holds at a %q", got)
	}
	return b
}

// A file the user deleted while a copy of it is on a failed disk: that copy, whose deletion is decided, left the catalog
// with its file (flaw 82). Atoll's own view presents a failed disk's copy, when none is
// eligible, only where failed-branch-alone would keep that disk's mergerfs branch for it, never once the file's
// deletion is decided there (failed-deleted-hidden, the maintainer's remedy of 2026-12-08 for flaw 67 of
// conformance/models/README.md; specs.md §21.2). Before, it presented the file the user deleted for good, until disk
// remove.
func TestAFileDeletedIsNotPresentedFromAFailedDisksCopy(t *testing.T) {
	b := failedDiskDeletion(t)
	if got := b.presented("a"); got != "" {
		t.Errorf("Atoll's own view presents a, which the user deleted, from %s's copy", got)
	}
}

// Nor while the deletion waits for deletes.debounce: t1's copy, gone, runs its clock, and the failed disk's copy stands
// for nothing meanwhile, as the daemon would not keep that disk's mergerfs branch for it (failed-deleted-hidden).
func TestAFailedDisksCopyIsNotPresentedWhileADeletionWaits(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.config.Disks[1].State = config.DiskFailed
	b.pass()
	b.remove("t1", "a")
	b.pass()
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND gone_ns IS NOT NULL AND gone_kind = 'gone'"); got != 1 {
		t.Fatalf("%d copies on t1 whose clock runs, gone, want a's", got)
	}
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND reason = 'deleted'"); got != 0 {
		t.Fatalf("%d deletions decided, want none yet", got)
	}
	if got := b.presented("a"); got != "" {
		t.Errorf("Atoll's own view presents a, whose deletion waits, from %s's copy", got)
	}
}

// It goes by copy, where mergerfs's branch is the disk's: b, whose only copy is on the failed disk, is still presented
// from it, and a, deleted, is not, whatever b keeps of that disk's branch (failed-deleted-hidden; specs.md §21.2).
func TestAFailedDisksCopyOfAFileDeletedIsHiddenWhateverTheOtherFilesThere(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.write("t2", "b", "y")
	b.scan(true)
	b.config.Disks[1].State = config.DiskFailed
	b.pass()
	b.remove("t1", "a")
	b.settle()
	b.settle()
	if got := b.presented("b"); got != "t2" {
		t.Errorf("Atoll's own view presents b from %q, want t2's copy, its only one", got)
	}
	if got := b.presented("a"); got != "" {
		t.Errorf("Atoll's own view presents a, which the user deleted, from %s's copy", got)
	}
}

// Through Atoll's own view: the user deletes a there; the view sends the copy it presents, t1's, to the trash, and the
// pass drops t2's copy, which no trash job reaches on a failed disk, with its file (flaw 82). The view presents nothing
// at a, nor does the catalog, so the view's operation is taken in (failed-deleted-hidden). Before, the catalog presented t2's copy
// there: the view's operation was never taken in, and held the view's later operations at that path.
func TestAViewsDeletionWithACopyOnAFailedDiskIsTakenIn(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.config.Disks[1].State = config.DiskFailed
	b.pass()
	w := b.viewOf()
	if err := w.Unlink(t.Context(), "a", viewer); err != nil {
		t.Fatal(err)
	}
	b.settle()
	b.settle()
	if got := b.count("SELECT count(*) FROM jobs") + b.count("SELECT count(*) FROM files"); got != 0 {
		t.Fatalf("%d jobs and files left, want a gone with t2's copy: copies %s", got, copiesOf(b))
	}
	if got := b.presented("a"); got != "" {
		t.Errorf("Atoll's own view presents a, which the user deleted through it, from %s's copy", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's deletion is never taken in: %+v", open)
	}
}
