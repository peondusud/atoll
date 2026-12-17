package writer

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// useDisk runs f on the view's handle on a disk of the bench.
func (b *bench) useDisk(disk string, f func(d *ops.Disk)) {
	b.t.Helper()
	if err := b.w.handles.Use(disk, func(d *ops.Disk) error { f(d); return nil }); err != nil {
		b.t.Fatal(err)
	}
}

// A folder's removal left planned is done once its folder is gone from the disk its journal names, or holds there
// what is no folder, and undone while that disk still holds a folder there (resolve; specs.md §21.2; observation 10 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-06, "rmdir-reached").
func TestARemovalLeftPlannedIsDoneOnceItsFolderIsGone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		at    func(b *bench, films string)
		state string
	}{
		{"its folder there", func(*bench, string) {}, catalog.OpUndone},
		{"its folder gone", func(b *bench, films string) {
			if err := os.RemoveAll(films); err != nil {
				b.t.Fatal(err)
			}
		}, catalog.OpDone},
		{"a file there", func(b *bench, films string) {
			if err := os.RemoveAll(films); err != nil {
				b.t.Fatal(err)
			}
			mustWrite(b.t, films, "a file")
		}, catalog.OpDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			tc.at(b, filepath.Join(b.mount["t1"], "media", "Films"))
			b.useDisk("t1", func(d *ops.Disk) {
				state, _, err := b.w.resolve(t.Context(), d, &catalog.ViewOp{Kind: catalog.ViewRmdir, Disk: "t1", Path: "Films", Folder: true}, nil)
				if err != nil || state != tc.state {
					t.Errorf("%s, %v, want %s", state, err, tc.state)
				}
			})
		})
	}
}

// What an operation of ops sent to the trash is there while the trash holds, at its path there, the file of the inode
// the operation names; another file there, nothing there, or an operation the journal does not know, is not
// (trashed; specs.md §17).
func TestTheTrashHoldsWhatAnOperationSentThereByItsInode(t *testing.T) {
	for _, tc := range []struct {
		name string
		// put puts a file at the operation's path in t1's trash; key is the inode the operation names, "" for the
		// file's own; id, the operation looked up.
		put     bool
		key     string
		id      int64
		trashed bool
	}{
		{"its file there", true, "", 1, true},
		{"another file there", true, "1", 1, false},
		{"nothing there", false, "1", 1, false},
		{"an operation unknown", true, "", 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			key := tc.key
			if tc.put {
				at := filepath.Join(b.mount["t1"], "Atoll", "trash", "2026", "a.mkv")
				if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
					t.Fatal(err)
				}
				mustWrite(t, at, "trashed")
				info, err := os.Stat(at)
				if err != nil {
					t.Fatal(err)
				}
				if key == "" {
					key = fmt.Sprintf("%d", info.Sys().(*syscall.Stat_t).Ino)
				}
			}
			b.exec(`INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES (1, 't1', 'trash', CAST('Films/a.mkv' AS BLOB), CAST('2026/a.mkv' AS BLOB), ?, 1, 'done')`, key)
			b.useDisk("t1", func(d *ops.Disk) {
				got, err := b.w.trashed(t.Context(), d, tc.id)
				if err != nil || got != tc.trashed {
					t.Errorf("%v, %v, want %v", got, err, tc.trashed)
				}
			})
		})
	}
}

// A folder's removal its reprise resolves undone, its folder still there, keys none of its holders: only one resolved
// done keys those its run never reached (Reprise, keyUnreached; flaw 54, the maintainer's remedy of 2026-12-08).
func TestARemovalResolvedUndoneKeysNoHolder(t *testing.T) {
	b := newBench(t, "ext4")
	b.exec(`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES (5, 'rmdir', 't1', CAST('Films' AS BLOB), NULL, 1, NULL, 'planned', 1)`)
	b.exec(`INSERT INTO view_holders(view_op_id, disk_id, folder_key) VALUES (5, 't1', NULL), (5, 't2', NULL)`)
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := b.viewStates("rmdir"); len(got) != 1 || got[0] != catalog.OpUndone {
		t.Fatalf("the removal: %v, want it undone", got)
	}
	var keyed int
	if err := b.w.db.QueryRowContext(t.Context(), `SELECT count(*) FROM view_holders WHERE view_op_id = 5 AND folder_key IS NOT NULL`).Scan(&keyed); err != nil {
		t.Fatal(err)
	}
	if keyed != 0 {
		t.Errorf("%d holders keyed by a removal undone", keyed)
	}
}
