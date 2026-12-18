package view

import (
	"path/filepath"
	"testing"
)

// An open whose copy is at its name reads the disk alone, with read.policy = "oldest", and of an ignored file, which no
// row holds, whatever the policy: the catalog is read only to choose among copies, or once the copy presented cannot
// be opened (Open; specs.md §7, §21.2). So a read goes on while the catalog cannot be read.
func TestAnOpenOfACopyAtItsNameReadsNoCatalog(t *testing.T) {
	for _, tc := range []struct {
		name   string
		spin   bool
		path   string
		ignore bool
		want   string
	}{
		{name: "a file, oldest", path: "Films/a.mkv", want: "from t1"},
		{name: "an ignored file, prefer-spinning", spin: true, path: "Films/x.nfo", ignore: true, want: "my note"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree, _, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
			if tc.ignore {
				mustWrite(t, filepath.Join(top, "t1", "Films", "x.nfo"), "my note")
				if _, err := tree.db.ExecContext(t.Context(), `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by)
					VALUES (CAST('Films/x.nfo' AS BLOB), 't1', 'ignored', 420, 5, 'user')`); err != nil {
					t.Fatal(err)
				}
			}
			tree.WithRead(ReadPolicy{PreferSpinning: tc.spin})
			n, err := tree.Lookup(t.Context(), tc.path)
			if err != nil || n == nil || n.Disk != "t1" || n.Ignored != tc.ignore {
				t.Fatalf("presents %+v, %v", n, err)
			}
			if err := tree.db.Close(); err != nil {
				t.Fatal(err)
			}
			f, err := tree.Open(t.Context(), tc.path, n)
			if err != nil {
				t.Fatalf("the catalog closed: %v", err)
			}
			got, err := whole(f)
			_ = f.Close()
			if err != nil || got != tc.want || f.Disk() != "t1" {
				t.Errorf("read %q, %v from %s", got, err, f.Disk())
			}
		})
	}
}
