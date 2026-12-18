package catalog

import "testing"

// The rows a folder's removal reads and drops: the inode a disk's row of a folder Atoll made records (OwnFolder),
// whether the catalog holds nothing of a disk below a folder (NothingBelow), and the row of a folder a disk never read
// again no longer holds (DropFolderEntry), taken away only where it records that folder, or none.
func TestTheRowsOfAFolderARemovalReadsAndDrops(t *testing.T) {
	disks := `INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
		('t1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online'), ('t2', 'b', 'ext4', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`
	folder := func(disk, by, key string) string {
		return `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, file_key) VALUES (CAST('D' AS BLOB), '` + disk + `', 'dir', 493, 5, '` + by + `', ` + key + `)`
	}
	t.Run("OwnFolder", func(t *testing.T) {
		for _, tc := range []struct {
			name, row, key string
			own            bool
		}{
			{"no row", "", "", false},
			{"Atoll's, keyed", folder("t1", "atoll", "'7'"), "7", true},
			{"Atoll's, its key null", folder("t1", "atoll", "NULL"), "", false},
			{"Atoll's, its key empty", folder("t1", "atoll", "''"), "", false},
			{"a user's, keyed", folder("t1", "user", "'7'"), "", false},
			{"Atoll's on another disk", folder("t2", "atoll", "'7'"), "", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := openForOps(t)
				b.exec(disks)
				if tc.row != "" {
					b.exec(tc.row)
				}
				key, own, err := OwnFolder(t.Context(), b.sql(), "t1", "D")
				if err != nil {
					t.Fatal(err)
				}
				if key != tc.key || own != tc.own {
					t.Errorf("OwnFolder: %q, %v, want %q, %v", key, own, tc.key, tc.own)
				}
			})
		}
	})
	t.Run("NothingBelow", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			rows    []string
			nothing bool
		}{
			{"nothing", nil, true},
			{"the folder alone", []string{folder("t1", "user", "'7'")}, true},
			{"a copy below", []string{copyRow("D/x", "t1", "'ok'", "NULL", "NULL")}, false},
			{"a copy below on another disk", []string{copyRow("D/x", "t2", "'ok'", "NULL", "NULL")}, true},
			{"a folder below", []string{entryRow("D/E", "t1", "dir")}, false},
			{"an ignored file below", []string{entryRow("D/i.tmp", "t1", "ignored")}, false},
			{"a folder below on another disk", []string{entryRow("D/E", "t2", "dir")}, true},
			{"a folder beside", []string{entryRow("D0", "t1", "dir")}, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := openForOps(t)
				b.exec(disks)
				for _, row := range tc.rows {
					b.exec(row)
				}
				nothing, err := NothingBelow(t.Context(), b.sql(), "t1", "D")
				if err != nil {
					t.Fatal(err)
				}
				if nothing != tc.nothing {
					t.Errorf("nothing below D on t1: %v, want %v", nothing, tc.nothing)
				}
			})
		}
	})
	t.Run("DropFolderEntry", func(t *testing.T) {
		for _, tc := range []struct {
			name, key, drop string
			gone            bool
		}{
			{"the folder it records", "'7'", "7", true},
			{"another folder", "'7'", "8", false},
			{"no folder named", "'7'", "", true},
			{"a row with no key", "NULL", "8", true},
			{"a row with an empty key", "''", "8", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := openForOps(t)
				b.exec(disks)
				b.exec(folder("t1", "user", tc.key))
				b.exec(folder("t2", "user", tc.key))
				if err := DropFolderEntry(t.Context(), b.sql(), "t1", "D", tc.drop); err != nil {
					t.Fatal(err)
				}
				var left, other int
				if err := b.sql().QueryRowContext(t.Context(), "SELECT count(*) FROM entries WHERE disk_id = 't1'").Scan(&left); err != nil {
					t.Fatal(err)
				}
				if err := b.sql().QueryRowContext(t.Context(), "SELECT count(*) FROM entries WHERE disk_id = 't2'").Scan(&other); err != nil {
					t.Fatal(err)
				}
				if (left == 0) != tc.gone || other != 1 {
					t.Errorf("rows left on t1: %d, on t2: %d; want t1's gone: %v, t2's kept", left, other, tc.gone)
				}
			})
		}
	})
}
