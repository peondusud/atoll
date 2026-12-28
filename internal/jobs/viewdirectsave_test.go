package jobs

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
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

// A file saved directly on the disk whose copy the view presents, as a new version renamed onto its own name, then
// renamed through the view before any pass recorded the save, with deletes.direct = "restore", onto another file's
// name (a replacement) and onto a free name. The copy gone from the old name holds an inode no row records, and the
// view's operation renamed that inode: the walk finds the copy moved where the operation took it, whatever inode its
// row holds, a rename that carried an edit. The rename is followed on the other disk, the new version copied there
// once its change is settle old, the old version going to that disk's trash, and the view's operation is taken in
// (specs.md §21.2; conformance/models/README.md, flaw 78, the maintainer's remedy of 2026-12-12, "the source too").
// Before, the copy read as removed directly and was made again from the other disk, the operation never taken in, and
// the view presented nothing at a name both disks held, for good.
func TestARenameThroughTheViewOfASourceSavedDirectlySettles(t *testing.T) {
	for _, onto := range []bool{true, false} {
		name := "onto a free name"
		if onto {
			name = "onto another file"
		}
		t.Run(name, func(t *testing.T) {
			b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/b.mkv", "the other film")
				if onto {
					b.write(id, "Films/a.mkv", "x")
				}
			}
			b.scan(true)
			b.lookedOnItsClock()
			disk := b.presented("Films/b.mkv")
			other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
			b.write(disk, "Films/b.mkv.part", "a new version of the other film")
			b.rename(disk, "Films/b.mkv.part", "Films/b.mkv")
			if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			// The bench's clock starts on 2026-01-01, and a file's change time is the machine's: the edit the rename
			// carried is decided once its change time is settle old.
			b.now = max(b.now, b.ctimeOf(disk, "Films/a.mkv")+settleNS)
			b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "Films/a.mkv"); got != "a new version of the other film" {
					t.Errorf("%s holds at a.mkv %q", id, got)
				}
				if got := b.readMedia(id, "Films/b.mkv"); got != "absent" {
					t.Errorf("%s still holds b.mkv: %q", id, got)
				}
			}
			if got := b.contentAnywhere("the other film"); len(got) != 1 || !strings.HasPrefix(got[0], other+":") || !strings.Contains(got[0], "/trash/") {
				t.Errorf("the old version is at %v, not in %s's trash alone", got, other)
			}
		})
	}
}

// The renames a walk of a disk reads its copies against: the view's renames and replacements of files on that disk,
// done and not taken in, with the inode each renamed, in the order of their ids (flaw 78). A planned one may never be
// made; a folder's, a deletion's or a move's names no file's inode; another disk's renamed nothing there; one with no
// inode journaled names nothing to find.
func TestTheViewsRenamesAWalkReadsAreItsFilesDoneOnThatDisk(t *testing.T) {
	p := &pass{viewOps: []catalog.ViewOp{
		{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "a", Path2: "b", FileKey: "11", State: catalog.OpDone},
		{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "c", Path2: "d", FileKey: "12", State: catalog.OpPlanned},
		{ID: 3, Kind: catalog.ViewReplace, Disk: "t1", Path: "e", Path2: "f", FileKey: "13", State: catalog.OpDone},
		{ID: 4, Kind: catalog.ViewRename, Disk: "t1", Path: "g", Path2: "h", Folder: true, FileKey: "14", State: catalog.OpDone},
		{ID: 5, Kind: catalog.ViewRename, Disk: "t2", Path: "i", Path2: "j", FileKey: "15", State: catalog.OpDone},
		{ID: 6, Kind: catalog.ViewUnlink, Disk: "t1", Path: "k", FileKey: "16", State: catalog.OpDone},
		{ID: 7, Kind: catalog.ViewRename, Disk: "t1", Path: "l", Path2: "m", State: catalog.OpDone},
		{ID: 8, Kind: catalog.ViewMove, Disk: "t1", Path: "n", Path2: "o", FileKey: "18", State: catalog.OpDone},
	}}
	want := []watch.ViewRename{{ID: 1, From: "a", To: "b", FileKey: "11"}, {ID: 3, From: "e", To: "f", FileKey: "13"}}
	if got := p.viewRenamedOn("t1"); !slices.Equal(got, want) {
		t.Errorf("t1: %+v, want %+v", got, want)
	}
	if got := p.viewRenamedOn("t3"); got != nil {
		t.Errorf("a disk the view renamed nothing on: %+v", got)
	}
}

