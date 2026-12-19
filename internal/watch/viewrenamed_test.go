package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
)

// A copy gone from a name went where the view's renames on its disk took the inode they renamed from that name: at the
// new name of one from it, or of one from a name such a rename took it to on the way, where the walk found that inode
// at a name no row holds or another file's row holds (the index); never at another inode's file, nor at a name a rename
// of another inode reached, and a chain that comes back to a name it passed ends (specs.md §21.2;
// conformance/models/README.md, flaw 78, the maintainer's remedy of 2026-12-12, "the source too").
func TestACopyGoneFromAViewRenamesOldNameWentWhereItTookItsInode(t *testing.T) {
	saved := &FoundFile{Path: "Films/a.mkv", FileKey: "21"}
	other := &FoundFile{Path: "Films/c.mkv", FileKey: "22"}
	twin := &FoundFile{Path: "Films/d.mkv", FileKey: "21"}
	twin.sameInode = saved
	index := map[string]*FoundFile{"21": twin, "22": other}
	for _, tc := range []struct {
		name    string
		renamed []ViewRename
		from    string
		want    *FoundFile
	}{
		{"no rename of the view", nil, "Films/b.mkv", nil},
		{"a rename from that name", []ViewRename{{From: "Films/b.mkv", To: "Films/a.mkv", FileKey: "21"}}, "Films/b.mkv", saved},
		{"a rename from another name", []ViewRename{{From: "Films/x.mkv", To: "Films/a.mkv", FileKey: "21"}}, "Films/b.mkv", nil},
		{"the new name holds another inode", []ViewRename{{From: "Films/b.mkv", To: "Films/c.mkv", FileKey: "21"}}, "Films/b.mkv", nil},
		{"the inode found at another name", []ViewRename{{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "21"}}, "Films/b.mkv", nil},
		{"a chain of two", []ViewRename{
			{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "21"},
			{From: "Films/e.mkv", To: "Films/a.mkv", FileKey: "21"},
		}, "Films/b.mkv", saved},
		{"a chain past a name it passed", []ViewRename{
			{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "21"},
			{From: "Films/e.mkv", To: "Films/b.mkv", FileKey: "21"},
			{From: "Films/e.mkv", To: "Films/f.mkv", FileKey: "21"},
			{From: "Films/f.mkv", To: "Films/a.mkv", FileKey: "21"},
		}, "Films/b.mkv", saved},
		{"a chain back to a name it passed", []ViewRename{
			{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "21"},
			{From: "Films/e.mkv", To: "Films/b.mkv", FileKey: "21"},
		}, "Films/b.mkv", nil},
		{"the second of two renames from that name", []ViewRename{
			{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "22"},
			{From: "Films/b.mkv", To: "Films/c.mkv", FileKey: "22"},
		}, "Films/b.mkv", other},
	} {
		for i := range tc.renamed {
			tc.renamed[i].ID = int64(i + 1)
		}
		c := &compared{viewRenamed: renamedFrom(tc.renamed)}
		if got := c.viaView(index, tc.from, "11"); got != tc.want {
			t.Errorf("%s: went to %+v, want %+v", tc.name, got, tc.want)
		}
	}
	if renamedFrom(nil) != nil {
		t.Errorf("no rename of the view gives a map")
	}
}

