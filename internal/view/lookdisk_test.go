package view

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

// What the view made that no pass has taken in is looked at on its disk: a link with its target, a file with its
// size, nothing where the disk holds nothing; a disk whose look fails says so, never that nothing is there (Tree.look;
// specs.md §21.2).
func TestWhatTheViewMadeIsLookedAtOnItsDisk(t *testing.T) {
	tree, roots, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
	if err := os.Symlink("a.mkv", filepath.Join(top, "t1", "Films", "l")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(top, "t1", "Films", "new.mkv"), "twelve bytes")
	if _, err := tree.db.ExecContext(t.Context(), `INSERT INTO view_ops(id, kind, disk_id, lpath, folder, state, at_ns) VALUES
		(1, 'symlink', 't1', CAST('Films/l' AS BLOB), 0, 'done', 1),
		(2, 'create', 't1', CAST('Films/new.mkv' AS BLOB), 0, 'done', 2),
		(3, 'create', 't1', CAST('Films/gone.mkv' AS BLOB), 0, 'done', 3)`); err != nil {
		t.Fatal(err)
	}
	n, err := tree.Lookup(t.Context(), "Films/l")
	if err != nil || n == nil || n.Kind != NodeSymlink || n.Target != "a.mkv" || n.Disk != "t1" {
		t.Errorf("the link: %+v, %v", n, err)
	}
	n, err = tree.Lookup(t.Context(), "Films/new.mkv")
	if err != nil || n == nil || n.Kind != NodeFile || n.Size != 12 || n.Disk != "t1" {
		t.Errorf("the file: %+v, %v", n, err)
	}
	if n, err := tree.Lookup(t.Context(), "Films/gone.mkv"); err != nil || n != nil {
		t.Errorf("the file gone from its disk: %+v, %v", n, err)
	}
	dir, err := fsx.OpenDir(filepath.Join(top, "t1"))
	if err != nil {
		t.Fatal(err)
	}
	// A link that a file takes the name of between the look and the read of its target is that file.
	mustWrite(t, filepath.Join(top, "t1", "Films", "over.mkv"), "a film")
	reads := 0
	roots.Set("t1", fsx.Fault(dir, func(c, name string) error {
		if c == "readlink" && name == "l" {
			if reads++; reads == 1 {
				return os.Rename(filepath.Join(top, "t1", "Films", "over.mkv"), filepath.Join(top, "t1", "Films", "l"))
			}
		}
		return nil
	}))
	if n, err := tree.Lookup(t.Context(), "Films/l"); err != nil || n == nil || n.Kind != NodeFile || n.Size != 6 || reads != 1 {
		t.Errorf("the link replaced under the look: %+v, %v, read %d times", n, err, reads)
	}
	if err := os.Remove(filepath.Join(top, "t1", "Films", "l")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.mkv", filepath.Join(top, "t1", "Films", "l")); err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"stat", "readlink"} {
		roots.Set("t1", fsx.Fault(dir, func(c, name string) error {
			if c == call && name == "l" {
				return syscall.EIO
			}
			return nil
		}))
		if n, err := tree.Lookup(t.Context(), "Films/l"); err == nil || n != nil {
			t.Errorf("%s failing: %+v, %v", call, n, err)
		}
	}
}
