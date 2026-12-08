package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/watch"
)

// failedBench is syncedBench's pool, its second disk, t2, marked failed (atoll disk fail); when alone, t2 holds media/b
// too, which no other disk holds, scanned before the disk failed.
func failedBench(t *testing.T, debounce string, alone bool) (*config.Config, *unpluggable) {
	t.Helper()
	c, u := syncedBench(t, debounce, false)
	if alone {
		if err := os.WriteFile(filepath.Join(c.Disks[1].Mount, "media", "b"), []byte("only here"), 0o644); err != nil {
			t.Fatal(err)
		}
		file, _ := c.Effective()["catalog"].(string)
		db, err := catalog.OpenPool(t.Context(), file, "p")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := watch.Scan(t.Context(), db, c, u, watch.Options{Full: true}); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	c.Disks[1].State = config.DiskFailed
	return c, u
}

// A failed disk keeps its mergerfs branch, RO and after every other, only while a file it holds has no other copy to
// read (failed-branch-alone, the maintainer's remedy of 2026-12-08 for flaw 63 of conformance/models/README.md;
// specs.md §15.13, §18, §21.1): every file it holds has a copy on t1, so its branch goes at the first pass; t1 lost,
// its copy is the only one to read, and the branch comes back; t1 found again and walked, it goes again.
func TestAFailedDisksBranchStaysOnlyWhileAFileHasNoOtherCopyToRead(t *testing.T) {
	c, u := failedBench(t, "1m", false)
	control := &fakeMergerfs{}
	l := branchLoop(t, c, u, control)
	ctx := t.Context()
	first, failed := c.Disks[0].Mount, c.Disks[1].Mount

	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	if branches, _ := control.state(); hasBranch(branches, failed) || !hasBranch(branches, first) {
		t.Fatalf("every file with a copy on t1, the branches are %q", branches)
	}

	u.unplug(first, true)
	l.check(ctx)
	l.pass(ctx, []string{BecauseGone})
	if branches, _ := control.state(); !hasBranch(branches, failed) || hasBranch(branches, first) {
		t.Fatalf("t1 lost, the failed disk's copy the only one to read, the branches are %q", branches)
	}

	u.unplug(first, false)
	l.check(ctx)
	l.pass(ctx, []string{BecauseBack})
	if branches, _ := control.state(); hasBranch(branches, failed) || !hasBranch(branches, first) {
		t.Errorf("t1 found again and walked, the branches are %q", branches)
	}
}

// Flaw 63 of conformance/models/README.md, the model Mergerfs's trace (FlawMergerfsFailedDeletedLive) in the code, fixed
// with the maintainer's remedy of 2026-12-08, failed-branch-alone (specs.md §15.13, §18, §21.1). The maintainer marks a
// disk failed; through mergerfs, the user deletes the file, which epall takes from every branch but a failed disk's RO
// one, as mergerfs's action policies leave RO branches out: here, the other disk's copy alone, the failed disk's left
// there for good, as Atoll never writes that disk again. Before, its branch stayed, as present was enough for it
// (daemon.loop.present), and mergerfs presented the file the user deleted, for good. Its branch now stays out: before
// the deletion is due, as another copy of the file is gone, its clock running; after, as the deletion is decided, its
// trash job on the failed disk never running.
func TestAFileDeletedThroughMergerfsLeavesTheFailedDiskOutOfTheBranches(t *testing.T) {
	c, u := failedBench(t, "1s", false)
	control := &fakeMergerfs{}
	l := branchLoop(t, c, u, control)
	ctx := t.Context()
	failed := c.Disks[1].Mount

	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	if branches, _ := control.state(); hasBranch(branches, failed) {
		t.Fatalf("every file with a copy on t1, the branches are %q", branches)
	}

	// Through mergerfs: epall passes the RO branch over, and takes the other disk's copy alone.
	if err := os.Remove(filepath.Join(c.Disks[0].Mount, "media", "a")); err != nil {
		t.Fatal(err)
	}
	l.pass(ctx, []string{BecauseEvents})
	if branches, _ := control.state(); hasBranch(branches, failed) {
		t.Fatalf("the deletion waiting for deletes.debounce, the branches are %q", branches)
	}

	time.Sleep(1100 * time.Millisecond)
	l.check(ctx)
	l.pass(ctx, []string{BecauseDue})
	branches, _ := control.state()
	if _, err := os.Stat(filepath.Join(failed, "media", "a")); err != nil {
		t.Fatalf("Atoll wrote the failed disk: %v", err)
	}
	if hasBranch(branches, failed) {
		t.Errorf("the deletion decided, the branches are %q: mergerfs presents the file the user deleted", branches)
	}
}

// The limit of failed-branch-alone (specs.md §18, §21.1): the branch is the disk's, not a file's. A failed disk holding
// a file that no other disk holds keeps it, as that file has no other copy to read, and its branch then presents every
// file it holds, one the user deleted through mergerfs included, until the disk leaves the pool (atoll disk remove).
func TestAFailedDisksBranchKeptForAFileAlonePresentsEveryFileThere(t *testing.T) {
	c, u := failedBench(t, "1s", true)
	control := &fakeMergerfs{}
	l := branchLoop(t, c, u, control)
	ctx := t.Context()
	failed := c.Disks[1].Mount

	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	if branches, _ := control.state(); !hasBranch(branches, failed) {
		t.Fatalf("media/b only on the failed disk, the branches are %q", branches)
	}

	if err := os.Remove(filepath.Join(c.Disks[0].Mount, "media", "a")); err != nil {
		t.Fatal(err)
	}
	l.pass(ctx, []string{BecauseEvents})
	time.Sleep(1100 * time.Millisecond)
	l.check(ctx)
	l.pass(ctx, []string{BecauseDue})
	branches, _ := control.state()
	if !hasBranch(branches, failed) {
		t.Errorf("media/b only on the failed disk, the deletion of media/a decided, the branches are %q", branches)
	}
	if _, err := os.Stat(filepath.Join(failed, "media", "a")); err != nil {
		t.Errorf("Atoll wrote the failed disk: %v", err)
	}
}
