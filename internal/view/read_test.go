package view

import (
	"cmp"
	"io"
	"path/filepath"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/vectors"
)

type viewReadDisk struct {
	ID       string           `json:"id"`
	Position int              `json:"position"`
	State    solver.DiskState `json:"state"`
	Role     string           `json:"role"`
	Tags     []string         `json:"tags"`
}

type viewReadCopy struct {
	Disk     string           `json:"disk"`
	State    solver.CopyState `json:"state"`
	GoneKind string           `json:"gone_kind"`
	OldPath  string           `json:"old_path"`
	// FirstSeenNS, CreatedBy ("user" when left out) and Unverified say whether the copy is set aside (specs.md §7).
	FirstSeenNS int64   `json:"first_seen_ns"`
	CreatedBy   *string `json:"created_by"`
	Unverified  bool    `json:"unverified"`
}

type viewReadVector struct {
	CacheInView bool           `json:"cache_in_view"`
	Disks       []viewReadDisk `json:"disks"`
	// FirstSeenNS is the file's, the earliest of its copies' when left out.
	FirstSeenNS *int64 `json:"first_seen_ns"`
	// FileState is the file's state, "ok" when left out, and ConflictHeld says that the file, corrupt, holds a conflict.
	FileState    solver.State   `json:"file_state"`
	ConflictHeld bool           `json:"conflict_held"`
	Copies       []viewReadCopy `json:"copies"`
	Presented    string         `json:"presented"`
	Policy       string         `json:"policy"`
	Classes      []string       `json:"classes"`
	Read         []string       `json:"read"`
	Note         string         `json:"note"`
}

// TestReadOrderVectors: which copy the view reads, best first (specs.md §7, §21.2).
func TestReadOrderVectors(t *testing.T) {
	for i, v := range vectors.Load[viewReadVector](t, "view_read.json") {
		var list []Disk
		for _, d := range v.Disks {
			list = append(list, Disk{ID: d.ID, Position: d.Position, State: d.State, Cache: d.Role == "cache" && !v.CacheInView, Tags: d.Tags})
		}
		var copies []Copy
		for _, c := range v.Copies {
			createdBy := solver.CreatedByUser
			if c.CreatedBy != nil {
				createdBy = *c.CreatedBy
			}
			copies = append(copies, Copy{Disk: c.Disk, State: c.State, GoneKind: c.GoneKind, OldPath: c.OldPath, FirstSeenNS: c.FirstSeenNS, CreatedBy: createdBy,
				Unverified: c.Unverified})
		}
		file := &File{State: cmp.Or(v.FileState, solver.StateOK), ConflictHeld: v.ConflictHeld, FirstSeenNS: fileFirstSeen(v.FirstSeenNS, copies), Copies: copies}
		policy := ReadPolicy{PreferSpinning: v.Policy == "prefer-spinning", Classes: v.Classes}
		if v.Policy != "oldest" && v.Policy != "prefer-spinning" {
			t.Fatalf("vector %d: policy %q", i, v.Policy)
		}
		if got := ReadOrder(list, file, v.Presented, policy); !slices.Equal(got, v.Read) {
			t.Errorf("vector %d (%s): %q, want %q", i, v.Note, got, v.Read)
		}
	}
}

// readBench is a catalog of two disks, each holding Films/a.mkv as "from <disk>", t1 the original, and a tree over it.
func readBench(t *testing.T, states, tags [2]string) (*Tree, *DiskRoots) {
	t.Helper()
	tree, roots, _ := readBenchAt(t, states, tags)
	return tree, roots
}

