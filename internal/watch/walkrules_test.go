package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/solver"
)

func (b *bench) at(disk, path string) string { return filepath.Join(b.media(disk), path) }

func (b *bench) move(disk, from, to string) {
	b.t.Helper()
	if err := os.Rename(b.at(disk, from), b.at(disk, to)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) remove(disk, path string) {
	b.t.Helper()
	if err := os.Remove(b.at(disk, path)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) saveAt(disk, path, text string) {
	b.t.Helper()
	b.write(disk, path+".new", text)
	b.move(disk, path+".new", path)
}

func (b *bench) inodeAt(disk, path string) string {
	b.t.Helper()
	var st syscall.Stat_t
	if err := syscall.Stat(b.at(disk, path), &st); err != nil {
		b.t.Fatal(err)
	}
	return fmt.Sprint(st.Ino)
}

func (b *bench) looked(disk int, look *Look) *Report {
	b.t.Helper()
	verdicts, err := disks.CheckAll(b.t.Context(), b, b.config.Disks)
	if err != nil {
		b.t.Fatal(err)
	}
	r, err := LookAtDisk(b.t.Context(), b.db, b.config, b, &b.config.Disks[disk], verdicts[disk], b.now, look)
	if err != nil {
		b.t.Fatal(err)
	}
	return r
}

func TestOnlyACacheCopyIsReadBeforeItGoes(t *testing.T) {
	list := []solver.Disk{{ID: "t1", Role: solver.RoleData}, {ID: "c1", Role: solver.RoleCache}}
	for _, tc := range []struct {
		name           string
		data, cache    bool
		unread         bool
		wantData, want bool
	}{
		{"both read", false, false, false, false, false},
		{"the data disk's unread", true, false, false, true, false},
		{"the cache's unread", false, true, true, false, false},
		{"both unread", true, true, true, true, false},
	} {
		f := &solver.File{Copies: []solver.Copy{{Disk: "t1", Unverified: tc.data}, {Disk: "c1", Unverified: tc.cache}}}
		out, unread := cacheCopiesRead(f, list)
		if unread != tc.unread || out.Copies[0].Unverified != tc.wantData || out.Copies[1].Unverified != tc.want {
			t.Errorf("%s: %+v, unread %v", tc.name, out.Copies, unread)
		}
		if f.Copies[1].Unverified != tc.cache {
			t.Errorf("%s: the file given changed", tc.name)
		}
	}
}

func TestARenameOfTheViewPassedOverHidesNoOtherOne(t *testing.T) {
	const b, e, h, x = "Films/b.mkv", "Films/e.mkv", "Films/h.mkv", "Films/x.mkv"
	went := &FoundFile{Path: x, FileKey: "31"}
	index := map[string]*FoundFile{"31": went, "21": {Path: h, FileKey: "21"}}
	for _, tc := range []struct {
		name    string
		renamed []ViewRename
	}{
		{"one from before the copy got there", []ViewRename{
			{ID: 1, From: e, To: "Films/q.mkv", FileKey: "41"}, {ID: 2, From: b, To: e, FileKey: "31"}, {ID: 3, From: e, To: x, FileKey: "31"},
		}},
		{"one of another row's copy", []ViewRename{{ID: 1, From: b, To: h, FileKey: "21"}, {ID: 2, From: b, To: x, FileKey: "31"}}},
	} {
		c := &compared{viewRenamed: renamedFrom(tc.renamed), openKeys: map[string]bool{"21": true}}
		if got := c.viaView(index, b, "11"); got != went {
			t.Errorf("%s: went to %+v, want %+v", tc.name, got, went)
		}
	}
}

func TestACopyOverwrittenDirectlyDoesNotFollowTheViewsRenameOfTheOther(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "Films/a.mkv", "film a")
	b.write("t1", "Films/b.mkv", "film b, longer")
	b.scan(Options{})
	b.move("t1", "Films/a.mkv", "Films/b.mkv")
	key := b.inodeAt("t1", "Films/b.mkv")
	b.move("t1", "Films/b.mkv", "Films/c.mkv")
	r := b.looked(0, &Look{Write: true, ViewRenamed: []ViewRename{{ID: 1, From: "Films/b.mkv", To: "Films/c.mkv", FileKey: key}}})
	if !slices.Equal(r.Moved, []MovedCopy{{Path: "Films/a.mkv", To: "Films/c.mkv"}}) || !slices.Equal(r.Absent, []string{"Films/b.mkv"}) {
		t.Errorf("moved %+v, absent %q, want a alone moved to c and b gone", r.Moved, r.Absent)
	}
}

func TestACopySavedDirectlyThenRenamedByTheViewIsMovedUnlessAFileTookItsName(t *testing.T) {
	const from, to = "Films/b.mkv", "Films/a.mkv"
	for _, tc := range []struct {
		name  string
		since func(b *bench)
		moved bool
	}{
		{"nothing at its name", func(*bench) {}, true},
		{"a folder at its name", func(b *bench) {
			if err := os.Mkdir(b.at("t1", from), 0o755); err != nil {
				b.t.Fatal(err)
			}
		}, true},
		{"a file at its name", func(b *bench) { b.write("t1", from, "another film") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1")
			b.write("t1", from, "film")
			b.scan(Options{})
			b.saveAt("t1", from, "film, saved")
			key := b.inodeAt("t1", from)
			b.move("t1", from, to)
			tc.since(b)
			r := b.looked(0, &Look{Write: true, ViewRenamed: []ViewRename{{ID: 1, From: from, To: to, FileKey: key}}})
			if moved, changed := slices.Contains(r.Moved, MovedCopy{Path: from, To: to}), slices.Contains(r.Changed, from); moved != tc.moved || changed == tc.moved {
				t.Errorf("moved %+v, changed %q, want it moved %v", r.Moved, r.Changed, tc.moved)
			}
		})
	}
}

func TestTheFileAtTheNameOfACopyThatLeftHasNoRow(t *testing.T) {
	const a, c, d, x = "Films/a.mkv", "Films/c.mkv", "Films/d.mkv", "Films/x.mkv"
	for _, tc := range []struct {
		name string
		act  func(b *bench)
		want []string
	}{
		{"nothing changed", func(*bench) {}, nil},
		{"moved, nothing there since", func(b *bench) { b.move("t1", a, x) }, nil},
		{"moved, another file there since", func(b *bench) { b.move("t1", a, x); b.write("t1", a, "another film") }, []string{a}},
		{"replaced", func(b *bench) { b.saveAt("t1", a, "another film") }, nil},
		{"two that took each other's name", func(b *bench) { b.move("t1", a, x); b.move("t1", d, a); b.move("t1", x, d) }, nil},
		{"moved under two rows, another file there since", func(b *bench) {
			b.remove("t1", c)
			b.move("t1", a, x)
			b.write("t1", a, "another film")
		}, []string{a}},
		{"overwritten by a file of two rows", func(b *bench) { b.remove("t1", c); b.move("t1", a, d) }, []string{d}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1")
			b.write("t1", a, "film a")
			b.write("t1", d, "film d, longer")
			if err := os.Link(b.at("t1", a), b.at("t1", c)); err != nil {
				t.Fatal(err)
			}
			if tc.name == "moved, another file there since" || tc.name == "two that took each other's name" {
				b.remove("t1", c)
			}
			b.scan(Options{})
			tc.act(b)
			if r := b.looked(0, &Look{Write: true}); !slices.Equal(r.NoRow, tc.want) {
				t.Errorf("no row for %q, want %q; %+v", r.NoRow, tc.want, r.Seen)
			}
		})
	}
}

