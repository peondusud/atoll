package view

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
)

// An open through the node of a disk found lost meanwhile opens the copy the path presents now first, before the copies
// prefer-spinning would put ahead of it: t3's, the oldest left, in standby, before t2's that spins (openFallover;
// specs.md §21.2; the maintainer's remedy of 2026-12-11, "the copy the path presents now is opened").
func TestAnOpenThroughALostDisksNodeOpensThePresentedCopyFirst(t *testing.T) {
	ctx := t.Context()
	tree, roots, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
	mustWrite(t, filepath.Join(top, "t3", "Films", "a.mkv"), "from t3")
	root, err := fsx.OpenDir(filepath.Join(top, "t3"))
	if err != nil {
		t.Fatal(err)
	}
	roots.Set("t3", root)
	var list []catalog.Disk
	for i, id := range []string{"t1", "t2", "t3"} {
		list = append(list, catalog.Disk{ID: id, UUID: "u-" + id, FS: "ext4", Mount: "/mnt/" + id, Root: "media", Workdir: "Atoll", Role: "data",
			Position: i, State: "online"})
	}
	if err := catalog.SyncDisks(ctx, tree.db, list); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := tree.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink)
		VALUES (1, 't3', 7, 9, 'atoll', 0, 150, 'ok', 420, 1, 2, 1)`)
	exec(`UPDATE copies SET file_key = '11' WHERE disk_id = 't1'`)
	n, err := tree.Lookup(ctx, "Films/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" || n.FileKey != "11" {
		t.Fatalf("presents %+v, %v", n, err)
	}
	dir, err := fsx.OpenDir(filepath.Join(top, "t1"))
	if err != nil {
		t.Fatal(err)
	}
	roots.Set("t1", fsx.Fault(dir, func(call, _ string) error {
		if call == "openfile" || call == "opendir" {
			return syscall.EIO
		}
		return nil
	}))
	exec(`UPDATE disks SET state = 'missing' WHERE id = 't1'`)
	exec(`UPDATE disks SET state = 'standby' WHERE id = 't3'`)
	if now, err := tree.Lookup(ctx, "Films/a.mkv"); err != nil || now == nil || now.Disk != "t3" {
		t.Fatalf("t1 lost: the path presents %+v, %v, want t3's copy", now, err)
	}
	tree.WithRead(ReadPolicy{PreferSpinning: true})
	f, err := tree.Open(ctx, "Films/a.mkv", n)
	if err != nil {
		t.Fatal(err)
	}
	got, err := whole(f)
	_ = f.Close()
	if err != nil || got != "from t3" || f.Disk() != "t3" {
		t.Errorf("read %q, %v from %s", got, err, f.Disk())
	}
}

// An open that fails below a folder the view renamed, whose file's row the catalog holds at the new name, the old name
// holding none, falls over to the copy in sync that row gives, at the new name (openFallover; specs.md §21.2).
func TestAnOpenThatFailsBelowAFolderRenamedFallsOverByTheRowAtTheNewName(t *testing.T) {
	ctx := t.Context()
	tree, roots, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
	for _, id := range []string{"t1", "t2"} {
		if err := os.Rename(filepath.Join(top, id, "Films"), filepath.Join(top, id, "Movies")); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Films' AS BLOB), 't1', 'dir', 493, 5, 'user'),
			(CAST('Films' AS BLOB), 't2', 'dir', 493, 5, 'user')`,
		`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, state, at_ns) VALUES (1, 'rename', 't2', CAST('Films' AS BLOB), CAST('Movies' AS BLOB), 1, 'done', 1)`,
		`INSERT INTO view_holders(view_op_id, disk_id) VALUES (1, 't1'), (1, 't2')`,
		`UPDATE files SET lpath = CAST('Movies/a.mkv' AS BLOB)`,
	} {
		if _, err := tree.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	n, err := tree.Lookup(ctx, "Movies/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("presents %+v, %v", n, err)
	}
	dir, err := fsx.OpenDir(filepath.Join(top, "t1"))
	if err != nil {
		t.Fatal(err)
	}
	roots.Set("t1", fsx.Fault(dir, func(call, _ string) error {
		if call == "openfile" {
			return syscall.EIO
		}
		return nil
	}))
	f, err := tree.Open(ctx, "Movies/a.mkv", n)
	if err != nil {
		t.Fatal(err)
	}
	got, err := whole(f)
	_ = f.Close()
	if err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Errorf("read %q, %v from %s", got, err, f.Disk())
	}
}
