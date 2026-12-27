package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/solver"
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

// A rename of the view of an inode the row of another copy of the disk holds, away from its name, carried that copy: the
// copy gone from that rename's old name was overwritten there, and follows none of it (specs.md §21.2;
// conformance/models/README.md, flaw 159, the maintainer's remedy of 2026-12-22, "by the inode").
func TestACopyFollowsNoViewRenameOfAnInodeAnotherRowHolds(t *testing.T) {
	moved := &FoundFile{Path: "Films/h.mkv", FileKey: "21"}
	index := map[string]*FoundFile{"21": moved}
	renamed := []ViewRename{{ID: 1, From: "Shows/B/h.mkv", To: "Films/h.mkv", FileKey: "21"}}
	for _, tc := range []struct {
		name string
		open map[string]bool
		key  string
		want *FoundFile
	}{
		{"no other row holds it", map[string]bool{"11": true}, "11", moved},
		{"another row holds it", map[string]bool{"11": true, "21": true}, "11", nil},
		{"the copy's own row holds it", map[string]bool{"21": true}, "21", moved},
	} {
		c := &compared{viewRenamed: renamedFrom(renamed), openKeys: tc.open}
		if got := c.viaView(index, "Shows/B/h.mkv", tc.key); got != tc.want {
			t.Errorf("%s: went to %+v, want %+v", tc.name, got, tc.want)
		}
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

// What the view sent to the trash at a name is that name's copy only while nothing says otherwise: a copy a user moved
// from there directly, before another was saved at its name and deleted through the view, is moved; and a row that holds
// no inode is none whose inode the journal does not say (specs.md §15.12; flaw 116).
func TestACopyMovedFromANameTheViewEmptiedSinceIsMoved(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "Films/b.mkv", "film")
	b.scan(Options{})
	films := filepath.Join(b.media("t1"), "Films")
	if err := os.Rename(filepath.Join(films, "b.mkv"), filepath.Join(films, "c.mkv")); err != nil {
		t.Fatal(err)
	}
	verdicts, err := disks.CheckAll(t.Context(), b, b.config.Disks)
	if err != nil {
		t.Fatal(err)
	}
	look := &Look{Write: true, ViewTrashed: []ViewTrash{{ID: 1, Path: "Films/b.mkv", FileKey: "1"}}}
	r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, look)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Seen) != 1 || r.Seen[0].Verdict != solver.VerdictMoved || r.Seen[0].Target != "Films/c.mkv" || len(r.Absent) != 0 {
		t.Errorf("seen %+v, absent %q, want the copy moved to Films/c.mkv", r.Seen, r.Absent)
	}
	c := &compared{viewTrashed: []ViewTrash{{ID: 1, Path: "Films/q.mkv"}}}
	if c.trashedByView(&knownRow{path: "Films/b.mkv"}) {
		t.Error("a row with no inode was taken for a copy whose inode the journal does not say")
	}
	if (&compared{viewTrashed: []ViewTrash{{ID: 1, Path: "Films/q.mkv", Planned: true}}}).halfTrashed("") {
		t.Error("a row with no inode was taken for a copy an operation under way sent to the trash with none in its journal")
	}
}

// A copy whose name holds a folder, or a symbolic link, is gone when the view sent it to the trash, by its row's inode or
// by its name, as one a program saved there directly before; otherwise it is replaced, which is only reported, as nothing
// says whether the file went elsewhere (specs.md §15.4, §15.12; conformance/models/README.md, flaw 116, the maintainer's
// remedy of 2026-12-19, "deleted, then replaced").
func TestACopyTheViewSentToTheTrashIsGoneWhateverIsAtItsNameSince(t *testing.T) {
	for _, tc := range []struct {
		name  string
		trash func(inode string) []ViewTrash
		file  bool
		gone  bool
	}{
		{"its inode", func(inode string) []ViewTrash { return []ViewTrash{{ID: 1, Path: "Films/q.mkv", FileKey: inode}} }, false, true},
		{"its name", func(string) []ViewTrash { return []ViewTrash{{ID: 1, Path: "Films/b.mkv", FileKey: "1"}} }, false, true},
		{"another copy", func(string) []ViewTrash { return []ViewTrash{{ID: 1, Path: "Films/q.mkv", FileKey: "1"}} }, false, false},
		{"none", func(string) []ViewTrash { return nil }, false, false},
		{"its name, another file there since", func(string) []ViewTrash { return []ViewTrash{{ID: 1, Path: "Films/b.mkv", FileKey: "1"}} }, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1")
			b.write("t1", "Films/b.mkv", "film")
			b.scan(Options{})
			full := filepath.Join(b.media("t1"), "Films", "b.mkv")
			var st syscall.Stat_t
			if err := syscall.Stat(full, &st); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(full); err != nil {
				t.Fatal(err)
			}
			if tc.file {
				b.write("t1", "Films/b.mkv", "another film")
			} else if err := os.Mkdir(full, 0o755); err != nil {
				t.Fatal(err)
			}
			verdicts, err := disks.CheckAll(t.Context(), b, b.config.Disks)
			if err != nil {
				t.Fatal(err)
			}
			look := &Look{Write: true, ViewTrashed: tc.trash(fmt.Sprint(st.Ino))}
			r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, look)
			if err != nil {
				t.Fatal(err)
			}
			if absent, changed := slices.Contains(r.Absent, "Films/b.mkv"), slices.Contains(r.Changed, "Films/b.mkv"); absent != tc.gone || changed == tc.gone {
				t.Errorf("absent %q, changed %q: want it gone %v", r.Absent, r.Changed, tc.gone)
			}
		})
	}
}

