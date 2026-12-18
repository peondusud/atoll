package catalog

import "testing"

// What a folder's rename of the view reads of a holder below the folder it keyed at the new name
// (conformance/models/README.md, flaw 103, "empty-new"): a copy the catalog places there, made or yet to make, at its
// file's path or at an old one, an entry, and only of that disk, only below that folder; or a copy of that disk
// anywhere whose clock runs as moved or uncertain, which may sit there.
func TestPlacedBelowReadsWhatTheCatalogPlacesThereOrMay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rows   []string
		placed bool
	}{
		{"nothing", nil, false},
		{"a copy at its path", []string{copyRow("D/x", "t1", "'ok'", "NULL", "NULL")}, true},
		{"a copy deeper below", []string{copyRow("D/E/x", "t1", "'ok'", "NULL", "NULL")}, true},
		{"a copy yet to make", []string{copyRow("D/x", "t1", "'pending'", "NULL", "NULL")}, true},
		{"a copy at an old path below", []string{copyRow("A/x", "t1", "'ok'", "NULL", "CAST('D/x' AS BLOB)")}, true},
		{"a copy below that has not left its old path", []string{copyRow("D/x", "t1", "'ok'", "NULL", "CAST('A/x' AS BLOB)")}, false},
		{"a copy below gone", []string{clockRow("D/x", "t1", "gone")}, false},
		{"a copy below gone as Atoll's own", []string{clockRow("D/x", "t1", "own")}, false},
		{"a copy elsewhere moved", []string{clockRow("A/x", "t1", "moved")}, true},
		{"a copy elsewhere uncertain", []string{clockRow("A/x", "t1", "uncertain")}, true},
		{"a copy elsewhere gone", []string{clockRow("A/x", "t1", "gone")}, false},
		{"a copy of another disk", []string{copyRow("D/x", "t2", "'ok'", "NULL", "NULL")}, false},
		{"a copy of another disk moved", []string{clockRow("A/x", "t2", "moved")}, false},
		{"a copy beside, its folder's name longer", []string{copyRow("DD/x", "t1", "'ok'", "NULL", "NULL")}, false},
		{"a copy at the folder's own name", []string{copyRow("D", "t1", "'ok'", "NULL", "NULL")}, false},
		{"a folder below", []string{entryRow("D/E", "t1", "dir")}, true},
		{"an ignored file below", []string{entryRow("D/i.tmp", "t1", "ignored")}, true},
		{"the folder alone", []string{entryRow("D", "t1", "dir")}, false},
		{"a folder below on another disk", []string{entryRow("D/E", "t2", "dir")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openForOps(t)
			b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
				('t1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online'), ('t2', 'b', 'ext4', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`)
			for _, row := range tc.rows {
				b.exec(row)
			}
			placed, err := PlacedBelow(t.Context(), b.sql(), "t1", "D")
			if err != nil {
				t.Fatal(err)
			}
			if placed != tc.placed {
				t.Errorf("placed below D on t1: %v, want %v", placed, tc.placed)
			}
		})
	}
}

// clockRow inserts a file at a path with one copy on a disk whose clock runs, of a kind.
func clockRow(path, disk, kind string) string {
	return `INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
			VALUES (1, CAST('` + path + `' AS BLOB), 10, 5, 1, 'deferred', 'ok', 1, 1);
		INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, gone_ns, gone_kind, mode, uid, gid)
			VALUES (1, '` + disk + `', 10, 5, 'user', 1, 'ok', 9, '` + kind + `', 420, 0, 0)`
}
