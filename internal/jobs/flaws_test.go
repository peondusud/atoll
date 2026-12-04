//go:build flaws

package jobs

import (
	"io"
	"syscall"
	"testing"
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

// A flaw candidate found on 2026-12-04 by reading writer.renameFolder once flaw 39's remedy was in, not by TLC, as the
// model names and renames a holder in one step: a folder's rename through the view whose first holder, t1, named by
// the journal, is lost during its rename there, and whose second, t2, named next, refuses it, a user having made the new
// name there. The journal names t2, never lost, and the rename stays planned of it while the view runs: the view's check
// for a disk back, which finds t1, resolves only what t1 left planned, and the walks of t2 wait at the folder's names
// until atoll mount starts again. Nothing is lost. It fails until the maintainer's remedy is in.
func TestFlawAFolderRenameThroughTheViewStaysPlannedOfTheLastHolderNamed(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Shows/D/y.mkv", "another")
	b.scan(true)
	b.now += 60_000_000_000
	b.mkdir("t2", "Shows/E")
	w := b.viewOf()
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" {
			b.gone[b.dirs["t1"]] = true
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err == nil {
		t.Fatal("the rename went through")
	}
	b.fail[b.dirs["t1"]] = nil
	b.gone[b.dirs["t1"]] = false
	t.Logf("left open: %+v", b.openViewOps())
	back := func(disk string) (int64, bool) { return b.now + 1, disk == "t1" }
	for range 4 {
		b.passes(1)
		if err := w.Recheck(t.Context(), back); err != nil {
			t.Fatal(err)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is still open while the view runs: %+v", open)
	}
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/D/y.mkv") || !b.exists("t2", "media/Shows/E") {
		t.Errorf("a folder moved: t1 %s, t2 %s", b.tree("t1", "media", 1), b.tree("t2", "media", 1))
	}
}
