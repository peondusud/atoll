//go:build flaws

package jobs

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/view/writer"
)

// Flaw 36 of conformance/models/README.md, found on 2026-12-04 by ViewNames.tla's ViewReadable, open: a file renamed
// through the view, then its folder. The view renames Shows/D/x.mkv to Shows/D/y.mkv on the disk it presents it from,
// t1, then Shows/D to Shows/E on both disks. The next pass reads the file's rename as undone by a user, as t1 no
// longer holds Shows/D/y.mkv, and takes it in: the view then presents the file at none of its names, though both disks
// hold it. The passes after split it in two, Shows/E/y.mkv on t1 and Shows/E/x.mkv on t2, one copy each, the user's
// rename undone on t2. Nothing is lost. It fails until the maintainer's remedy is in.
func TestFlawAFileRenamedThenItsFolderThroughTheView(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D/x.mkv", "Shows/D/y.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(1)
	tree := b.treeOf()
	n, err := tree.Lookup(t.Context(), "Shows/E/y.mkv")
	if err != nil || n == nil {
		t.Errorf("after a pass, the view does not present Shows/E/y.mkv, where its user put it (%v)", err)
	} else if f, err := tree.Open(t.Context(), "Shows/E/y.mkv", n); err != nil {
		t.Errorf("after a pass, Shows/E/y.mkv does not open from %s: %v", n.Disk, err)
	} else {
		data, _ := io.ReadAll(io.NewSectionReader(f, 0, 1<<20))
		_ = f.Close()
		if string(data) != "the episode" {
			t.Errorf("after a pass, Shows/E/y.mkv reads %q", data)
		}
	}
	b.passes(5)
	if got := b.filesOf(); got != "Shows/E/y.mkv" {
		t.Errorf("the catalog holds %s, not Shows/E/y.mkv alone", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/y.mkv") || b.exists(id, "media/Shows/E/x.mkv") {
			t.Errorf("%s does not hold the file at Shows/E/y.mkv alone", id)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Flaw 37 of conformance/models/README.md, found on 2026-12-04 by ViewNames.tla's EventuallySettled, open: a file
// renamed through the view after its folder, while a pass takes the folder's rename to the catalog. The view renames
// Shows/D to Shows/E on both disks, then Shows/E/x.mkv to Shows/E/y.mkv on t1, the disk it presents it from, and
// atoll mount stops before it calls that rename done. The passes meanwhile wait at its names on t1, and take the file
// to Shows/E/x.mkv from t2, t1's copy left behind. Once the reprise calls the rename done, t1's copy, at
// Shows/E/y.mkv, is neither where its row places it nor at the file's path: in the model, no pass moves the file, and
// the rename is never taken in. It fails until the maintainer's remedy is in.
func TestFlawAFileRenamedThroughTheViewAfterItsFolder(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "syncentry" && b.exists("t1", "media/Shows/E/y.mkv") {
			panic(errStopped) //nolint:forbidigo // what stands for kill -9
		}
		return nil
	}
	b.stopped(func() { _ = w.Rename(t.Context(), "Shows/E/x.mkv", "Shows/E/y.mkv", false, viewer) })
	b.fail[b.dirs["t1"]] = nil
	if !b.exists("t1", "media/Shows/E/y.mkv") || len(b.openViewOps()) != 2 {
		t.Fatalf("the file's rename is not made on t1 and left planned: %+v", b.openViewOps())
	}
	b.passes(3)
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(6)
	if got := b.filesOf(); got != "Shows/E/y.mkv" {
		t.Errorf("the catalog holds %s, not Shows/E/y.mkv alone", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/y.mkv") || b.exists(id, "media/Shows/E/x.mkv") {
			t.Errorf("%s does not hold the file at Shows/E/y.mkv alone", id)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Flaw 38 of conformance/models/README.md, observation 6 found on 2026-12-04 by ViewNames.tla's ViewNamesKept and
// confirmed in the code the same day, open: a folder's rename back through the view, refused by a disk a user took
// its name on. Shows/D on t1 with a file, and on t2 with another, t2's own. The view renames Shows/D to Shows/E on both
// disks, then back: t1 renames it back, and atoll mount stops before t2's turn, where a user made Shows/D again
// meanwhile, with a file; t1 is lost. t2's walk finds its folder moved from Shows/D to Shows/E and decides that move
// while the rename back is planned on t1, giving t1 the rename's job. In the code, unlike the model, t1's folder stays
// at Shows/D, where the rename back put it, and every file opens at its name; but an empty Shows/E is left on t2, its
// copy gone back to Shows/D, and neither rename is ever taken in. Nothing is lost. It fails until the maintainer's
// remedy is in.
func TestFlawAFolderRenameBackThroughTheViewRefusedByADiskAUserTookItsNameOn(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.write("t2", "Shows/D/f.mkv", "t2's own")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.write("t2", "Shows/D/g.mkv", "made again")
	b.fail[b.dirs["t2"]] = func(string, string) error {
		if b.exists("t1", "media/Shows/D") {
			panic(errStopped) //nolint:forbidigo // what stands for kill -9
		}
		return nil
	}
	b.stopped(func() { _ = w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer) })
	b.fail[b.dirs["t2"]] = nil
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/E/f.mkv") || len(b.openViewOps()) != 2 {
		t.Fatalf("the rename back is not made on t1 alone and left planned: %+v", b.openViewOps())
	}
	b.gone[b.dirs["t1"]] = true
	b.passes(3)
	b.gone[b.dirs["t1"]] = false
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(8)
	if !b.exists("t1", "media/Shows/D/x.mkv") || b.exists("t1", "media/Shows/E") {
		t.Errorf("t1's folder is not at Shows/D, where the rename back put it: %s", b.filesOf())
	}
	if got, want := b.filesOf(), "Other/k.mkv, Shows/D/f.mkv, Shows/D/g.mkv, Shows/D/x.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Flaw 39 of conformance/models/README.md, observation 7 found on 2026-12-04 by ViewNames.tla's EventuallySettled and
// confirmed in the code the same day, open: a folder's rename through the view stays planned while the view runs.
// Shows/D on t1 with a file, and an empty Shows/D a user made on t2, which a walk recorded; then a user makes Shows/E on
// t1. The view renames Shows/D to Shows/E: t1, its first holder, refuses, Shows/E taken there, and t2 is lost once t1's
// rename was tried. The rename stays planned of t1, which was never lost, and the view's check for a disk back, which
// finds t2, resolves only what t2 left planned: the rename stays planned until atoll mount starts again, the walks of
// t1 waiting at its names meanwhile. It fails until the maintainer's remedy is in.
func TestFlawAFolderRenameThroughTheViewStaysPlannedOfADiskNeverLost(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	b.mkdir("t1", "Shows/E")
	w := b.viewOf()
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" {
			b.fail[b.dirs["t2"]] = func(string, string) error { return syscall.EIO }
			b.gone[b.dirs["t2"]] = true
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err == nil {
		t.Fatal("the rename went through")
	}
	b.fail[b.dirs["t1"]] = nil
	b.fail[b.dirs["t2"]] = nil
	b.gone[b.dirs["t2"]] = false
	if open := b.openViewOps(); len(open) != 1 || open[0].State != catalog.OpPlanned || open[0].Disk != "t1" {
		t.Fatalf("the rename is not left planned of t1: %+v", open)
	}
	back := func(disk string) (int64, bool) { return b.now + 1, disk == "t2" }
	for range 4 {
		b.passes(1)
		if err := w.Recheck(t.Context(), back); err != nil {
			t.Fatal(err)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is still open while the view runs: %+v", open)
	}
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/D") {
		t.Errorf("a folder moved: %s", b.filesOf())
	}
}

// Flaw 40 of conformance/models/README.md, open, the third finding of FlawViewFolderLaterInside's pool: a folder's job
// decided before a rename back through the view runs while a third rename, to the job's new name again, is under way,
// excused by it as its very rename (catalog.viewHoldsRename), and that third rename then finds nothing to rename. Shows/D on both disks, renamed through the view to Shows/E on both; the view's check then
// finds t1 lost, and the view keeps no handle on it. A pass begins; meanwhile the view renames Shows/E back to Shows/D,
// on t2 alone, t1 having no handle. That pass decides t1's folder moved, the view's first rename, and gives t2 its
// folder's job, Shows/D to Shows/E. The view renames Shows/D to Shows/E again, journaled before the job runs and making
// its rename on t2 after it: the job, which the third rename no longer holds, renames t2's folder from where the
// rename back put it, and the third rename finds nothing at Shows/D, and fails. The view answered the rename back
// done, and the third failed: the folder belongs at Shows/D.
func TestFlawAFolderJobDecidedBeforeARenameBackRunsDuringAThirdRename(t *testing.T) {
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
	// The third rename, journaled once the pass decided, held at its rename on t2 until the pass is over.
	var at, release = make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	held := false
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
	b.at["decided"] = func() {
		go func() { third <- w.Rename(context.WithoutCancel(t.Context()), "Shows/D", "Shows/E", false, viewer) }()
		select {
		case <-at:
		case err := <-third:
			t.Errorf("the third rename ended before its rename on t2: %v", err)
			third <- err
		}
	}
	b.pass()
	close(release)
	err := <-third
	b.now += 31_000_000_000
	b.fail[b.dirs["t1"]] = nil
	b.fail[b.dirs["t2"]] = nil
	if !backed || back != nil {
		t.Fatalf("the rename back did not go through during the pass: %v", back)
	}
	t.Logf("the third rename answers %v; t1 %s, t2 %s", err, b.tree("t1", "media", 1), b.tree("t2", "media", 1))
	b.passes(8)
	want := "Shows/D"
	if err == nil {
		want = "Shows/E"
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/"+want+"/e1.mkv") {
			t.Errorf("%s does not hold e1 at %s, where the view's answers leave it: %s", id, want, b.tree(id, "media", 1))
		}
	}
	if got := b.filesOf(); got != want+"/e1.mkv" {
		t.Errorf("the catalog holds %s, not below %s, where the view's answers leave it", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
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
	return w, handles
}
