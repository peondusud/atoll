package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/ops"
)

// The maintainer's remedy of 2026-12-16, "keyed-gone" (conformance/models/README.md, flaw 101): the view removes the
// empty folder Shows/D, which t1 and t2 hold. Before a pass takes that removal in, a user renames a folder of t1 onto
// Shows/D directly there: Shows/E, which holds x.mkv, or Shows/N, made before the removal, into which they write y.mkv.
// The removal is taken in once the folders it keyed are gone, the user's folder another, and the view presents it, and
// the file below it. Before, the catalog presented the user's folder where the removal said there was none: the
// removal was never taken in, and the view hid the user's folder, and every file below it, for good. A folder made
// directly at that name, given the inode of the one removed by a disk that gives no creation time to tell the two
// apart, as this bench's, still reads as the removal's (a limit of the remedy, specs.md §21.2). With Shows/E, t2's copy
// follows one by one, the folder's job held by the removal until the pass that decides the rename takes it in, and
// Shows/E stays on t2, empty, as an old folder does whenever its copies follow one by one (specs.md §15.12).
func TestAFolderRenamedDirectlyOntoANameTheViewRemovedIsPresentedOnceTheRemovalIsTakenIn(t *testing.T) {
	for _, from := range []string{"Shows/E", "Shows/N"} {
		t.Run(from, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/E/x.mkv", "the episode")
				b.mkdir(id, "Shows/D")
			}
			b.mkdir("t1", "Shows/N")
			b.scan(true)
			b.now += 60_000_000_000
			w, _ := b.viewAndHandles()
			if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
				t.Fatal(err)
			}
			file := "Shows/D/x.mkv"
			if from == "Shows/N" {
				b.write("t1", "Shows/N/y.mkv", "new")
				file = "Shows/D/y.mkv"
			}
			b.rename("t1", from, "Shows/D")
			for range 6 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if got := b.presented(file); got == "" {
				t.Errorf("the view presents nothing at %s, which the catalog holds: %s", file, b.filesOf())
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

// Flaw 101's second form, found by TLC with keyed-gone (conformance/models/README.md), fixed with the maintainer's
// remedy of 2026-12-17, "unkeyed-left": the view makes Shows/D, and atoll mount stops before the folder is made on its
// disk, the make left planned with no inode. A user makes Shows/D directly there. The view starts again with no handle
// on that disk, and removes Shows/D, which its make presents: the removal keys nothing there, as neither the journal nor
// the catalog knows a folder there. Once the disk is back, the reprise resolves the make done, as the disk holds a folder
// at its name. The removal done is taken in, leaving that disk out as one it never reached, and the view presents the
// user's folder again. Before, the catalog presented that folder where the removal said there was none: neither
// operation was ever taken in, and the view hid the folder for good.
func TestAFolderAUserMadeWhereTheViewsRemovalKeyedNothingIsPresentedOnceItIsTakenIn(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.realClock()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/x.mkv", "x")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, _ := b.viewAndHandles()
	for _, id := range []string{"t1", "t2"} {
		b.fail[b.dirs[id]] = func(call, name string) error {
			if call == "mkdir" && name == "D" {
				panic(errStopped) //nolint:forbidigo // what stands for kill -9
			}
			return nil
		}
	}
	b.stopped(func() { _, _ = w.Mkdir(t.Context(), "Shows/D", 0o755, viewer) })
	b.fail[b.dirs["t1"]], b.fail[b.dirs["t2"]] = nil, nil
	open := b.openViewOps()
	if len(open) != 1 || open[0].State != catalog.OpPlanned {
		t.Fatalf("the make is not left planned: %+v", open)
	}
	d, at := open[0].Disk, slices.IndexFunc(b.config.Disks, func(c config.Disk) bool { return c.ID == open[0].Disk })
	b.mkdir(d, "Shows/D")
	w, handles := b.viewAndHandles()
	handles.Drop(d)
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT count(*) FROM view_holders WHERE folder_key IS NOT NULL AND folder_key <> ''"); got != "0" {
		t.Fatalf("the removal keyed a folder: %s", got)
	}
	h, err := ops.Open(b, &b.config.Disks[at], 0)
	if err != nil {
		t.Fatal(err)
	}
	handles.Set(d, h)
	if err := w.Recheck(t.Context(), func(disk string) (int64, bool) { return b.now + 1, disk == d }); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		b.settle()
		b.now += settleNS + 60_000_000_000
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
	if !b.exists(d, "media/Shows/D") || b.presented("Shows/D") != d {
		t.Errorf("the user's folder on %s is not presented: %q", d, b.presented("Shows/D"))
	}
}
