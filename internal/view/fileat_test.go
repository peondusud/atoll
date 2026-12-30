package view

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
)

func TestTheOperationThatDecidesAName(t *testing.T) {
	const a, b = "Films/a.mkv", "Films/b.mkv"
	first := Op{Kind: OpUnlink, Disk: "t1", Path: "Films/z.mkv"}
	last := Op{Kind: OpUnlink, Disk: "t1", Path: "Films/y.mkv"}
	for _, tc := range []struct {
		name, path, disk string
		op               Op
	}{
		{"made", a, "t1", Op{Kind: OpCreate, Disk: "t1", Path: a}},
		{"written", a, "t1", Op{Kind: OpWrite, Disk: "t1", Path: a}},
		{"renamed to", b, "t1", Op{Kind: OpRename, Disk: "t1", Path: a, Path2: b}},
		{"renamed onto", b, "t1", Op{Kind: OpReplace, Disk: "t1", Path: a, Path2: b}},
		{"linked", b, "t1", Op{Kind: OpLink, Disk: "t1", Path: a, Path2: b}},
		{"moved for room, under way", a, "t2", Op{Kind: OpMove, Disk: "t1", Disk2: "t2", Path: a, Planned: true}},
		{"moved for room", a, "t1", Op{Kind: OpMove, Disk: "t1", Disk2: "t2", Path: a}},
	} {
		got := Resolve([]Op{first, first, tc.op, last}, tc.path)
		if got.Kind != FromDisk || got.Disk != tc.disk || got.Via != 3 {
			t.Errorf("%s: from %v %q by operation %d, want from %q by the third", tc.name, got.Kind, got.Disk, got.Via, tc.disk)
		}
	}
	for _, path := range []string{a, first.Path} {
		if got := Resolve([]Op{first}, path); got.Via != 0 {
			t.Errorf("%s: operation %d decides it, want none", path, got.Via)
		}
	}
}

type rootsWithoutBirths struct{ Roots }

func (r rootsWithoutBirths) Root(disk string, use func(fsx.Dir) error) error {
	return r.Roots.Root(disk, func(d fsx.Dir) error { return use(withoutBirths{d}) })
}

type withoutBirths struct{ fsx.Dir }

