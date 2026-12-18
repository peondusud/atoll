package view

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

// Below a folder the view renamed, a disk that missed the rename, as one with no handle as it ran, holds the file at
// the old name until a pass takes the rename there: the copy presented from that disk is read there, for reading
// alone (Open, oldNames; specs.md §21.2; conformance/models/README.md, observation 4, the maintainer's remedy,
// 2026-11-28). So is an ignored file, which the view presents from its entry's disk: before, it answered that nothing
// was there (the maintainer, 2026-12-17, "the ignored too").
func TestAFileBelowAFolderRenamedIsReadAtItsOldNameOnADiskThatMissedTheRename(t *testing.T) {
	tree, roots, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
	// The rename ran on t2 alone; t1, which held the folder too, still holds it at its old name.
	if err := os.Rename(filepath.Join(top, "t2", "Films"), filepath.Join(top, "t2", "Movies")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(top, "t1", "Films", "x.nfo"), "my note")
	for _, q := range []string{
		`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Films' AS BLOB), 't1', 'dir', 493, 5, 'user'),
			(CAST('Films' AS BLOB), 't2', 'dir', 493, 5, 'user'), (CAST('Films/x.nfo' AS BLOB), 't1', 'ignored', 420, 5, 'user')`,
		`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, state, at_ns) VALUES (1, 'rename', 't2', CAST('Films' AS BLOB), CAST('Movies' AS BLOB), 1, 'done', 1)`,
		`INSERT INTO view_holders(view_op_id, disk_id) VALUES (1, 't1'), (1, 't2')`,
	} {
		if _, err := tree.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ path, want string }{
		{"Movies/a.mkv", "from t1"},
		{"Movies/x.nfo", "my note"},
	} {
		n, err := tree.Lookup(t.Context(), tc.path)
		if err != nil || n == nil || n.Disk != "t1" {
			t.Errorf("%s presents %+v, %v", tc.path, n, err)
			continue
		}
		f, err := tree.Open(t.Context(), tc.path, n)
		if err != nil {
			t.Errorf("%s (ignored %v): the open gives %v", tc.path, n.Ignored, err)
			continue
		}
		got, err := whole(f)
		_ = f.Close()
		if err != nil || got != tc.want || f.Disk() != "t1" {
			t.Errorf("%s: read %q, %v from %s", tc.path, got, err, f.Disk())
		}
	}
	// The new name failing there, not empty, is no name the rename left: the copy in sync on t2 is read, at the new
	// name, as for any copy that cannot be opened.
	dir, err := fsx.OpenDir(filepath.Join(top, "t1"))
	if err != nil {
		t.Fatal(err)
	}
	roots.Set("t1", fsx.Fault(dir, func(call, name string) error {
		if call == "opendir" && name == "Movies" {
			return syscall.EIO
		}
		return nil
	}))
	n, err := tree.Lookup(t.Context(), "Movies/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("Movies/a.mkv presents %+v, %v", n, err)
	}
	f, err := tree.Open(t.Context(), "Movies/a.mkv", n)
	if err != nil {
		t.Fatalf("the new name failing on t1: %v", err)
	}
	got, err := whole(f)
	_ = f.Close()
	if err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Errorf("the new name failing on t1: read %q, %v from %s", got, err, f.Disk())
	}
}

// The copy presented may have just left its name, as a move of Atoll's own to the trash leaves it until its commit:
// the next copy in sync is opened in its place (Open, nextCopies; specs.md §21.2; conformance/models/README.md, flaw 9,
// the maintainer's remedy).
func TestTheNextCopyInSyncIsOpenedWhenThePresentedOneLeftItsName(t *testing.T) {
	tree, _, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
	n, err := tree.Lookup(t.Context(), "Films/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("presents %+v, %v", n, err)
	}
	if err := os.Remove(filepath.Join(top, "t1", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	f, err := tree.Open(t.Context(), "Films/a.mkv", n)
	if err != nil {
		t.Fatalf("the copy presented gone from its name: %v, want the copy in sync on t2", err)
	}
	got, err := whole(f)
	_ = f.Close()
	if err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Errorf("read %q, %v from %s", got, err, f.Disk())
	}
}

// The next copy in sync may sit on a disk that missed a folder's rename of the view: it is opened at its old name
// there, as the disk presented is, and as a fall-over opens it (Open, nextCopies; specs.md §21.2). Before, the open
// answered that nothing was there, for the window of a pass (the maintainer, 2026-12-18, "old names too").
func TestTheNextCopyInSyncIsOpenedAtItsOldNameOnADiskThatMissedTheRename(t *testing.T) {
	tree, _, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
	// The rename ran on t1 alone; t2, which held the folder too, still holds it at its old name.
	if err := os.Rename(filepath.Join(top, "t1", "Films"), filepath.Join(top, "t1", "Movies")); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, state, at_ns) VALUES (1, 'rename', 't1', CAST('Films' AS BLOB), CAST('Movies' AS BLOB), 1, 'done', 1)`,
		`INSERT INTO view_holders(view_op_id, disk_id) VALUES (1, 't1'), (1, 't2')`,
	} {
		if _, err := tree.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	n, err := tree.Lookup(t.Context(), "Movies/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("Movies/a.mkv presents %+v, %v", n, err)
	}
	// The copy presented leaves its name, as a transfer's move to the trash leaves it until its commit.
	if err := os.Remove(filepath.Join(top, "t1", "Movies", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	f, err := tree.Open(t.Context(), "Movies/a.mkv", n)
	if err != nil {
		t.Fatalf("the copy presented gone from its name: %v, want the copy in sync on t2 at its old name", err)
	}
	got, err := whole(f)
	_ = f.Close()
	if err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Errorf("read %q, %v from %s", got, err, f.Disk())
	}
}
