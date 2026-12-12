package jobs

import (
	"maps"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// viewSettled says what holds once the passes after an operation of the view have run: no operation of the view is left
// open, the view presents each name where a disk holds a file and nowhere else, as plain mergerfs would at that point,
// and one more pass has nothing to do.
func (b *bench) viewSettled(t *testing.T, names ...string) {
	t.Helper()
	for range 2 {
		b.settle()
		b.now += settleNS + 60_000_000_000
	}
	b.scan(true)
	for range 2 {
		b.settle()
		b.now += settleNS + 60_000_000_000
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
	}
	for _, name := range names {
		held := b.readMedia("t1", name) != "absent" || b.readMedia("t2", name) != "absent"
		if from := b.presented(name); held != (from != "") {
			t.Errorf("%s: t1 holds %q, t2 holds %q, and the view presents it from %q", name, b.readMedia("t1", name), b.readMedia("t2", name), from)
		}
	}
	out := b.pass()
	if len(out.Decisions) != 0 || len(out.Operations) != 0 {
		t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
	}
}

// A file saved directly on the disk whose copy the view presents, beside the name and renamed onto it, then deleted
// through the view before any pass recorded the save, with deletes.direct = "restore": the view sends what it finds at
// the name to the trash, the new version's inode, and the pass takes the copy gone from that name for the view's own,
// whatever inode its row holds; the deletion propagates, and the view's operation is taken in (specs.md §21.2;
// conformance/models/README.md, flaw 75, the maintainer's remedy of 2026-12-11, "the name too"). Before, the copy read
// as removed directly and was made again from the other disk, the operation never taken in, and the view presented
// nothing at a name both disks held, for good.
func TestADeletionThroughTheViewOfACopySavedDirectlySettles(t *testing.T) {
	b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2")
	b.write("t1", "Films/a.mkv", "x")
	b.write("t2", "Films/a.mkv", "x")
	b.scan(true)
	disk := b.presented("Films/a.mkv")
	b.write(disk, "Films/a.mkv.part", "a new version")
	b.rename(disk, "Films/a.mkv.part", "Films/a.mkv")
	if err := b.viewOf().Unlink(t.Context(), "Films/a.mkv", viewer); err != nil {
		t.Fatal(err)
	}
	b.viewSettled(t, "Films/a.mkv")
}

// The same save, then another file renamed through the view onto that name: the copy the replacement found there went
// through the view, and the file replaced is deleted on the other disk too, the file renamed there (flaw 75). Before,
// the other disk kept the file replaced at that name and the file renamed at its old one, a replica of the old version
// was tried at each pass and ended in a conflict, and the view presented nothing at the old name the other disk held.
func TestAReplacementThroughTheViewOfACopySavedDirectlySettles(t *testing.T) {
	b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/a.mkv", "x")
		b.write(id, "Films/b.mkv", "the other film")
	}
	b.scan(true)
	disk := b.presented("Films/a.mkv")
	b.write(disk, "Films/a.mkv.part", "a new version")
	b.rename(disk, "Films/a.mkv.part", "Films/a.mkv")
	if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
}

// What the view sent to the trash, read from its operations no pass has taken in: the inode of a deletion's copy and of
// the one a replacement found at its new name, on the disk of its trash; and, once the operation is done, that name on
// that disk, whatever inode a copy's row there holds (flaw 75). A planned operation names no place, a walk waiting
// there; nor does a move left on a full disk, nor an operation that journaled no trash.
func TestWhatTheViewSentToTheTrashIsReadByInodeAndByName(t *testing.T) {
	open := []catalog.ViewOp{
		{ID: 1, Kind: catalog.ViewUnlink, Disk: "t1", Path: "a", FileKey: "11", OpID: 1, State: catalog.OpDone},
		{ID: 2, Kind: catalog.ViewUnlink, Disk: "t2", Path: "b", FileKey: "12", OpID: 2, State: catalog.OpPlanned},
		{ID: 3, Kind: catalog.ViewReplace, Disk: "t1", Path: "c", Path2: "d", FileKey: "13", OpID: 3, OpKind: catalog.OpTrash, OpFileKey: "14", OpDisk: "t2", State: catalog.OpDone},
		{ID: 4, Kind: catalog.ViewMove, Disk: "t1", Path: "e", FileKey: "15", OpID: 4, State: catalog.OpDone},
		{ID: 5, Kind: catalog.ViewUnlink, Disk: "t1", Path: "f", FileKey: "16", State: catalog.OpDone},
	}
	byKey, byName := throughViewOf(open)
	if want := map[string]bool{"t1\x0011": true, "t2\x0012": true, "t2\x0014": true}; !maps.Equal(byKey, want) {
		t.Errorf("by inode %v, want %v", byKey, want)
	}
	if want := map[string]bool{"t1\x00a": true, "t2\x00d": true}; !maps.Equal(byName, want) {
		t.Errorf("by name %v, want %v", byName, want)
	}
	p := &pass{throughView: byKey, trashedAt: byName}
	for _, tc := range []struct {
		disk, key, place string
		want             bool
	}{
		{"t1", "11", "elsewhere", true},
		{"t1", "99", "a", true},
		{"t1", "", "a", true},
		{"t2", "99", "a", false},
		{"t1", "", "elsewhere", false},
		{"t2", "99", "b", false},
		{"t2", "12", "b", true},
		{"t2", "99", "d", true},
		{"t1", "99", "d", false},
		{"t1", "99", "e", false},
	} {
		if got := p.wentThroughView(tc.disk, tc.key, tc.place); got != tc.want {
			t.Errorf("a copy on %s, inode %q, at %q: through the view %v, want %v", tc.disk, tc.key, tc.place, got, tc.want)
		}
	}
}

// The name a copy is read at against the view's names is where it sits on its disk: its row's old path while it has
// not followed its file's rename. Such a copy the view never presents (view.Presentable), so a name of the view's at
// its file's path on that disk sent another copy to the trash, not this one; a copy gone from the old path where the
// view sent one went through the view (flaw 75).
func TestACopyIsReadAgainstTheViewsNamesWhereItSits(t *testing.T) {
	b := newBench(t, "t1", "t2")
	p := unitPass(t, b, nil)
	old := "Films/old.mkv"
	f := &catalog.FileRow{ID: 1, Path: "Films/new.mkv", State: "ok", Copies: []catalog.CopyRow{{Disk: "t1", State: "ok", OldPath: &old}}}
	for _, tc := range []struct {
		trashed string
		want    bool
	}{
		{"Films/new.mkv", false},
		{"Films/old.mkv", true},
	} {
		p.trashedAt = map[string]bool{"t1\x00" + tc.trashed: true}
		file := p.propFile(f, "", nil)
		if got := file.Copies[0].ThroughView; got != tc.want {
			t.Errorf("a copy sitting at %s, the view having sent one to the trash at %s: through the view %v, want %v", old, tc.trashed, got, tc.want)
		}
	}
}
