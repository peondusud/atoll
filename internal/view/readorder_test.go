package view

import (
	"os"
	"path/filepath"
	"testing"
)

// With prefer-spinning, a node whose path presents another disk now, or nothing, is read from its own disk alone, as
// the copy it stood for: the order of the copies in sync is the path's file's, which is no longer the node's
// (readOrder; specs.md §7, §21.2).
func TestANodeItsPathNoLongerPresentsIsReadFromItsDisk(t *testing.T) {
	for _, tc := range []struct {
		name string
		gone string
	}{
		{"another disk's copy presented now", `DELETE FROM copies WHERE disk_id = 't1'`},
		{"nothing presented now", `DELETE FROM copies`},
		{"a folder presented now from its disk, the file's copy left on another", `DELETE FROM copies WHERE disk_id = 't1';
			INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Films/a.mkv' AS BLOB), 't1', 'dir', 493, 5, 'user')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree, _ := readBench(t, [2]string{"standby", "online"}, [2]string{})
			n, err := tree.Lookup(t.Context(), "Films/a.mkv")
			if err != nil || n == nil || n.Disk != "t1" {
				t.Fatalf("presents %+v, %v", n, err)
			}
			if _, err := tree.db.ExecContext(t.Context(), tc.gone); err != nil {
				t.Fatal(err)
			}
			tree.WithRead(ReadPolicy{PreferSpinning: true})
			f, err := tree.Open(t.Context(), "Films/a.mkv", n)
			if err != nil {
				t.Fatal(err)
			}
			got, err := whole(f)
			_ = f.Close()
			if err != nil || got != "from t1" {
				t.Errorf("read %q, %v", got, err)
			}
		})
	}
}

// With prefer-spinning, a file below a folder the view renamed, whose row the catalog holds at the new name, the old
// one holding none, is read in the order of that row's copies: the copy on the disk that spins first, at the new name
// where the rename ran (readOrder; specs.md §7, §21.2).
func TestAFileBelowAFolderRenamedIsReadInTheOrderOfItsRowAtTheNewName(t *testing.T) {
	tree, _, top := readBenchAt(t, [2]string{"standby", "online"}, [2]string{})
	if err := os.Rename(filepath.Join(top, "t2", "Films"), filepath.Join(top, "t2", "Movies")); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Films' AS BLOB), 't1', 'dir', 493, 5, 'user'),
			(CAST('Films' AS BLOB), 't2', 'dir', 493, 5, 'user')`,
		`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, state, at_ns) VALUES (1, 'rename', 't2', CAST('Films' AS BLOB), CAST('Movies' AS BLOB), 1, 'done', 1)`,
		`INSERT INTO view_holders(view_op_id, disk_id) VALUES (1, 't1'), (1, 't2')`,
		`UPDATE files SET lpath = CAST('Movies/a.mkv' AS BLOB)`,
	} {
		if _, err := tree.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	tree.WithRead(ReadPolicy{PreferSpinning: true})
	n, err := tree.Lookup(t.Context(), "Movies/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("presents %+v, %v", n, err)
	}
	f, err := tree.Open(t.Context(), "Movies/a.mkv", n)
	if err != nil {
		t.Fatal(err)
	}
	got, err := whole(f)
	_ = f.Close()
	if err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Errorf("read %q, %v from %s", got, err, f.Disk())
	}
}