func TestAFileLeftWithNoRowIsNotCountedNew(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "Films/b.mkv", "film")
	b.scan(Options{})
	if _, err := b.db.ExecContext(t.Context(), `INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, state, at_ns)
		VALUES ('rename', 't2', CAST('Films/b.mkv' AS BLOB), CAST('Films/c.mkv' AS BLOB), 0, ?, 'done', ?)`, b.inodeAt("t2", "Films/b.mkv"), b.now+1); err != nil {
		t.Fatal(err)
	}
	b.write("t1", "Films/b.mkv", "another film")
	b.write("t1", "Films/m.mkv", "film m")
	b.write("t1", "Films/n.mkv", "film n")
	if r := b.looked(0, &Look{Write: true}); r.New != 2 || !slices.Equal(r.NoRow, []string{"Films/b.mkv"}) {
		t.Errorf("%d new, no row for %q, want two new and Films/b.mkv with no row", r.New, r.NoRow)
	}
}

func TestOnlyALookThatWritesRecordsWhatTheViewSaved(t *testing.T) {
	for _, write := range []bool{false, true} {
		b := newBench(t, "t1", "t2")
		b.write("t1", "Films/b.mkv", "film")
		b.scan(Options{})
		b.looked(1, &Look{Write: write, ViewSaved: []catalog.SavedCopy{{FileID: int64(b.count("SELECT id FROM files")), AtNS: 5}}})
		want := 0
		if write {
			want = 1
		}
		if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2'"); got != want {
			t.Errorf("a look that writes %v: %d copies on t2, want %d", write, got, want)
		}
	}
}

