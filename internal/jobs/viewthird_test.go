package jobs

import (
	"context"
	"log/slog"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/view/writer"
)

// A pass reads the view's operations when it begins, and a rename of the view journaled since does not make an earlier
// one it read no longer the last at its names (jobs.readViewOps, atOrAbove, viewKeeps; conformance/models/README.md,
// the mistake of the model found with flaw 40). Shows/D on both disks, renamed through the view to Shows/E, then back,
// t2 lost at its turn. A pass begins; while it walks t2, which holds the folder at Shows/E, the view renames Shows/D to
// Shows/E again, journaled, and held at its rename on t1 until the pass is over. The pass keeps the rename back that t2
// missed: t2's folder found at Shows/E waits, and no job takes t1's folder to Shows/E ahead of the third rename, which
// then renames it, done. Read as it stands, the journal would have the third rename end the rename back's standing:
// t2's move then decided, t1's job run, and the third rename, finding nothing at Shows/D, failed, the folder at Shows/E
// all the same.
func TestAThirdFolderRenameJournaledDuringAPassLeavesTheRenameBackStanding(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(1)
	b.gone[b.dirs["t2"]] = true
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rename" && name == "D" {
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = nil
	b.gone[b.dirs["t2"]] = false
	var mu sync.Mutex
	started, held := false, false
	at, release := make(chan struct{}), make(chan struct{})
	third := make(chan error, 1)
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		mu.Lock()
		first := call == "rename" && name == "E" && !held
		if first {
			held = true
		}
		mu.Unlock()
		if first {
			close(at)
			<-release
		}
		return nil
	}
	b.walkFail[b.dirs["t2"]] = func(string, string) error {
		mu.Lock()
		first := !started
		if first {
			started = true
		}
		mu.Unlock()
		if first {
			go func() { third <- w.Rename(context.WithoutCancel(t.Context()), "Shows/D", "Shows/E", false, viewer) }()
			select {
			case <-at:
			case err := <-third:
				t.Errorf("the third rename ended before its rename on t1: %v", err)
				third <- err
			}
		}
		return nil
	}
	b.pass()
	close(release)
	err := thirdOf(t, third)
	b.fail[b.dirs["t1"]] = nil
	b.walkFail[b.dirs["t2"]] = nil
	if !started {
		t.Fatal("no walk of t2")
	}
	if err != nil {
		t.Fatalf("the third rename failed: %v; t1 %s, t2 %s", err, b.tree("t1", "media", 1), b.tree("t2", "media", 1))
	}
	b.now += 31_000_000_000
	b.passes(8)
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/e1.mkv") || b.exists(id, "media/Shows/D") {
			t.Errorf("%s does not hold e1 at Shows/E alone, where the third rename put it: %s", id, b.tree(id, "media", 1))
		}
	}
	if got := b.filesOf(); got != "Shows/E/e1.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Flaw 40 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-04 (catalog.viewHoldsRename,