// A copy the view sent to the trash went nowhere else: a rename the view made later from its name carried the file that
// took that name, whether the trash names the inode of the copy's row or what the view found at the name, at the name
// the row holds as at one an earlier rename of the view took the copy to; a rename made before the copy got to a name
// carried another too (specs.md §15.12, §21.2; conformance/models/README.md, flaw 113, the maintainer's remedy of
// 2026-12-19, "trashed claims no name").
func TestACopyTheViewSentToTheTrashFollowsNoLaterRename(t *testing.T) {
	later := &FoundFile{Path: "Films/x.mkv", FileKey: "31"}
	index := map[string]*FoundFile{"31": later}
	onto := ViewRename{ID: 5, From: "Films/b.mkv", To: "Films/x.mkv", FileKey: "31"}
	for _, tc := range []struct {
		name    string
		renamed []ViewRename
		trashed []ViewTrash
		key     string
		want    *FoundFile
	}{
		{"its inode, at its name", []ViewRename{onto}, []ViewTrash{{ID: 4, Path: "Films/b.mkv", FileKey: "11"}}, "11", nil},
		{"its inode, moved directly before", []ViewRename{onto}, []ViewTrash{{ID: 4, Path: "Films/q.mkv", FileKey: "11"}}, "11", nil},
		{"another inode at its name, saved directly before", []ViewRename{onto}, []ViewTrash{{ID: 4, Path: "Films/b.mkv", FileKey: "12"}}, "11", nil},
		{"a row with no inode", []ViewRename{onto}, []ViewTrash{{ID: 4, Path: "Films/b.mkv", FileKey: "12"}}, "", nil},
		{"sent from its name after the rename", []ViewRename{onto}, []ViewTrash{{ID: 6, Path: "Films/b.mkv", FileKey: "12"}}, "11", later},
		{"another name's copy", []ViewRename{onto}, []ViewTrash{{ID: 4, Path: "Films/c.mkv", FileKey: "12"}}, "11", later},
		{"a row with no inode, and a trash that names none", []ViewRename{onto}, []ViewTrash{{ID: 4, Path: "Films/c.mkv"}}, "", later},
		{"sent from the name a rename took it to", []ViewRename{
			{ID: 1, From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "12"},
			{ID: 3, From: "Films/e.mkv", To: "Films/x.mkv", FileKey: "31"},
		}, []ViewTrash{{ID: 2, Path: "Films/e.mkv", FileKey: "12"}}, "11", nil},
		{"sent from that name before it got there", []ViewRename{
			{ID: 2, From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "31"},
			{ID: 3, From: "Films/e.mkv", To: "Films/x.mkv", FileKey: "31"},
		}, []ViewTrash{{ID: 1, Path: "Films/e.mkv", FileKey: "12"}}, "11", later},
		{"sent there by the very rename that took it there", []ViewRename{
			{ID: 2, From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "31"},
			{ID: 3, From: "Films/e.mkv", To: "Films/x.mkv", FileKey: "31"},
		}, []ViewTrash{{ID: 2, Path: "Films/e.mkv", FileKey: "12"}}, "11", later},
		{"a rename from that name before it got there", []ViewRename{
			{ID: 1, From: "Films/e.mkv", To: "Films/x.mkv", FileKey: "31"},
			{ID: 2, From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "12"},
		}, nil, "11", nil},
		{"a second way past the trash", []ViewRename{
			{ID: 1, From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "12"},
			{ID: 3, From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "31"},
			{ID: 4, From: "Films/e.mkv", To: "Films/x.mkv", FileKey: "31"},
		}, []ViewTrash{{ID: 2, Path: "Films/e.mkv", FileKey: "12"}}, "11", later},
	} {
		c := &compared{viewRenamed: renamedFrom(tc.renamed), viewTrashed: tc.trashed}
		if got := c.viaView(index, "Films/b.mkv", tc.key); got != tc.want {
			t.Errorf("%s: went to %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// A walk that finds a copy gone from a name the view renamed, its row's inode nowhere, as a program saved the file at
// that name directly before the view renamed it, finds it moved where the view's rename took the inode it renamed
// (specs.md §21.2; flaw 78, "the source too").
func TestAWalkFindsACopySavedThenRenamedByTheViewMoved(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, d := range []string{"t1", "t2"} {
		b.write(d, "Films/b.mkv", "film")
	}
	b.scan(Options{})
	// Saved directly at its name, another inode, then renamed by the view.
	full := filepath.Join(b.media("t1"), "Films")
	if err := os.Remove(filepath.Join(full, "b.mkv")); err != nil {
		t.Fatal(err)
	}
	b.write("t1", "Films/b.mkv", "film, saved")
	if err := os.Rename(filepath.Join(full, "b.mkv"), filepath.Join(full, "a.mkv")); err != nil {
		t.Fatal(err)
	}
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(full, "a.mkv"), &st); err != nil {
		t.Fatal(err)
	}
	verdicts, err := disks.CheckAll(t.Context(), b, b.config.Disks)
	if err != nil {
		t.Fatal(err)
	}
	look := &Look{Write: true, ViewRenamed: []ViewRename{{ID: 1, From: "Films/b.mkv", To: "Films/a.mkv", FileKey: fmt.Sprint(st.Ino)}}}
	r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, look)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Moved, MovedCopy{Path: "Films/b.mkv", To: "Films/a.mkv"}) {
		t.Errorf("moved %+v, absent %q: want Films/b.mkv moved to Films/a.mkv", r.Moved, r.Absent)
	}
}
