//go:build flaws

package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 63 of conformance/models/README.md, the model Mergerfs's trace (FlawMergerfsFailedDeletedLive) in the code:
// the maintainer marks a disk failed (atoll disk fail); it keeps its mergerfs branch, RO and after every other, as
// present is enough for it (daemon.loop.present), so that a file only there is still read, and Atoll never writes it
// again (specs.md §18). Through mergerfs, the user deletes the file, which epall takes from every branch but the RO
// one, as mergerfs's action policies leave RO branches out: here, the other disk's copy alone. The deletion decided,
// deletes.debounce later, the failed disk's copy stays, and its branch with it: mergerfs presents the file the user
// deleted, for good, though §21.1 says epall makes deletions reach every copy, and §7 that mergerfs serves current
// content.
func TestFlaw63AFileDeletedThroughMergerfsStaysOnAFailedDisksBranch(t *testing.T) {
	c, m := syncedBench(t, "1s", false)
	c.Disks[1].State = config.DiskFailed
	control := &fakeMergerfs{}
	l := branchLoop(t, c, m, control)
	ctx := t.Context()
	failed := c.Disks[1].Mount

	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	if branches, _ := control.state(); !hasBranch(branches, failed) {
		t.Fatalf("the failed disk has no branch after the first pass: %q", branches)
	}

	// Through mergerfs: epall passes the RO branch over, and takes the other disk's copy alone.
	if err := os.Remove(filepath.Join(c.Disks[0].Mount, "media", "a")); err != nil {
		t.Fatal(err)
	}
	l.pass(ctx, []string{BecauseEvents})
	time.Sleep(1100 * time.Millisecond)
	l.check(ctx)
	l.pass(ctx, []string{BecauseDue})

	branches, _ := control.state()
	if _, err := os.Stat(filepath.Join(failed, "media", "a")); err != nil || !hasBranch(branches, failed) {
		return
	}
	t.Errorf("the file the user deleted through mergerfs stays in its view: the failed disk keeps its branch (%q) and its copy", branches)
}
