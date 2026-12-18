package catalog

import "testing"

// What a removal of the view's take-in reads of a disk below the folder it removed (conformance/models/README.md, flaw
// 102, "filled-kept"): what its last walk found there, a copy at its file's path or at an old one, whatever its state,
// or an entry, and only of that disk, only below that folder. A copy yet to make, or one whose clock runs, its last
// look not finding it there, is not there.
func TestFoundBelowReadsWhatAWalkFoundThere(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rows  []string
		found bool
	}{
		{"nothing", nil, false},
		{"a copy at its path", []string{copyRow("D/x", "t1", "'ok'", "NULL", "NULL")}, true},
		{"a stale copy at its path", []string{copyRow("D/x", "t1", "'stale'", "NULL", "NULL")}, true},
		{"a copy deeper below", []string{copyRow("D/E/x", "t1", "'ok'", "NULL", "NULL")}, true},
		{"a copy yet to make", []string{copyRow("D/x", "t1", "'pending'", "NULL", "NULL")}, false},
		{"a copy whose clock runs", []string{copyRow("D/x", "t1", "'ok'", "9", "NULL")}, false},
		{"a copy at an old path below", []string{copyRow("A/x", "t1", "'ok'", "NULL", "CAST('D/x' AS BLOB)")}, true},
		{"a copy below that has not left its old path", []string{copyRow("D/x", "t1", "'ok'", "NULL", "CAST('A/x' AS BLOB)")}, false},
		{"a copy at an old path below whose clock runs", []string{copyRow("A/x", "t1", "'ok'", "9", "CAST('D/x' AS BLOB)")}, false},
		{"a copy of another disk", []string{copyRow("D/x", "t2", "'ok'", "NULL", "NULL")}, false},
		{"a copy of another disk at an old path below", []string{copyRow("A/x", "t2", "'ok'", "NULL", "CAST('D/x' AS BLOB)")}, false},
		{"a copy beside, its folder's name longer", []string{copyRow("DD/x", "t1", "'ok'", "NULL", "NULL")}, false},
		{"a copy at the folder's own name", []string{copyRow("D", "t1", "'ok'", "NULL", "NULL")}, false},
		{"a folder below", []string{entryRow("D/E", "t1", "dir")}, true},
		{"an ignored file below", []string{entryRow("D/i.tmp", "t1", "ignored")}, true},
		{"the folder alone", []string{entryRow("D", "t1", "dir")}, false},
		{"a folder below on another disk", []string{entryRow("D/E", "t2", "dir")}, false},
		{"a folder beside", []string{entryRow("D0", "t1", "dir")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openForOps(t)
			b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
				('t1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online'), ('t2', 'b', 'ext4', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`)
			for _, row := range tc.rows {
				b.exec(row)
			}
			found, err := FoundBelow(t.Context(), b.sql(), "t1", "D")
			if err != nil {
				t.Fatal(err)
			}
			if found != tc.found {
				t.Errorf("found below D on t1: %v, want %v", found, tc.found)
			}
		})
	}
}

// copyRow inserts a file at a path with one copy on a disk, of a state, its clock's start and its old path given as
// SQL.
func copyRow(path, disk, state, goneNS, oldPath string) string {
	return `INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
			VALUES (1, CAST('` + path + `' AS BLOB), 10, 5, 1, 'deferred', 'ok', 1, 1);
		INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, gone_ns, old_lpath, mode, uid, gid)
			VALUES (1, '` + disk + `', 10, 5, 'user', 1, ` + state + `, ` + goneNS + `, ` + oldPath + `, 420, 0, 0)`
}

// entryRow inserts an entry of a kind at a path on a disk.
func entryRow(path, disk, kind string) string {
	return `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('` + path + `' AS BLOB), '` + disk + `', '` + kind + `', 493, 5, 'user')`
}