// readBenchAt is readBench, with the folder that holds each disk's, by its id.
func readBenchAt(t *testing.T, states, tags [2]string) (*Tree, *DiskRoots, string) {
	t.Helper()
	top := t.TempDir()
	file := filepath.Join(top, "catalog.db")
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	roots := NewDiskRoots()
	t.Cleanup(roots.Close)
	var list []catalog.Disk
	for i, id := range []string{"t1", "t2"} {
		dir := filepath.Join(top, id)
		mustWrite(t, filepath.Join(dir, "Films", "a.mkv"), "from "+id)
		root, err := fsx.OpenDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		roots.Set(id, root)
		d := catalog.Disk{ID: id, UUID: "u-" + id, FS: "ext4", Mount: "/mnt/" + id, Root: "media", Workdir: "Atoll", Role: "data", Position: i, State: "online"}
		if tags[i] != "" {
			d.Tags = []string{tags[i]}
		}
		list = append(list, d)
	}
	if err := catalog.SyncDisks(t.Context(), db, list); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
			VALUES (1, x'46696c6d732f612e6d6b76', 7, 9, 1, 'deferred', 'ok', 0, 0)`,
		`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink)
			VALUES (1, 't1', 7, 9, 'user', 0, 100, 'ok', 420, 1, 2, 1), (1, 't2', 7, 9, 'atoll', 0, 200, 'ok', 420, 1, 2, 1)`,
		`UPDATE disks SET state = '` + states[0] + `' WHERE id = 't1'`,
		`UPDATE disks SET state = '` + states[1] + `' WHERE id = 't2'`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	return NewTree(db, roots, Owner{UID: 7, GID: 8}, 99), roots, top
}

func readOf(t *testing.T, tree *Tree) string {
	t.Helper()
	n, err := tree.Lookup(t.Context(), "Films/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("the file presents %+v, %v; want t1's original", n, err)
	}
	f, err := tree.Open(t.Context(), "Films/a.mkv", n)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The view reads the original by default, even when its disk is in standby. With prefer-spinning it reads a copy on a
// disk that spins, then by class; a copy it cannot open now gives way to the next (specs.md §7, §21.2). The view
// presents the original's attributes either way.
func TestTreeReadsAsThePolicySays(t *testing.T) {
	tree, roots := readBench(t, [2]string{"standby", "online"}, [2]string{})
	if got := readOf(t, tree); got != "from t1" {
		t.Errorf("oldest: read %q", got)
	}
	tree.WithRead(ReadPolicy{PreferSpinning: true})
	if got := readOf(t, tree); got != "from t2" {
		t.Errorf("prefer-spinning, t1 asleep: read %q", got)
	}
	roots.Drop("t2")
	if got := readOf(t, tree); got != "from t1" {
		t.Errorf("prefer-spinning, t2 not readable now: read %q", got)
	}

	tree, _ = readBench(t, [2]string{"online", "online"}, [2]string{"usb", "sata"})
	tree.WithRead(ReadPolicy{PreferSpinning: true})
	if got := readOf(t, tree); got != "from t1" {
		t.Errorf("both spinning, no classes: read %q", got)
	}
	tree.WithRead(ReadPolicy{PreferSpinning: true, Classes: []string{"sata", "usb"}})
	if got := readOf(t, tree); got != "from t2" {
		t.Errorf("both spinning, SATA before USB: read %q", got)
	}
	tree.WithRead(ReadPolicy{Classes: []string{"sata", "usb"}})
	if got := readOf(t, tree); got != "from t1" {
		t.Errorf("oldest with classes: read %q", got)
	}
}

// A cache disk is part of Atoll's own view only when it presents the cache, as with view.engine = "atoll": a file
// presents from its copy there, the oldest; otherwise from the data disk, as mergerfs's line leaves the cache out
// (specs.md §19).
func TestTheTreePresentsTheCacheWhenAsked(t *testing.T) {
	tree, _ := readBench(t, [2]string{"online", "online"}, [2]string{})
	if _, err := tree.db.ExecContext(t.Context(), "UPDATE disks SET role = 'cache' WHERE id = 't1'"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		inView bool
		disk   string
	}{{false, "t2"}, {true, "t1"}} {
		tree.WithCache(tc.inView)
		n, err := tree.Lookup(t.Context(), "Films/a.mkv")
		if err != nil || n == nil || n.Disk != tc.disk {
			t.Errorf("the cache in the view %v: presents %+v, %v; want from %s", tc.inView, n, err, tc.disk)
		}
	}
}

// The copies of a file in conflict hold several versions, each its own until the conflict is resolved (specs.md
// §15.7): none stands for the copy presented. With prefer-spinning the view read whichever spun, another version than
// the one whose size and times it presents; and once the copy presented had left its name, it opened the other
// version in its place. A file corrupt that holds a conflict is the same.
func TestAFileInConflictIsReadFromTheCopyPresentedAlone(t *testing.T) {
	for _, q := range []string{
		"UPDATE files SET state = 'conflict', original_disk = 't1'",
		"UPDATE files SET state = 'corrupt', conflict_held = 1, original_disk = 't1'",
	} {
		tree, roots := readBench(t, [2]string{"standby", "online"}, [2]string{})
		tree.WithRead(ReadPolicy{PreferSpinning: true})
		if _, err := tree.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
		if got := readOf(t, tree); got != "from t1" {
			t.Errorf("%s: read %q, another version than the one presented", q, got)
		}
		n, err := tree.Lookup(t.Context(), "Films/a.mkv")
		if err != nil || n == nil || n.Disk != "t1" {
			t.Fatalf("%s: presents %+v, %v", q, n, err)
		}
		if err := roots.Root("t1", func(root fsx.Dir) error {
			return walk(root, "Films/a.mkv", func(dir fsx.Dir, name string) error { return dir.Unlink(name) })
		}); err != nil {
			t.Fatal(err)
		}
		if f, err := tree.Open(t.Context(), "Films/a.mkv", n); !fsx.IsAbsent(err) {
			if err == nil {
				_ = f.Close()
			}
			t.Errorf("%s: the copy presented gone from its name, the open gives %v, want that it is absent", q, err)
		}
	}
}

// A corrupt copy never stands for a copy in sync that left its name between the look and the open: the file has a
// copy in sync, by the catalog, and a corrupt one is presented only when it has none (specs.md §21.2).
func TestNoCorruptCopyStandsForACopyThatLeftItsName(t *testing.T) {
	tree, roots := readBench(t, [2]string{"online", "online"}, [2]string{})
	if _, err := tree.db.ExecContext(t.Context(), "UPDATE copies SET state = 'corrupt' WHERE disk_id = 't2'"); err != nil {
		t.Fatal(err)
	}
	n, err := tree.Lookup(t.Context(), "Films/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("presents %+v, %v", n, err)
	}
	if err := roots.Root("t1", func(root fsx.Dir) error {
		return walk(root, "Films/a.mkv", func(dir fsx.Dir, name string) error { return dir.Unlink(name) })
	}); err != nil {
		t.Fatal(err)
	}
	if f, err := tree.Open(t.Context(), "Films/a.mkv", n); !fsx.IsAbsent(err) {
		if err == nil {
			_ = f.Close()
		}
		t.Errorf("the copy in sync gone from its name, the open gives %v, want that it is absent: the other copy is corrupt", err)
	}
}
