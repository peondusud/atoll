package trash

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/watch"
)

// plantInTrash puts a file in a disk's trash, at a place below its trash folder, as an old catalog left it there.
func (b *bench) plantInTrash(id, place, text string) {
	b.t.Helper()
	full := filepath.Join(b.dirs[id], "Atoll", "trash", filepath.FromSlash(place))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

// foundInTrash walks a disk's trash as a rebuild does, and gives each entry it finds as the catalog lists it, by its
// place in the trash.
func (b *bench) foundInTrash(id string) map[string]catalog.FoundTrash {
	b.t.Helper()
	i := slices.IndexFunc(b.config.Disks, func(d config.Disk) bool { return d.ID == id })
	if i < 0 {
		b.t.Fatalf("no disk %s", id)
	}
	d := &b.config.Disks[i]
	handle, err := ops.Open(b, d, 0)
	if err != nil {
		b.t.Fatal(err)
	}
	defer handle.Close()
	found, err := handle.FoundTrash(func(place, why string) { b.t.Errorf("%s: %s left out (%s)", id, place, why) }, watch.LimitsOf(b.config, d).Own())
	if err != nil {
		b.t.Fatal(err)
	}
	out := make(map[string]catalog.FoundTrash, len(found))
	for i := range found {
		e := &found[i]
		out[e.TrashPath] = catalog.FoundTrash{OpID: e.OpID, Chunks: e.Chunks, Path: e.Path, TrashPath: e.TrashPath, Size: e.Size,
			FileKey: e.FileKey, MtimeNS: e.MtimeNS, DeletedNS: b.Now(), ExpiresNS: b.Now() + 30*86400e9}
	}
	return out
}

// An entry a rebuild listed again under an id the catalog gave, not the one its folder gives, is renumbered: nothing
// says how it stands among the other entries of its path, which it comes after by operation, so a restore never takes
// it for the newest of its path while an entry of that path that is not renumbered is there, and takes the last of them
// by operation when every entry of the path is. Before, a restore took the last entry of a path by operation, such an
// entry whatever the others were (specs.md §9, §17.4; the maintainer's remedy (c) of 2026-12-09).
func TestARestoreTakesNoRenumberedEntryForTheNewestWhileAnotherIsThere(t *testing.T) {
	b := newBench(t)
	ctx := t.Context()
	b.plantInTrash("t1", "2026-01-01/7/x", "listed")
	b.plantInTrash("t2", "2026-01-02/7/x", "renumbered")
	b.plantInTrash("t1", "2026-01-03/7/y", "first")
	b.plantInTrash("t2", "2026-01-04/7/y", "last")
	if err := catalog.StartOpsAfter(ctx, b.db, 100); err != nil {
		t.Fatal(err)
	}
	on1, on2 := b.foundInTrash("t1"), b.foundInTrash("t2")
	if len(on1) != 2 || len(on2) != 2 {
		t.Fatalf("found %+v and %+v", on1, on2)
	}
	// t1's x keeps the id its folder gives; each other entry was given one by the catalog, as a rebuild gives one to an
	// entry whose folder's id another entry has already.
	list := func(disk, place string, id int64, found map[string]catalog.FoundTrash) {
		t.Helper()
		e := found[place]
		e.OpID = id
		if left, err := catalog.ListTrashAgain(ctx, b.db, disk, []catalog.FoundTrash{e}); err != nil || len(left) != 0 {
			t.Fatalf("%s %s: %+v, %v", disk, place, left, err)
		}
	}
	list("t1", "2026-01-01/7/x", 7, on1)
	list("t2", "2026-01-02/7/x", 101, on2)
	list("t1", "2026-01-03/7/y", 102, on1)
	list("t2", "2026-01-04/7/y", 103, on2)

	if got, _ := b.restored("x"); !slices.Equal(got, []string{OutcomeRestored}) {
		t.Fatalf("x: %v", got)
	}
	if got := b.read("t1", "x"); got != "listed" {
		t.Errorf("x on t1: %q", got)
	}
	if _, err := os.Stat(filepath.Join(b.dirs["t2"], "media", "x")); !os.IsNotExist(err) {
		t.Errorf("the renumbered entry of x went back to t2: %v", err)
	}
	if got := b.count("SELECT count(*) FROM trash WHERE op_id = 101"); got != 1 {
		t.Error("the renumbered entry of x left the trash")
	}
	if got, _ := b.restored("y"); !slices.Equal(got, []string{OutcomeRestored}) {
		t.Fatalf("y: %v", got)
	}
	if got := b.read("t2", "y"); got != "last" {
		t.Errorf("y on t2: %q", got)
	}
	if got := b.count("SELECT count(*) FROM trash WHERE op_id = 102"); got != 1 {
		t.Error("the first renumbered entry of y left the trash")
	}
}