// specs.md §15.12), in the form flaw 43's remedy of 2026-12-05 leaves it (journaled-since). Shows/D on both disks,
// renamed through the view to Shows/E on both; the view's check then finds t1 lost, and the view keeps no handle on it.
// A pass begins; meanwhile the view renames Shows/E back to Shows/D, on t2 alone, t1 having no handle. Journaled since
// the pass began, it holds the file to the next pass, and t2's folder's job, Shows/D to Shows/E, which the pass gives
// from the operations it read when it began, goes, as it touches its names: t2's folder stays where the rename back put
// it. The next pass gives t1, which missed the rename back, its folder's job, Shows/E to Shows/D; during its walk of
// t1, the view renames Shows/D to Shows/E again, journaled, and held at its rename on t2 until the pass is over. That
// third rename, under way, holds the job like any other operation of the view at its names: t1's folder stays at
// Shows/E while it runs, and once it is done, t2's folder at Shows/E, where it put it, the job has nothing left to do.
// Before flaw 43's remedy, the first pass decided from the operations it read when it began, and t2's job went on until
// a third rename journaled once that pass decided held it; before flaw 40's, that job took t2's folder from where the
// rename back put it, and the third rename found nothing at Shows/D, and failed.
func TestAFolderJobWaitsForAThirdRenameUnderWay(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	b.now += 60_000_000_000
	w, handles := b.viewAndHandles()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(1)
	// The view's check finds t1 lost, and drops its handle; the daemon finds t1 back before the view's next check.
	handles.Drop("t1")
	var back error
	backed := false
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if name == "E" && !backed {
			backed = true
			back = w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer)
		}
		return nil
	}
	b.pass()
	b.fail[b.dirs["t1"]] = nil
	if !backed || back != nil {
		t.Fatalf("the rename back did not go through during the pass: %v", back)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/D/e1.mkv") || b.exists("t2", "media/Shows/E") {
		t.Fatalf("the pass during the rename back moved a folder, which waits for the next pass: t1 %s, t2 %s",
			b.tree("t1", "media", 1), b.tree("t2", "media", 1))
	}
	// The third rename, journaled during the next pass's walk of t1, held at its rename on t2 until the pass is over.
	var at, release = make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	held, started := false, false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		mu.Lock()
		first := call == "rename" && name == "E" && !held
		if first {
			held = true
		}
		mu.Unlock()
		if first {
			close(at)
			<-release
		}
		return nil
	}
	third := make(chan error, 1)
	b.walkFail[b.dirs["t1"]] = func(string, string) error {
		mu.Lock()
		first := !started
		started = true
		mu.Unlock()
		if first {
			go func() { third <- w.Rename(context.WithoutCancel(t.Context()), "Shows/D", "Shows/E", false, viewer) }()
			select {
			case <-at:
			case err := <-third:
				t.Errorf("the third rename ended before its rename on t2: %v", err)
				third <- err
			}
		}
		return nil
	}
	b.pass()
	b.walkFail[b.dirs["t1"]] = nil
	if !b.exists("t1", "media/Shows/E/e1.mkv") {
		t.Errorf("t1's folder left Shows/E while the third rename, at its names, was under way: %s",
			b.tree("t1", "media", 1))
	}
	close(release)
	err := thirdOf(t, third)
	b.fail[b.dirs["t2"]] = nil
	if !started {
		t.Fatal("no walk of t1")
	}
	if err != nil {
		t.Fatalf("the third rename failed: %v; t1 %s, t2 %s", err, b.tree("t1", "media", 1), b.tree("t2", "media", 1))
	}
	b.now += 31_000_000_000
	b.passes(8)
	want := "Shows/E"
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/"+want+"/e1.mkv") || b.exists(id, "media/Shows/D") {
			t.Errorf("%s does not hold e1 at %s alone, where the view's answers leave it: %s", id, want,
				b.tree(id, "media", 1))
		}
	}
	if got := b.filesOf(); got != want+"/e1.mkv" {
		t.Errorf("the catalog holds %s, not below %s, where the view's answers leave it", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// thirdOf waits for a third rename of the view held in a test, at most ten seconds: one that never starts, as a pass
// that reached no checkpoint where the test journals it, fails the test rather than hangs it.
func thirdOf(t *testing.T, third <-chan error) error {
	t.Helper()
	select {
	case err := <-third:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the third rename never ended")
		return nil
	}
}

// viewAndHandles is viewOf, and the handles of the view's writer, which a test drops as the view's check does a disk
// it finds lost.
func (b *bench) viewAndHandles() (*writer.Writer, *writer.Handles) {
	b.t.Helper()
	roots := view.NewDiskRoots()
	b.t.Cleanup(roots.Close)
	handles := writer.NewHandles()
	b.t.Cleanup(handles.Close)
	for i := range b.config.Disks {
		d := &b.config.Disks[i]
		root, err := b.OpenRoot(d.Mount, d.Root)
		if err != nil {
			b.t.Fatal(err)
		}
		roots.Set(d.ID, root)
		h, err := ops.Open(b, d, 0)
		if err != nil {
			b.t.Fatal(err)
		}
		handles.Set(d.ID, h)
	}
	settings, err := b.config.Cache()
	if err != nil {
		b.t.Fatal(err)
	}
	tree := view.NewTree(b.db, roots, view.Owner{}, b.now).WithCache(settings.InView)
	w, err := writer.New(b.db, b.config, b, tree, handles, slog.New(slog.DiscardHandler))
	if err != nil {
		b.t.Fatal(err)
	}
	// As viewOf's.
	w.Ungated()
	return w, handles
}