// A copy an operation of the view left planned or under way sent to the trash, whose row is at the name an earlier
// rename of the view took it from, says nothing yet, whether that name holds nothing or another file since: only that
// operation can say whether it goes. Once the operation is done, or of another copy, the look says what it finds
// (specs.md §15.12; conformance/models/README.md, flaw 45, a gap in its rule).
func TestACopySentToTheTrashByAnOperationOfTheViewUnderWaySaysNothing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		planned   bool
		same      bool
		file      bool
		noInode   bool
		wantGone  bool
		wantOther bool
	}{
		{"under way, nothing at its name", true, true, false, false, false, false},
		{"under way, another file at its name", true, true, true, false, false, false},
		{"done, nothing at its name", false, true, false, false, true, false},
		{"done, another file at its name", false, true, true, false, false, true},
		{"under way, another copy's", true, false, false, false, true, false},
		{"under way, its inode unknown", true, false, false, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1")
			b.write("t1", "Films/b.mkv", "film")
			b.scan(Options{})
			full := filepath.Join(b.media("t1"), "Films", "b.mkv")
			var st syscall.Stat_t
			if err := syscall.Stat(full, &st); err != nil {
				t.Fatal(err)
			}
			// Kept elsewhere on the disk, as in its trash, so that no new file takes its inode.
			if err := os.Rename(full, filepath.Join(filepath.Dir(b.media("t1")), "sent")); err != nil {
				t.Fatal(err)
			}
			if tc.file {
				b.write("t1", "Films/b.mkv", "another film")
			}
			key := "1"
			if tc.same {
				key = fmt.Sprint(st.Ino)
			}
			if tc.noInode {
				key = ""
				if _, err := b.db.ExecContext(t.Context(), "UPDATE copies SET file_key = NULL"); err != nil {
					t.Fatal(err)
				}
			}
			verdicts, err := disks.CheckAll(t.Context(), b, b.config.Disks)
			if err != nil {
				t.Fatal(err)
			}
			look := &Look{Write: true, ViewTrashed: []ViewTrash{{ID: 2, Path: "Shows/b.mkv", FileKey: key, Planned: tc.planned}}}
			r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, look)
			if err != nil {
				t.Fatal(err)
			}
			if gone, other := slices.Contains(r.Absent, "Films/b.mkv"), slices.Contains(r.Changed, "Films/b.mkv"); gone != tc.wantGone || other != tc.wantOther {
				t.Errorf("absent %q, changed %q, seen %+v: want it gone %v, changed %v", r.Absent, r.Changed, r.Seen, tc.wantGone, tc.wantOther)
			}
		})
	}
}

func TestARowWithNoInodeWentWithTheFileTheViewRenamedFromItsName(t *testing.T) {
	const f, z = "Films/f.mkv", "Shows/z.mkv"
	for _, tc := range []struct {
		name    string
		key     string
		renamed []ViewRename
		trashed ViewTrash
		open    map[string]bool
		went    bool
	}{
		{"renamed, then sent to the trash", "", []ViewRename{{ID: 1, From: f, To: z, FileKey: "7"}}, ViewTrash{ID: 2, Path: z, FileKey: "7"}, nil, true},
		{"renamed on, then sent to the trash", "", []ViewRename{{ID: 1, From: f, To: "Shows/a.mkv", FileKey: "7"}, {ID: 2, From: "Shows/a.mkv", To: z, FileKey: "7"}}, ViewTrash{ID: 3, Path: z, FileKey: "7"}, nil, true},
		{"a row that says another inode", "8", []ViewRename{{ID: 1, From: f, To: z, FileKey: "7"}}, ViewTrash{ID: 2, Path: z, FileKey: "7"}, nil, false},
		{"another file sent to the trash", "", []ViewRename{{ID: 1, From: f, To: z, FileKey: "7"}}, ViewTrash{ID: 2, Path: z, FileKey: "9"}, nil, false},
		{"sent to the trash before the rename", "", []ViewRename{{ID: 2, From: f, To: z, FileKey: "7"}}, ViewTrash{ID: 1, Path: z, FileKey: "7"}, nil, false},
		{"by the rename itself", "", []ViewRename{{ID: 2, From: f, To: z, FileKey: "7"}}, ViewTrash{ID: 2, Path: z, FileKey: "7"}, nil, false},
		{"renamed from another name", "", []ViewRename{{ID: 1, From: "Films/g.mkv", To: z, FileKey: "7"}}, ViewTrash{ID: 2, Path: z, FileKey: "7"}, nil, false},
		{"the file of another row", "", []ViewRename{{ID: 1, From: f, To: z, FileKey: "7"}}, ViewTrash{ID: 2, Path: z, FileKey: "7"}, map[string]bool{"7": true}, false},
		{"no inode in the journal", "", []ViewRename{{ID: 1, From: f, To: z}}, ViewTrash{ID: 2, Path: z}, nil, false},
	} {
		c := &compared{viewRenamed: renamedFrom(tc.renamed), viewTrashed: []ViewTrash{tc.trashed}, openKeys: tc.open}
		if got := c.trashedByView(&knownRow{path: f, fileKey: tc.key}); got != tc.went {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
