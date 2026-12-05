package jobs

import (
	"context"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A folder's rename through the view names as holders, besides the disks of the catalog's entries at the names it
// resolves to, the disk of each operation of the view not taken in that put the folder there (writer.folderHolders), as
// a walk that waited at the names of a rename under way leaves its disk no entry at the old name: TLC found, once
// ViewNames.tla read the entries alone, a later rename that named one holder fewer, which never followed it (a modeling
// mistake, conformance/models/README.md, 2026-12-05). Shows/D/x.mkv on t1 and t2; the view renames Shows/D to Shows/E,
// then Shows/E to Shows/F, held at its rename on t2 while a pass walks t1; then Shows/F back to Shows/D. That rename
// names t1 and t2, and the passes take every operation in, the file at Shows/D/x.mkv on both disks.
func TestARenameOfTheViewNamesTheDisksOfItsOpenOperationsAsHolders(t *testing.T) {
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
	at, release := make(chan struct{}), make(chan struct{})
	held := false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if (call == "rename" || call == "plainrename") && name == "F" && !held {
			held = true
			close(at)
			<-release
		}
		return nil
	}
	second := make(chan error, 1)
	go func() { second <- w.Rename(context.WithoutCancel(t.Context()), "Shows/E", "Shows/F", false, viewer) }()
	select {
	case <-at:
	case err := <-second:
		t.Fatalf("the second rename ended before its rename on t2: %v", err)
	}
	// t1 walked while the second rename is under way, then released before t2's walk.
	walked := false
	b.walkFail[b.dirs["t2"]] = func(string, string) error {
		if !walked {
			walked = true
			close(release)
			if err := <-second; err != nil {
				t.Errorf("the second rename: %v", err)
			}
		}
		return nil
	}
	b.passes(1)
	b.walkFail[b.dirs["t2"]] = nil
	b.fail[b.dirs["t2"]] = nil
	if !walked {
		t.Fatal("no walk of t2")
	}
	if err := w.Rename(t.Context(), "Shows/F", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	open := b.openViewOps()
	if i := slices.IndexFunc(open, func(v catalog.ViewOp) bool { return v.Path == "Shows/F" && v.Path2 == "Shows/D" }); i < 0 ||
		!slices.Equal(open[i].Holders, []string{"t1", "t2"}) {
		t.Errorf("the rename back does not name t1 and t2 as holders: %+v", open)
	}
	b.passes(8)
	if got := b.filesOf(); got != "Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/x.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/D/x.mkv") || b.exists(id, "media/Shows/E") || b.exists(id, "media/Shows/F") {
			t.Errorf("%s does not hold the folder at Shows/D alone: %s", id, b.tree(id, "media", 2))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}
