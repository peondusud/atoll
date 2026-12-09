package daemon

import (
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/watch"
)

// syncedBench is a pool of two folder disks, t1 first, each holding media/a with the same content, scanned whole, so
// that both copies are verified and peers; settle is 10 minutes, so that no change comes due within a test unless its
// clock is moved on, and deletes.debounce the one given. No guard trips, but the mass-modification guard when guarded
// leaves it as by default, which the pool's one file trips.
func syncedBench(t *testing.T, debounce string, guarded bool) (*config.Config, *unpluggable) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	text := "pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) +
		"\n[defaults]\nsettle = \"10m\"\n[deletes]\ndebounce = " + strconv.Quote(debounce) + "\n[deletes.mass_guard]\npercent = \"100%\"\n"
	if !guarded {
		text += "[modifies.mass_guard]\npercent = \"100%\"\n[modifies.day_guard]\npercent = \"100%\"\n"
	}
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

// ahead is a machine of folder disks whose clock runs ahead of the real one by what a test adds, so that settle and
// deletes.debounce run out without waiting for them.
type ahead struct {
	*unpluggable
	by atomic.Int64
}

func (m *ahead) Now() int64 { return m.unpluggable.Now() + m.by.Load() }

// A disk whose branch mergerfs holds keeps it while a change made through another copy waits for settle, then for its
// read, as one of the same size must be read: branch-settled keeps out only a disk found again, as mergerfs presented
// this one's copies all along (specs.md §18, §21.1).
func TestABranchHeldStaysWhileAChangeWaits(t *testing.T) {
	c, u := syncedBench(t, "1m", false)
	m := &ahead{unpluggable: u}
	control := &fakeMergerfs{}
	l := branchLoop(t, c, m, control)
	ctx := t.Context()
	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	want, writes := control.state()
	if !hasBranch(want, c.Disks[0].Mount) || !hasBranch(want, c.Disks[1].Mount) {
		t.Fatalf("after the first pass, the branches are %q", want)
	}
	if err := os.WriteFile(filepath.Join(c.Disks[1].Mount, "media", "a"), []byte("version 2"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.pass(ctx, []string{BecauseRescan})
	if got, n := control.state(); got != want || n != writes {
		t.Errorf("while the change waits for settle, the branches are %q, written %d times, not %q", got, n, want)
	}
	m.by.Store((11 * time.Minute).Nanoseconds())
	l.pass(ctx, []string{BecauseRescan})
	if len(l.toRead) == 0 {
		t.Fatal("the change due, the pass left nothing to read")
	}
	if got, n := control.state(); got != want || n != writes {
		t.Errorf("while the change waits for its read, the branches are %q, written %d times, not %q", got, n, want)
	}
}

// A disk found again whose file's change the mass-modification guard holds gets its branch back all the same, as only
// an answer ends that wait, which may take days, and the branch keeps every other file the disk holds out of the view
// meanwhile (specs.md §15.6, §18, §21.1; branch-settled says not due yet, chosen alone on 2026-12-08, to confirm,
// DONE.md): mergerfs presents its copy, the version the user replaced, until the guard is answered.
func TestADiskFoundAgainGetsItsBranchWhileTheGuardHoldsTheChange(t *testing.T) {
	c, u := syncedBench(t, "1m", true)
	m := &ahead{unpluggable: u}
	control := &fakeMergerfs{}
	l := branchLoop(t, c, m, control)
	ctx := t.Context()
	away, other := c.Disks[0].Mount, c.Disks[1].Mount
	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	m.unplug(away, true)
	l.check(ctx)
	l.pass(ctx, []string{BecauseGone})
	if err := os.WriteFile(filepath.Join(other, "media", "a"), []byte("version 2, longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.unplug(away, false)
	l.check(ctx)
	l.pass(ctx, []string{BecauseBack})
	if branches, _ := control.state(); hasBranch(branches, away) {
		t.Fatalf("t1 found again while the change waits for settle: the branches are %q", branches)
	}
	m.by.Store((11 * time.Minute).Nanoseconds())
	var held bool
	l.opt.OnPass = func(_ []string, out *jobs.Outcome) { held = out.Held }
	l.pass(ctx, []string{BecauseDue})
	if !held {
		t.Fatal("the guard holds nothing")
	}
	if branches, _ := control.state(); !hasBranch(branches, away) || !hasBranch(branches, other) {
		t.Errorf("the change held by the guard, the branches are %q", branches)
	}
}

// A disk found again gets its mergerfs branch back once a pass has walked it and no file it holds a copy of waits for
// a change or a deletion of another copy not decided yet (branch-settled, the maintainer's remedy of 2026-12-08 for
// flaw 62 of conformance/models/README.md; specs.md §18, §21.1). A disk lost loses its branch; through mergerfs, the
// user then changes or deletes the file, which reaches the other disk's copy alone. The disk comes back before that
// change is settle old, or that deletion deletes.debounce old. Before, the pass that walked it gave it its branch back
// (daemon.loop.present: walked was enough), and mergerfs presented its copy, the version the user replaced, as its
// branch comes first, or the file the user deleted, until a later pass decided; a write through mergerfs meanwhile
// went into that old copy. Its branch now stays out until the change is decided and taken in: the copy it held
// refreshed, or gone to the trash with the deletion.
func TestADiskFoundAgainGetsItsBranchOnceWhatChangedMeanwhileIsDecided(t *testing.T) {
	for _, tc := range []struct {
		name string
		// away is the disk lost, and other the one the user acts on through mergerfs.
		away, other string
		// remove deletes the file through mergerfs; otherwise it is written with version, of another size or of the
		// same, which the pass where it is due leaves to read.
		remove  bool
		version string
	}{
		{name: "changed while the first disk was away", away: "t1", other: "t2", version: "version 2, longer"},
		{name: "changed in place while the first disk was away", away: "t1", other: "t2", version: "version 2"},
		{name: "deleted while a disk was away", away: "t2", other: "t1", remove: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, u := syncedBench(t, "1m", false)
			m := &ahead{unpluggable: u}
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
			} else if err := os.WriteFile(name, []byte(tc.version), 0o644); err != nil {
				t.Fatal(err)
			}
			l.pass(ctx, []string{BecauseEvents})

			// The disk comes back before the change is due: the check finds it, and the pass for that walks it, and
			// keeps its branch out, as the change waits.
			m.unplug(away, false)
			l.check(ctx)
			l.pass(ctx, []string{BecauseBack})
			if branches, _ := control.state(); hasBranch(branches, away) || !hasBranch(branches, other) {
				t.Fatalf("%s found again while the change waits: the branches are %q", tc.away, branches)
			}

			// settle later, the pass that finds the change due decides it, or leaves it to read when its size says
			// nothing, the slices then reading it and deciding, and the pass that follows takes it in: only then does
			// the disk get its branch back.
			m.by.Store((11 * time.Minute).Nanoseconds())
			l.check(ctx)
			l.pass(ctx, []string{BecauseDue})
			if tc.version == "version 2" {
				if branches, _ := control.state(); len(l.toRead) == 0 || hasBranch(branches, away) {
					t.Fatalf("the change due, %d files left to read, the branches are %q", len(l.toRead), branches)
				}
			}
			l.readChanged(ctx)
			l.pass(ctx, []string{BecauseDue})

			branches, _ := control.state()
			if !hasBranch(branches, away) || !hasBranch(branches, other) {
				t.Errorf("the change decided and taken in, the branches are %q", branches)
			}
			held, err := os.ReadFile(filepath.Join(away, "media", "a"))
			switch {
			case tc.remove && err == nil:
				t.Errorf("the deletion decided, %s still holds the file, %q", tc.away, held)
			case !tc.remove && err == nil && string(held) != tc.version:
				t.Errorf("the change decided, %s holds %q", tc.away, held)
			case err != nil && !os.IsNotExist(err):
				t.Fatal(err)
			}
		})
	}
}
