package writer

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A folder made through the view is keyed on its disk before it is done, and a folder's removal keys each holder's
// folder before it removes it there: through its handle, the folder it holds at the name; with none, the folder the
// view's journal last put there, a make's here, else the one the disk's entry records there (catalog.ViewLeftKey), and
// that folder stays, for a pass to take away alone (specs.md §21.2; conformance/models/README.md, flaw 54 and observation 13, the maintainer's remedy of
// 2026-12-08, "keyed-left").
func TestTheViewKeysTheFoldersItMakesAndRemoves(t *testing.T) {
	for _, tc := range []struct {
		name         string
		free1, free2 int64
		// the disk the view makes the folder on, the one it then holds no handle on, and whether that one's entry
		// records another folder
		on, away string
		other    bool
	}{
		{"the folder the view made, on the disk it no longer reaches", 50, 500, "t2", "t2", true},
		{"the folder the entry records, on a disk the view made none on", 500, 50, "t1", "t2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "ext4", "", tc.free1, tc.free2)
			ctx := t.Context()
			keyOf := func(disk string) string {
				t.Helper()
				info, err := os.Lstat(filepath.Join(b.mount[disk], "media", "Series"))
				if err != nil {
					t.Fatal(err)
				}
				return fmt.Sprintf("%d", info.Sys().(*syscall.Stat_t).Ino) //nolint:forcetypeassert // Linux only
			}
			if _, err := b.w.Mkdir(ctx, "Series", 0o750, root); err != nil {
				t.Fatal(err)
			}
			made := keyOf(tc.on)
			var keyed string
			if err := b.w.db.QueryRowContext(ctx, `SELECT COALESCE(h.folder_key, '') FROM view_holders h JOIN view_ops o ON o.id = h.view_op_id
				WHERE o.kind = 'mkdir' AND h.disk_id = ?`, tc.on).Scan(&keyed); err != nil || keyed != made {
				t.Fatalf("the make keyed %q, not %s: %v", keyed, made, err)
			}
			// The other disk holds a folder at that name too, which its entry records.
			other := "t1"
			if tc.on == "t1" {
				other = "t2"
			}
			if err := os.Mkdir(filepath.Join(b.mount[other], "media", "Series"), 0o750); err != nil {
				t.Fatal(err)
			}
			entry := func(disk, key string) {
				t.Helper()
				if _, err := b.w.db.ExecContext(ctx, "INSERT OR REPLACE INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, file_key) VALUES (?, ?, 'dir', 493, 5, 'user', ?)",
					[]byte("Series"), disk, key); err != nil {
					t.Fatal(err)
				}
			}
			entry(other, keyOf(other))
			if tc.other {
				entry(tc.away, "999")
			}
			want := map[string]string{"t1": keyOf("t1"), "t2": keyOf("t2")}
			b.w.handles.Drop(tc.away)
			var logged lockedBuffer
			b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
			if err := b.w.Rmdir(ctx, "Series", root); err != nil {
				t.Fatal(err)
			}
			// Keyed, it says nothing of a folder left unkeyed.
			if text := logged.String(); strings.Contains(text, "stays unkeyed") {
				t.Errorf("the log:\n%s", text)
			}
			for disk := range want {
				there := true
				if _, err := os.Lstat(filepath.Join(b.mount[disk], "media", "Series")); os.IsNotExist(err) {
					there = false
				}
				if there != (disk == tc.away) {
					t.Errorf("Series on %s: %v", disk, there)
				}
			}
			rows, err := b.w.db.QueryContext(ctx, `SELECT h.disk_id, COALESCE(h.folder_key, '') FROM view_holders h
				WHERE h.view_op_id = (SELECT max(id) FROM view_ops WHERE kind = 'rmdir') ORDER BY h.disk_id`)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			got := map[string]string{}
			for rows.Next() {
				var disk, key string
				if err := rows.Scan(&disk, &key); err != nil {
					t.Fatal(err)
				}
				got[disk] = key
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if len(got) != 2 || got["t1"] != want["t1"] || got["t2"] != want["t2"] {
				t.Errorf("the removal keyed %v, not %v", got, want)
			}
		})
	}
}

// A folder's removal left planned at its first holder, which holds no folder at the name, is resolved done by its
// reprise ("rmdir-reached"), and keys then each holder its run never keyed, as Rmdir keys one it holds no handle on:
// through its handle, the folder there; with none, the one the journal or the entry gives (keyLeft). A pass takes that
// folder away alone, once it is empty (specs.md §21.2; conformance/models/README.md, flaw 54, the maintainer's remedy
// of 2026-12-08, "keyed-left"). Before, such a holder's folder stayed unkeyed, which no pass took away, and the removal
// was never taken in (TLC, ViewNamesRmdirLive, 2026-12-08).
func TestARemovalResolvedDoneKeysTheHoldersItNeverReached(t *testing.T) {
	for _, tc := range []struct {
		name   string
		handle bool
	}{
		{"through its handle", true},
		{"with no handle, by its entry", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			ctx := t.Context()
			if err := os.MkdirAll(filepath.Join(b.mount["t2"], "media", "Shows", "D"), 0o755); err != nil {
				t.Fatal(err)
			}
			key := strconv.FormatUint(b.inode("t2", "Shows/D"), 10)
			if _, err := b.w.db.ExecContext(ctx, "INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, file_key) VALUES (?, 't2', 'dir', 493, 5, 'user', ?)",
				[]byte("Shows/D"), key); err != nil {
				t.Fatal(err)
			}
			v := &catalog.ViewOp{Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1", "t2"}}
			if err := catalog.BeginViewOp(ctx, b.w.db, v); err != nil {
				t.Fatal(err)
			}
			if !tc.handle {
				b.w.handles.Drop("t2")
			}
			if err := b.w.Recheck(ctx, everything); err != nil {
				t.Fatal(err)
			}
			var state, keyed string
			if err := b.w.db.QueryRowContext(ctx, `SELECT o.state, COALESCE(h.folder_key, '') FROM view_ops o JOIN view_holders h ON h.view_op_id = o.id
				WHERE o.id = ? AND h.disk_id = 't2'`, v.ID).Scan(&state, &keyed); err != nil {
				t.Fatal(err)
			}
			if state != catalog.OpDone || keyed != key {
				t.Errorf("the removal resolved %s, t2 keyed %q, not done and %s", state, keyed, key)
			}
		})
	}
}