func TestAFolderRenamedIsFoundAmongManyKnown(t *testing.T) {
	b := newBench(t, "t1")
	for i := range 40 {
		b.write("t1", fmt.Sprintf("F%02d/a.mkv", i), "film")
	}
	b.scan(Options{})
	b.move("t1", "F20", "G")
	if r := b.looked(0, &Look{Write: true}); !slices.Equal(r.FolderMoves, []FolderMove{{From: "F20", To: "G"}}) {
		t.Errorf("folders moved %+v, want F20 to G", r.FolderMoves)
	}
}

func TestAWatchFollowsOnlyTheFoldersItsEventsName(t *testing.T) {
	key := func(name string) string { return handleKey(1, []byte(name)) }
	info := func(kind uint8, name string) fanInfo {
		return fanInfo{kind: kind, handleType: 1, handle: []byte("root"), name: name}
	}
	for _, tc := range []struct {
		name  string
		mask  uint64
		infos []fanInfo
		known bool
		child bool
	}{
		{"a file of that name left", fanMovedFrom, []fanInfo{info(infoDFIDName, "kept")}, true, true},
		{"the folder moved away", fanMovedFrom | fanOnDir, []fanInfo{info(infoDFIDName, "kept")}, true, false},
		{"the folder deleted", fanDelete | fanOnDir, []fanInfo{info(infoDFIDName, "kept")}, false, false},
		{"a folder no one knows deleted", fanDelete | fanOnDir, []fanInfo{info(infoDFIDName, "other")}, true, true},
		{"a record that names no folder", fanMovedFrom | fanOnDir, []fanInfo{info(infoFID, "kept")}, true, true},
		{"the folder itself, then the one that left", fanMovedFrom | fanOnDir, []fanInfo{info(infoDFIDName, "."), info(infoDFIDName, "kept")}, true, false},
		{"a folder that came and went", fanMovedTo | fanOnDir, []fanInfo{info(infoDFIDName, "kept")}, true, true},
		{"the root itself made", fanCreate | fanOnDir, []fanInfo{info(infoDFIDName, "."), info(infoDFIDName, "")}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newFolderTree(key("root"))
			kept := tree.add(tree.root, "kept", key("kept"))
			s := &foldersSource{root: t.TempDir(), tree: tree, marker: &treeMarker[string]{tree: tree, limits: Unbounded}}
			opened := 0
			s.opened = func(string) { opened++ }
			if found := s.follow(&fanRecord{mask: tc.mask, infos: tc.infos}); len(found) != 0 || s.failed != nil || opened != 0 {
				t.Errorf("heard %+v, failed %v, opened %d folders", found, s.failed, opened)
			}
			if _, known := tree.nodes[key("kept")]; known != tc.known || (tree.root.children["kept"] == kept) != tc.child {
				t.Errorf("known %v, below the root %v, want %v and %v", known, tree.root.children["kept"] == kept, tc.known, tc.child)
			}
		})
	}
}

func TestAHandleThatLeadsToADeletedFolderNamesNoPlace(t *testing.T) {
	root := t.TempDir()
	for _, gone := range []bool{false, true} {
		dir := filepath.Join(root, "Films")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		s := &filesystemSource{root: root, openHandle: func(int, unix.FileHandle, int) (int, error) {
			fd, err := unix.Open(dir, unix.O_PATH|unix.O_CLOEXEC, 0)
			if gone {
				_ = os.Remove(dir)
			}
			return fd, err
		}}
		at, where := s.resolve(&fanInfo{kind: infoDFIDName, handleType: 1, handle: []byte("Films"), name: "a.mkv"})
		if gone && (at != "" || where != unknown) || !gone && at != "Films/a.mkv" {
			t.Errorf("deleted %v: at %q, %v", gone, at, where)
		}
		_ = os.Remove(dir)
	}
}
