//go:build loopdev

package loopdev

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/daemon"
	"github.com/peondusud/atoll/internal/names"
)

// TestMergerfsWithADyingBranch: a disk whose device answers every read and write with an error, as a USB drop leaves
// a live mount (dm-error), under the mergerfs view Atoll configures (specs.md §21.1, §27). Before the daemon runs, what
// a listing and a read through the view give is recorded, and none gives other bytes than the file's. Then the daemon:
// its mount check does not confirm the disk, which is missing, never empty (invariant 4); its branch leaves mergerfs;
// every file with a copy on the other disk lists and reads from it, one whose only copy was there is gone from the view;
// and nothing is deleted, moved or journaled: every row of a copy stays, no operation is written. On ext4, XFS and
// btrfs, each of which answers its dead device in its own way.
func TestMergerfsWithADyingBranch(t *testing.T) {
	needRoot(t)
	needMergerfs(t)
	for _, tc := range []struct {
		name string
		fs   names.Filesystem
	}{
		{"ext4", names.Ext4},
		{"xfs", names.XFS},
		{"btrfs", names.Btrfs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMapped(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, m.volume, "", at)
			b := newPassBenchWith(t, m.volume, at, "[defaults]\nsettle = \"0s\"\n"+
				"[[rule]]\nlabel = \"solo\"\npath = \"Solo/**\"\nreplicas = 0\n")
			files := map[string]string{
				"Films/A.mkv":   "made on k",
				"Films/B.mkv":   "made on v",
				"Solo/C.mkv":    "only on v",
				"Series/e1.mkv": "made on v, below",
			}
			write(t, b.keep, "Films/A.mkv", files["Films/A.mkv"])
			for _, logical := range []string{"Films/B.mkv", "Solo/C.mkv", "Series/e1.mkv"} {
				write(t, b.at, logical, files[logical])
			}
			b.scan(false)
			catchUpButSolo(b)
			pool := viewOf(t, b)
			keep, other := filepath.Join(b.keep, "media"), filepath.Join(at, "media")
			if got := branchesOf(t, pool); !slices.Equal(got, []string{keep, other}) {
				t.Fatalf("branches at the start: %v", got)
			}
			const rowsSQL = "SELECT group_concat(row, '; ') FROM (SELECT c.disk_id || ' ' || CAST(f.lpath AS TEXT) AS row " +
				"FROM copies c JOIN files f ON f.id = c.file_id ORDER BY 1)"
			rows, ops := b.text(rowsSQL), b.text("SELECT count(*) FROM ops")

			must(t, "sync")
			m.fail(t)
			dropCaches(t)
			time.Sleep(1100 * time.Millisecond) // past mergerfs's caches of attributes and entries
			// Before the branch leaves: recorded, and never other bytes than the file's.
			readAll := func(when string) map[string]error {
				t.Helper()
				out := map[string]error{}
				for _, logical := range slices.Sorted(maps.Keys(files)) {
					data, err := os.ReadFile(filepath.Join(pool, logical))
					if err == nil && string(data) != files[logical] {
						t.Errorf("%s, %s through mergerfs: %q, want %q", when, logical, data, files[logical])
					}
					out[logical] = err
					t.Logf("%s, %s: %v", when, logical, err)
				}
				return out
			}
			listed, err := snapshotOrError(pool)
			t.Logf("before the branch leaves, a listing of the view: %d files, %v", len(listed), err)
			readAll("before the branch leaves")

			passes, stop := runDaemon(t, b, filepath.Join(t.TempDir(), "fstab"))
			waitPass(t, passes, daemon.BecauseStart)
			waitFor(t, "the dying branch out of mergerfs", func() bool { return slices.Equal(branchesOf(t, pool), []string{keep}) })
			time.Sleep(1100 * time.Millisecond)
			after := readAll("once the branch left")
			for _, logical := range []string{"Films/A.mkv", "Films/B.mkv", "Series/e1.mkv"} {
				if after[logical] != nil {
					t.Errorf("%s, whose replica is on k, once the branch left: %v", logical, after[logical])
				}
			}
			if !errors.Is(after["Solo/C.mkv"], fs.ErrNotExist) {
				t.Errorf("Solo/C.mkv, whose only copy is on the dying disk, once the branch left: %v, want it gone from the view", after["Solo/C.mkv"])
			}
			listed, err = snapshotOrError(pool)
			if err != nil || !slices.Equal(slices.Sorted(maps.Keys(listed)), []string{"Films/A.mkv", "Films/B.mkv", "Series/e1.mkv"}) {
				t.Errorf("a listing of the view once the branch left: %v, %v", listed, err)
			}
			stop()

			db, err := catalog.OpenPool(t.Context(), b.config.Effective()["catalog"].(string), "p")
			mustDo(t, err)
			defer func() { _ = db.Close() }()
			var state string
			mustDo(t, db.QueryRowContext(t.Context(), "SELECT state FROM disks WHERE id = 'v'").Scan(&state))
			if state != "missing" {
				t.Errorf("the dying disk: %s, want missing", state)
			}
			var rowsAfter, opsAfter string
			mustDo(t, db.QueryRowContext(t.Context(), rowsSQL).Scan(&rowsAfter))
			mustDo(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM ops").Scan(&opsAfter))
			if rowsAfter != rows {
				t.Errorf("the copies' rows: %s, before: %s", rowsAfter, rows)
			}
			if opsAfter != ops {
				t.Errorf("%s operations journaled, %s before", opsAfter, ops)
			}
			unmountWhenFree(t, pool)
			m.heal(t)
		})
	}
}

// snapshotOrError lists the files below root by path relative to it, and gives the first error a walk meets.
func snapshotOrError(root string) (map[string]bool, error) {
	out := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			out[rel] = true
		}
		return nil
	})
	return out, err
}
