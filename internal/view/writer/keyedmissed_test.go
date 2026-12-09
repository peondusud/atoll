package writer

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// A folder's rename through the view keys a holder it looked at that holds no folder at the old name, or another than
// its check found there, put at that name since: with the folder its check found there, else with the one the disk's
// entry records there (catalog.ViewLeftKey), so that whatever else stands at the old name there is a user's, which no
// pass carries the rename to, and only the folder the rename was about follows it there (specs.md §21.2; the review of
// 2026-12-09 of scrutineer's fixes, its finding 2, the maintainer's remedy that day). Before, such a holder stayed
// unkeyed, as one the view held no handle on, and a pass took a folder born before the rename, put at the old name there
// by an account that could not move it itself, for the one the rename missed, and carried the rename to it. Films is on
// t1 and t2; t1 renames it, and on t2 the folder goes, before the check or after it, and another may take its name
// after it, before the rename's look there, the second call of fsx on t2 that names Films.
func TestAFolderRenameKeysAHolderWhoseFolderWentSinceItsCheck(t *testing.T) {
	for _, tc := range []struct {
		name string
		// whether the folder goes before the check, its entry still recording it, or after it
		before bool
		// whether another folder takes its name after the check
		plant bool
		// whether the entry records the folder by its inode, as a walk does
		entry bool
		// whether the holder is keyed with the folder that went
		keyed bool
	}{
		{"gone since the check", false, false, false, true},
		{"another folder since the check", false, true, false, true},
		{"none at the check, another since", true, true, true, true},
		{"none at the check, nor since", true, false, true, true},
		{"none at the check, and no inode in its entry", true, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "ext4", "", 50, 500)
			ctx := t.Context()
			inode := func(path string) string {
				t.Helper()
				info, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				return strconv.FormatUint(info.Sys().(*syscall.Stat_t).Ino, 10) //nolint:forcetypeassert // Linux only
			}
			media := filepath.Join(b.mount["t2"], "media")
			films, old, planted := filepath.Join(media, "Films"), filepath.Join(media, "Films.old"), filepath.Join(media, "Planted")
			want := map[string]string{"t1": inode(filepath.Join(b.mount["t1"], "media", "Films")), "t2": ""}
			if tc.keyed {
				want["t2"] = inode(films)
			}
			if tc.entry {
				if _, err := b.w.db.ExecContext(ctx, "UPDATE entries SET file_key = ? WHERE lpath = CAST('Films' AS BLOB) AND disk_id = 't2'", inode(films)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.plant {
				if err := os.Mkdir(planted, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tc.before {
				if err := os.Rename(films, old); err != nil {
					t.Fatal(err)
				}
			}
			calls := b.swapAt("t2", "", "Films", 2, func() {
				if !tc.before {
					if err := os.Rename(films, old); err != nil {
						t.Error(err)
					}
				}
				if tc.plant {
					if err := os.Rename(planted, films); err != nil {
						t.Error(err)
					}
				}
			})
			if err := b.w.Rename(ctx, "Films", "Movies", false, root); err != nil {
				t.Fatalf("%v, at the calls %v", err, calls())
			}
			if _, err := os.Lstat(filepath.Join(b.mount["t1"], "media", "Movies")); err != nil {
				t.Errorf("Movies on t1: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(media, "Movies")); !os.IsNotExist(err) {
				t.Errorf("Movies on t2: %v, at the calls %v", err, calls())
			}
			if _, err := os.Lstat(old); err != nil {
				t.Errorf("Films.old on t2: %v", err)
			}
			if _, err := os.Lstat(films); tc.plant == os.IsNotExist(err) {
				t.Errorf("Films on t2: %v, at the calls %v", err, calls())
			}
			rows, err := b.w.db.QueryContext(ctx, `SELECT h.disk_id, COALESCE(h.folder_key, '') FROM view_holders h
				JOIN view_ops o ON o.id = h.view_op_id WHERE o.kind = 'rename' AND o.folder = 1 ORDER BY h.disk_id`)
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
				t.Errorf("the rename keyed %v, not %v, at the calls %v", got, want, calls())
			}
		})
	}
}
