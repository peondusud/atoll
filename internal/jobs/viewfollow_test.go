package jobs

import (
	"io"
	"testing"
)

// A file renamed through the view, then its folder (conformance/models/README.md, flaw 36, the maintainer's remedy,
// 2026-12-04, "follow"). The view renames Shows/D/x.mkv to Shows/D/y.mkv on the disk it presents it from, t1, then
// Shows/D to Shows/E on both disks. t1 holds the file at Shows/E/y.mkv, where the folder's rename put the new name:
// the file's rename is not undone, and the view still presents the file there after a pass. Each copy found moved
// where those renames put it on its disk, the passes take the file to Shows/E/y.mkv, where the view presents it, t2's
// copy behind at Shows/E/x.mkv until it catches up. Before, a pass took the file's rename in as undone by a user, the
// view then presenting the file at none of its names, and the passes split it in two, one copy each.
func TestAFileRenamedThenItsFolderThroughTheViewStaysOneFile(t *testing.T) {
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

// A file renamed through the view after its folder, while a pass takes the folder's rename to the catalog
// (conformance/models/README.md, flaw 37, the maintainer's remedy, 2026-12-04, "follow"). The view renames Shows/D to
// Shows/E on both disks, then Shows/E/x.mkv to Shows/E/y.mkv on t1, the disk it presents it from, and atoll mount stops
// before it calls that rename done. Once the reprise calls it done, t1's copy at Shows/E/y.mkv, where the renames of
// the view put it, takes the file there, t2's copy following. Before, the passes split the file in two, one copy each,
// and the rename was never taken in.
func TestAFileRenamedThroughTheViewAfterItsFolderIsTakenIn(t *testing.T) {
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

// A file the view moved waits while another file holds the name the view presents it at, though none of its copies
// sits there: that name is looked at with its copies' targets (targetsOf; conformance/models/README.md, flaw 36, the
// maintainer's remedy, 2026-12-04, "follow"; specs.md §15.12). The view renames Shows/D/x.mkv to Shows/D/y.mkv on t1,
// the disk it presents it from, then Shows/D to Shows/E on t1 and t2; t1 goes away, and a user writes another file at
// Shows/E/y.mkv on t3. t2's copy, where the folder's rename put it, takes the file to Shows/E/y.mkv, where the view
// presents it, which the other file holds: the file waits at its path, each file keeping its copies.
func TestAFileTheViewMovedWaitsWhileAnotherFileHoldsItsName(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2", "t3")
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
	b.gone[b.dirs["t1"]] = true
	b.write("t3", "Shows/E/y.mkv", "another file")
	b.passes(4)
	if got, want := b.filesOf(), "Shows/D/x.mkv, Shows/E/y.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if onX, onY := b.disksOf("Shows/D/x.mkv"), b.disksOf("Shows/E/y.mkv"); onX != "t1, t2" || onY != "t3" {
		t.Errorf("Shows/D/x.mkv has copies on %q and Shows/E/y.mkv on %q", onX, onY)
	}
}
