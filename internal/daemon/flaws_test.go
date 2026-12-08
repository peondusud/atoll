//go:build flaws

package daemon

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/watch"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// syncedBench is a pool of two folder disks, t1 first, each holding media/a with the same content, scanned whole, so
// that both copies are verified and peers; settle is 10 minutes, so that no change comes due within a test, and
// deletes.debounce the one given.
func syncedBench(t *testing.T, debounce string) (*config.Config, *unpluggable) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	text := "pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) +
		"\n[defaults]\nsettle = \"10m\"\n[deletes]\ndebounce = " + strconv.Quote(debounce) + "\n[deletes.mass_guard]\npercent = \"100%\"\n"
	for i, id := range []string{"t1", "t2"} {
		mount := filepath.Join(dir, id)
		if err := os.MkdirAll(filepath.Join(mount, "media"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mount, "media", "a"), []byte("version 1"), 0o644); err != nil {
			t.Fatal(err)
		}
		text += "[[disk]]\nid = " + strconv.Quote(id) + "\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3" + strconv.Itoa(i) + "\"\nmount = " + strconv.Quote(mount) + "\nfs = \"ext4\"\n"
	}
	c, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	real, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	m := &unpluggable{folderDisks: &folderDisks{Machine: real, list: c.Disks}, gone: map[string]bool{}}
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := watch.Scan(t.Context(), db, c, m, watch.Options{Full: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return c, m
}

// Flaw 62 of conformance/models/README.md, the model Mergerfs's traces (FlawMergerfsBackChanged,
// FlawMergerfsBackDeleted) in the code: a disk lost loses its mergerfs branch; through mergerfs, the user then changes
// or deletes the file, which reaches the other disk's copy alone. The disk comes back before that change or deletion
// is due, settle or deletes.debounce after it: the pass that walks it finds its copy as its row says, decides nothing
// yet, and gives the disk its branch back (daemon.loop.present: walked is enough). mergerfs then presents that disk's
// copy, the version the user replaced, as its branch comes first, or the file the user deleted, until a later pass
// decides; and a write through mergerfs meanwhile goes into that old copy. specs.md §18 says a disk that comes back is
// reconciled first, "copies deleted, renamed or modified meanwhile are updated", and only then gets its branch back,
// and §7 that mergerfs serves current content.
func TestFlaw62ADiskBackGetsItsBranchBeforeWhatChangedMeanwhileIsTakenIn(t *testing.T) {
	for _, tc := range []struct {
		name string
		// away is the disk lost, and other the one the user acts on through mergerfs.
		away, other string
		// remove deletes the file through mergerfs; otherwise it is written with a new version.
		remove bool
	}{
		{name: "changed while the first disk was away", away: "t1", other: "t2"},
		{name: "deleted while a disk was away", away: "t2", other: "t1", remove: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, m := syncedBench(t, "1m")
			control := &fakeMergerfs{}
			l := branchLoop(t, c, m, control)
			ctx := t.Context()
			mounts := map[string]string{"t1": c.Disks[0].Mount, "t2": c.Disks[1].Mount}
			away, other := mounts[tc.away], mounts[tc.other]

			l.check(ctx)
			l.pass(ctx, []string{BecauseStart})
			if branches, _ := control.state(); !hasBranch(branches, away) || !hasBranch(branches, other) {
				t.Fatalf("after the first pass, the branches are %q", branches)
			}

			// The disk is lost: the check finds it missing, and the pass takes its branch out of mergerfs.
			m.unplug(away, true)
			l.check(ctx)
			l.pass(ctx, []string{BecauseGone})
			if branches, _ := control.state(); hasBranch(branches, away) {
				t.Fatalf("with %s lost, the branches are %q", tc.away, branches)
			}

			// Through mergerfs, whose only branch is the other disk's: the change reaches that copy alone.
			name := filepath.Join(other, "media", "a")
			if tc.remove {
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(name, []byte("version 2, longer"), 0o644); err != nil {
				t.Fatal(err)
			}
			l.pass(ctx, []string{BecauseEvents})

			// The disk comes back before the change is due: the check finds it, and the pass for that walks it.
			m.unplug(away, false)
			l.check(ctx)
			l.pass(ctx, []string{BecauseBack})

			branches, _ := control.state()
			old, err := os.ReadFile(filepath.Join(away, "media", "a"))
			if !hasBranch(branches, away) || err != nil {
				return
			}
			if tc.remove {
				t.Errorf("the file the user deleted through mergerfs is back in its view: %s has its branch again (%q) and still holds it", tc.away, branches)
			} else {
				t.Errorf("mergerfs presents the version the user replaced: %s, first, has its branch again (%q) and holds %q, the other disk %q",
					tc.away, branches, old, "version 2, longer")
			}
		})
	}
}

// Flaw 63 of conformance/models/README.md, the model Mergerfs's trace (FlawMergerfsFailedDeletedLive) in the code:
// the maintainer marks a disk failed (atoll disk fail); it keeps its mergerfs branch, RO and after every other, as
// present is enough for it (daemon.loop.present), so that a file only there is still read, and Atoll never writes it
// again (specs.md §18). Through mergerfs, the user deletes the file, which epall takes from every branch but the RO
// one, as mergerfs's action policies leave RO branches out: here, the other disk's copy alone. The deletion decided,
// deletes.debounce later, the failed disk's copy stays, and its branch with it: mergerfs presents the file the user
// deleted, for good, though §21.1 says epall makes deletions reach every copy, and §7 that mergerfs serves current
// content.
func TestFlaw63AFileDeletedThroughMergerfsStaysOnAFailedDisksBranch(t *testing.T) {
	c, m := syncedBench(t, "1s")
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