func (d withoutBirths) OpenDir(name string) (fsx.Dir, error) {
	sub, err := d.Dir.OpenDir(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return withoutBirths{sub}, nil
}

func (d withoutBirths) Stat(name string) (fsx.Stat, error) {
	st, err := d.Dir.Stat(name)
	st.HasBirth = false
	return st, err //nolint:wrapcheck // a test double
}

func TestTheFileANamePresents(t *testing.T) {
	const a, b, tmp, held = "Films/a.mkv", "Films/b.mkv", "Films/tmp", "Films/held.mkv"
	type act struct{ kind, from, to string }
	for _, tc := range []struct {
		name  string
		acts  []act
		disk  []string
		known string
		born  int64
		bare  bool
		at    string
		want  int64
	}{
		{name: "the catalog's file", at: a, want: 1},
		{name: "nothing", at: "Films/none.mkv"},
		{name: "a file deleted", acts: []act{{"unlink", a, ""}}, at: a},
		{name: "a file made, that a pass took since", acts: []act{{"create", tmp, ""}}, disk: []string{tmp}, known: tmp, at: tmp, want: 3},
		{name: "a file made at an inode another file had", acts: []act{{"create", tmp, ""}}, disk: []string{tmp}, known: tmp, born: 5, at: tmp},
		{name: "a file made on a filesystem that keeps no creation time", acts: []act{{"create", tmp, ""}}, disk: []string{tmp}, known: tmp, born: 5, bare: true, at: tmp, want: 3},
		{name: "a file made", acts: []act{{"create", tmp, ""}}, disk: []string{tmp}, at: tmp},
		{name: "a file made at the name of one deleted", acts: []act{{"unlink", a, ""}, {"create", a, ""}}, disk: []string{a}, at: a},
		{name: "a folder at the inode of a file", acts: []act{{"mkdir", tmp, ""}}, disk: []string{tmp + "/"}, known: tmp, at: tmp},
		{name: "a file renamed", acts: []act{{"rename", a, "Films/c.mkv"}}, disk: []string{"Films/c.mkv"}, at: "Films/c.mkv", want: 1},
		{name: "a file renamed twice", acts: []act{{"rename", a, "Films/c.mkv"}, {"rename", "Films/c.mkv", "Films/d.mkv"}}, disk: []string{"Films/d.mkv"}, at: "Films/d.mkv", want: 1},
		{name: "a file made, renamed to a name the catalog holds", acts: []act{{"create", tmp, ""}, {"rename", tmp, b}}, disk: []string{b}, at: b},
		{name: "a save over a file", acts: []act{{"create", tmp, ""}, {"replace", tmp, b}}, disk: []string{b}, at: b, want: 2},
		{name: "a file renamed onto another", acts: []act{{"replace", a, b}}, disk: []string{b}, at: b, want: 1},
		{name: "a file renamed onto another, its inode known", acts: []act{{"replace", a, b}}, disk: []string{b}, known: b, at: b, want: 3},
		{name: "a file written", acts: []act{{"write", a, ""}}, disk: []string{a}, at: a, want: 1},
		{name: "a file given an attribute", acts: []act{{"xattr", a, ""}}, disk: []string{a}, at: a, want: 1},
		{name: "a file written on a disk that cannot be looked at", acts: []act{{"write", a, ""}}, at: a, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := takenCatalog(t)
			top := t.TempDir()
			for _, p := range append([]string{"Films/"}, tc.disk...) {
				if err := os.MkdirAll(filepath.Join(top, filepath.Dir(p)), 0o755); err != nil {
					t.Fatal(err)
				}
				var err error
				if name, folder := strings.CutSuffix(p, "/"); folder {
					err = os.MkdirAll(filepath.Join(top, name), 0o755)
				} else {
					err = os.WriteFile(filepath.Join(top, p), []byte("film"), 0o644)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			roots := NewDiskRoots()
			defer roots.Close()
			root, err := fsx.OpenDir(top)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "a file written on a disk that cannot be looked at" {
				_ = root.Close()
			} else {
				roots.Set("t1", root)
			}
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			key, born := "none", sql.NullInt64{}
			if tc.known != "" {
				films, err := root.OpenDir("Films")
				if err != nil {
					t.Fatal(err)
				}
				st, err := films.Stat(filepath.Base(tc.known))
				_ = films.Close()
				if err != nil {
					t.Fatal(err)
				}
				key = strconv.FormatUint(st.Ino, 10)
				if st.HasBirth {
					ns, ok, err := solver.CreationTimeNS(st.Birth.Sec, st.Birth.Nsec)
					born = sql.NullInt64{Int64: ns + tc.born, Valid: ok && err == nil}
				}
				if tc.born != 0 && !born.Valid {
					t.Skip("this filesystem keeps no creation time")
				}
			}
			for i, path := range []string{a, b, held} {
				exec(`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
					VALUES (?, CAST(? AS BLOB), 4, 9, 1, 'deferred', 'ok', 0, 0)`, i+1, path)
				exec(`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, mode, uid, gid, nlink, file_key)
					VALUES (?, 't1', 4, 9, 'user', 0, 'ok', 420, 1, 2, 1, ?)`, i+1, "row "+path)
			}
			exec("UPDATE copies SET file_key = ?, btime_ns = ? WHERE file_id = 3", key, born)
			for i, o := range tc.acts {
				var op any
				if o.kind == "replace" {
					exec("INSERT INTO ops(id, disk_id, kind, path, started_ns, state) VALUES (?, 't1', 'rename', CAST(? AS BLOB), 1, 'done')", i+1, o.from)
					op = i + 1
				}
				var to, inode any
				if o.kind == "xattr" {
					inode = "row " + o.from
				}
				if o.to != "" {
					to = []byte(o.to)
				}
				exec(`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns) VALUES (?, ?, 't1', CAST(? AS BLOB), ?, ?, ?, ?, 'done', 1)`,
					i+1, o.kind, o.from, to, o.kind == "mkdir", inode, op)
			}
			var seen Roots = roots
			if tc.bare {
				seen = rootsWithoutBirths{roots}
			}
			if got, err := NewTree(db, seen, Owner{}, 1).FileAt(t.Context(), tc.at); err != nil || got != tc.want {
				t.Errorf("%s presents file %d, %v, want %d", tc.at, got, err, tc.want)
			}
		})
	}
}

func TestADiskNeverReadAgain(t *testing.T) {
	disks := []Disk{{ID: "t1", State: solver.DiskOnline}, {ID: "t2", State: solver.DiskFailed}, {ID: "t3", State: solver.DiskRetired}, {ID: "t4", State: solver.DiskMissing}}
	for id, want := range map[string]bool{"t1": false, "t2": true, "t3": true, "t4": false, "t5": true} {
		if got := neverRead(disks, id); got != want {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
}

func TestALookThatFailsAtANameTheViewEmptiedIsNoAnswer(t *testing.T) {
	db := takenCatalog(t)
	for _, q := range []string{
		`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (1, CAST('a' AS BLOB), 4, 9, 1, 'deferred', 'ok', 0, 0)`,
		`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, mode, uid, gid, nlink) VALUES (1, 't1', 4, 9, 'user', 0, 'ok', 420, 1, 2, 1)`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	open := []catalog.ViewOp{{ID: 1, Kind: catalog.ViewUnlink, Disk: "t1", Path: "a", State: catalog.OpDone}}
	failed := errors.New("the disk went")
	look := func(context.Context, string, string) (*Node, bool, error) {
		return &Node{Kind: NodeFile, Disk: "t1", Size: 4, MtimeNS: 9, Mode: 0o644, UID: 1, GID: 2, Nlink: 1}, true, failed
	}
	if got, err := TakenIn(t.Context(), db, open, true, false, look, nil, nil); !errors.Is(err, failed) {
		t.Errorf("taken in %v, %v, want the look's error", got, err)
	}
}

func TestAnOperationHeldBackHoldsOnlyWhatIsAtItsPaths(t *testing.T) {
	const done, planned = catalog.OpDone, catalog.OpPlanned
	made := func(id int64, disk, path, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewCreate, Disk: disk, Path: path, State: state}
	}
	for _, tc := range []takenCase{
		{
			name:  "one under way, then one elsewhere",
			files: []string{"t1:Films/new.mkv"}, walkedAll: true,
			open:  []catalog.ViewOp{made(1, "t1", "Films/wait.mkv", planned), made(2, "t1", "Films/new.mkv", done)},
			looks: map[string]NodeKind{"t1:Films/new.mkv": NodeFile}, want: []int64{2},
		},
		{
			name: "one under way, then one there on a disk never read again", walkedAll: true,
			open: []catalog.ViewOp{made(1, "t1", "Films/a.mkv", planned), made(2, "t2", "Films/a.mkv", done)},
			moot: map[int64]bool{2: true}, apart: map[int64]bool{2: true},
		},
		{
			name: "one deleted, then one there on a disk never read again", walkedAll: true,
			open:  []catalog.ViewOp{{ID: 1, Kind: catalog.ViewUnlink, Disk: "t1", Path: "Films/a.mkv", State: done}, made(2, "t2", "Films/a.mkv", done)},
			looks: map[string]NodeKind{"t2:Films/a.mkv": NodeFile},
			moot:  map[int64]bool{2: true}, apart: map[int64]bool{2: true}, want: []int64{1, 2},
		},
	} {
		t.Run(tc.name, tc.run)
	}
}

func TestWhatTheCatalogHoldsAtANameSaysWhetherAnOperationPasses(t *testing.T) {
	const done, planned = catalog.OpDone, catalog.OpPlanned
	made := func(id int64, disk, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewCreate, Disk: disk, Path: "a", State: state}
	}
	deleted := []catalog.ViewOp{{ID: 1, Kind: catalog.ViewUnlink, Disk: "t1", Path: "a", State: done}}
	behind := []catalog.ViewOp{made(1, "t1", planned), made(2, "t2", done)}
	for _, tc := range []struct {
		name, state, failed, gone string
		open                      []catalog.ViewOp
		apart                     map[int64]bool
		want                      []int64
	}{
		{"behind one held back, the file in conflict", "conflict", "", "", behind, map[int64]bool{2: true}, []int64{2}},
		{"behind one held back, the file in sync", "ok", "", "", behind, map[int64]bool{2: true}, nil},
		{"deleted, another file there since, a copy moved on a failed disk", "ok", "t2", "t2", deleted, nil, []int64{1}},
		{"deleted, another file there since, a copy moved past a failed disk", "ok", "t1", "t3", deleted, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := takenCatalog(t)
			disks := make([]catalog.Disk, 0, 3)
			for i, id := range []string{"t1", "t2", "t3"} {
				disks = append(disks, catalog.Disk{ID: id, UUID: "u-" + id, FS: "ext4", Mount: "/mnt/" + id, Root: "media", Workdir: "Atoll", Role: "data", Position: i, State: "online"})
			}
			if err := catalog.SyncDisks(t.Context(), db, disks); err != nil {
				t.Fatal(err)
			}
			for _, q := range []string{
				`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (1, CAST('a' AS BLOB), 4, 9, 1, 'deferred', '` + tc.state + `', 0, 0)`,
				`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, mode, uid, gid, nlink) VALUES
					(1, 't1', 4, 9, 'user', 0, 'ok', 420, 1, 2, 1), (1, 't2', 4, 9, 'user', 0, 'ok', 420, 1, 2, 1), (1, 't3', 4, 9, 'user', 0, 'ok', 420, 1, 2, 1)`,
				`UPDATE disks SET state = 'failed' WHERE id = '` + tc.failed + `'`,
				`UPDATE copies SET gone_kind = 'moved', gone_ns = 5 WHERE disk_id = '` + tc.gone + `'`,
			} {
				if _, err := db.ExecContext(t.Context(), q); err != nil {
					t.Fatal(err)
				}
			}
			look := func(_ context.Context, disk, _ string) (*Node, bool, error) {
				return &Node{Kind: NodeFile, Disk: disk, Size: 4, MtimeNS: 9, Mode: 0o644, UID: 1, GID: 2, Nlink: 1}, true, nil
			}
			if got, err := TakenIn(t.Context(), db, tc.open, true, false, look, tc.apart, tc.apart); err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("taken in %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}
