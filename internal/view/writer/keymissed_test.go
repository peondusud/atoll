package writer

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
)

// A holder of a folder the view renames that holds at the old name no folder, or another than its check found there,
// is keyed with the folder its check found there, else as keyLeft gives it; a holder neither gives a folder for stays
// unkeyed, never keyed with nothing, nor with a file's inode (keyMissed; specs.md §21.2; the review of 2026-12-09 of
// scrutineer's fixes, its finding 2).
func TestAHolderARenameMissedIsKeyedWithTheFolderItsCheckFound(t *testing.T) {
	for _, tc := range []struct {
		name string
		seen ops.Checked
		want string
	}{
		{"its folder looked at", ops.Checked{"Films": {Found: true, Kind: fsx.KindDir, Ino: 7}}, "7"},
		{"a file looked at there", ops.Checked{"Films": {Found: true, Kind: fsx.KindFile, Ino: 9}}, "unkeyed"},
		{"nothing there", ops.Checked{"Films": {}}, "unkeyed"},
		{"not looked at", ops.Checked{}, "unkeyed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.exec(`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES (5, 'rename', 't1', CAST('Films' AS BLOB), CAST('Movies' AS BLOB), 1, NULL, 'planned', 1)`)
			b.exec(`INSERT INTO view_holders(view_op_id, disk_id) VALUES (5, 't1'), (5, 't2')`)
			var logged lockedBuffer
			b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
			b.w.keyMissed(t.Context(), &catalog.ViewOp{ID: 5, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true}, "t1", tc.seen)
			var got string
			if err := b.w.db.QueryRowContext(t.Context(), `SELECT COALESCE(folder_key, 'unkeyed') FROM view_holders WHERE view_op_id = 5 AND disk_id = 't1'`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("t1 keyed %q, want %q", got, tc.want)
			}
			// Keyed, or unkeyed as nothing gives a folder, nothing failed: the log says nothing.
			if text := logged.String(); strings.Contains(text, "stays unkeyed") {
				t.Errorf("the log:\n%s", text)
			}
		})
	}
}

// A holder of a folder the view removes that it holds no handle on, of which neither the view's journal nor the disk's
// entry knows the folder, stays unkeyed, never keyed with nothing (keyLeft; the maintainer's remedy of 2026-12-08,
// "keyed-left").
func TestAHolderOfARemovalNothingKnowsStaysUnkeyed(t *testing.T) {
	b := newBench(t, "ext4")
	b.exec(`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES (5, 'rmdir', 't1', CAST('Films' AS BLOB), NULL, 1, NULL, 'planned', 1)`)
	b.exec(`INSERT INTO view_holders(view_op_id, disk_id) VALUES (5, 't1')`)
	b.w.keyLeft(t.Context(), &catalog.ViewOp{ID: 5, Kind: catalog.ViewRmdir, Disk: "t1", Path: "Films", Folder: true}, "t1")
	var got string
	if err := b.w.db.QueryRowContext(t.Context(), `SELECT COALESCE(folder_key, 'unkeyed') FROM view_holders WHERE view_op_id = 5`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "unkeyed" {
		t.Errorf("t1 keyed %q", got)
	}
}

// A folder's removal its reprise resolves done keys each holder its run never keyed with the folder there, past one
// keyed already; one that holds there no folder, but a file, stays unkeyed (keyUnreached; flaw 54, the maintainer's
// remedy of 2026-12-08, "keyed-left").
func TestARemovalResolvedDoneKeysEachHolderPastOneKeyed(t *testing.T) {
	for _, tc := range []struct {
		name string
		file bool
		want string
	}{
		{"a folder there", false, "its inode"},
		{"a file there", true, "unkeyed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			films := filepath.Join(b.mount["t2"], "media", "Films")
			if tc.file {
				if err := os.RemoveAll(films); err != nil {
					t.Fatal(err)
				}
				mustWrite(t, films, "a file")
			}
			info, err := os.Stat(films)
			if err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if want == "its inode" {
				want = fmt.Sprintf("%d", info.Sys().(*syscall.Stat_t).Ino)
			}
			b.exec(`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES (5, 'rmdir', 't1', CAST('Films' AS BLOB), NULL, 1, NULL, 'planned', 1)`)
			b.exec(`INSERT INTO view_holders(view_op_id, disk_id, folder_key) VALUES (5, 't1', '5'), (5, 't2', NULL)`)
			b.w.keyUnreached(t.Context(), &catalog.ViewOp{ID: 5, Kind: catalog.ViewRmdir, Disk: "t1", Path: "Films", Folder: true,
				Holders: []string{"t1", "t2"}, HolderKeys: map[string]string{"t1": "5"}})
			var got string
			if err := b.w.db.QueryRowContext(t.Context(), `SELECT COALESCE(folder_key, 'unkeyed') FROM view_holders WHERE view_op_id = 5 AND disk_id = 't2'`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("t2 keyed %q, want %q", got, want)
			}
		})
	}
}