// What the view sent to the trash, read from its operations no pass has taken in: the inode of a deletion's copy and of
// the one a replacement found at its new name, on the disk of its trash; and, once the operation is done, that name on
// that disk, whatever inode a copy's row there holds (flaw 75). A planned operation names no place, a walk waiting
// there; nor does a move left on a full disk, nor an operation that journaled no trash, each read past to the
// operations after it.
func TestWhatTheViewSentToTheTrashIsReadByInodeAndByName(t *testing.T) {
	open := []catalog.ViewOp{
		{ID: 1, Kind: catalog.ViewMove, Disk: "t1", Path: "e", FileKey: "15", OpID: 1, State: catalog.OpDone},
		{ID: 2, Kind: catalog.ViewUnlink, Disk: "t1", Path: "f", FileKey: "16", State: catalog.OpDone},
		{ID: 3, Kind: catalog.ViewUnlink, Disk: "t1", Path: "a", FileKey: "11", OpID: 3, State: catalog.OpDone, AtNS: 30},
		{ID: 4, Kind: catalog.ViewUnlink, Disk: "t2", Path: "b", FileKey: "12", OpID: 4, State: catalog.OpPlanned, AtNS: 40},
		{ID: 5, Kind: catalog.ViewReplace, Disk: "t1", Path: "c", Path2: "d", FileKey: "13", OpID: 5, OpKind: catalog.OpTrash, OpFileKey: "14", OpDisk: "t2", State: catalog.OpDone, AtNS: 50},
	}
	byKey, byName := throughViewOf(open)
	if want := map[string]int64{"t1\x0011": 30, "t2\x0012": 40, "t2\x0014": 50}; !maps.Equal(byKey, want) {
		t.Errorf("by inode %v, want %v", byKey, want)
	}
	if want := map[string]int64{"t1\x00a": 30, "t2\x00d": 50}; !maps.Equal(byName, want) {
		t.Errorf("by name %v, want %v", byName, want)
	}
	p := &pass{throughView: byKey, trashedAt: byName, viewOps: open}
	if got, want := p.viewTrashedOn("t2"), []watch.ViewTrash{{ID: 4, Path: "b", FileKey: "12", Planned: true}, {ID: 5, Path: "d", FileKey: "14"}}; !slices.Equal(got, want) {
		t.Errorf("sent to t2's trash %+v, want %+v", got, want)
	}
	if got, want := p.viewTrashedOn("t1"), []watch.ViewTrash{{ID: 3, Path: "a", FileKey: "11"}}; !slices.Equal(got, want) {
		t.Errorf("sent to t1's trash %+v, want %+v", got, want)
	}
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
		if _, got := p.viewGone(tc.disk, tc.key, tc.place); got != tc.want {
			t.Errorf("a copy on %s, inode %q, at %q: through the view %v, want %v", tc.disk, tc.key, tc.place, got, tc.want)
		}
	}
}

// When the view deleted a copy is the last time it sent one there by its inode or its name, whichever came last; a copy
// the catalog first saw after that was made since (specs.md §15.12; conformance/models/README.md, observation 28).
func TestWhenTheViewSentACopyToTheTrash(t *testing.T) {
	unlink := func(id int64, key, path string, at int64) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewUnlink, Disk: "t1", Path: path, FileKey: key, OpID: id, State: catalog.OpDone, AtNS: at}
	}
	p := &pass{}
	// The clock was set back between the two at b: the latest time stands, whatever the order of the ids.
	p.throughView, p.trashedAt = throughViewOf([]catalog.ViewOp{unlink(1, "11", "a", 10), unlink(2, "12", "b", 25), unlink(3, "13", "b", 20), unlink(4, "11", "c", 5)})
	for _, tc := range []struct {
		key, place string
		at         int64
		went       bool
	}{
		{"11", "a", 10, true},
		{"11", "b", 25, true},
		{"12", "c", 25, true},
		{"", "b", 25, true},
		{"11", "d", 10, true},
		{"99", "c", 5, true},
		{"99", "d", 0, false},
	} {
		if at, went := p.viewGone("t1", tc.key, tc.place); at != tc.at || went != tc.went {
			t.Errorf("inode %q at %q: %d, %v, want %d, %v", tc.key, tc.place, at, went, tc.at, tc.went)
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
		p.trashedAt = map[string]int64{"t1\x00" + tc.trashed: 1}
		file := p.propFile(f, "", nil)
		if got := file.Copies[0].ThroughView; got != tc.want {
			t.Errorf("a copy sitting at %s, the view having sent one to the trash at %s: through the view %v, want %v", old, tc.trashed, got, tc.want)
		}
	}
}
