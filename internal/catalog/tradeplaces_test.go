package catalog

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
)

func linkedRows(t *testing.T) *testDB {
	t.Helper()
	b := openForOps(t)
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online')`)
	for i, at := range []struct{ path, old string }{{"b", "a"}, {"a", "b"}, {"c", ""}} {
		id := i + 1
		b.exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, ?, 1, 1, 1, 'deferred', 'ok', 1, 1)", id, []byte(at.path))
		var old any
		if at.old != "" {
			old = []byte(at.old)
		}
		b.exec("INSERT INTO copies(file_id, disk_id, old_lpath, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state, gone_ns, gone_kind) VALUES (?, 'u1', ?, '7', 3, 1, 1, 1, 'user', 1, 'ok', 4, 'moved')", id, old)
	}
	return b
}

func (b *testDB) places() string {
	b.t.Helper()
	rows, err := b.sql().QueryContext(b.t.Context(), "SELECT file_id, COALESCE(CAST(old_lpath AS TEXT), '-'), old_lpath_key IS NOT NULL, gone_ns IS NOT NULL OR gone_kind IS NOT NULL FROM copies ORDER BY file_id")
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := ""
	for rows.Next() {
		var id int
		var old string
		var key, gone bool
		if err := rows.Scan(&id, &old, &key, &gone); err != nil {
			b.t.Fatal(err)
		}
		out += fmt.Sprintf("%d:%s:%v:%v ", id, old, key, gone)
	}
	if err := rows.Err(); err != nil {
		b.t.Fatal(err)
	}
	return out
}

func waiting(id int64, place, target string) *RenameRow {
	return &RenameRow{FileID: id, Place: place, Target: target, FileKey: sql.NullString{String: "7", Valid: true}}
}

func TestTwoCopiesOfOneInodeTradePlaces(t *testing.T) {
	for _, tc := range []struct {
		name   string
		second *RenameRow
		held   string
		want   string
	}{
		{"a swap", waiting(2, "b", "a"), "", "1:-:false:false 2:-:false:false 3:-:false:true "},
		{"a step round a longer cycle", waiting(2, "b", "z"), "", "1:-:false:false 2:a:true:false 3:-:false:true "},
		{"the view at one name", waiting(2, "b", "a"), "b", "1:a:false:true 2:b:false:true 3:-:false:true "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := linkedRows(t)
			if tc.held != "" {
				b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, at_ns, state) VALUES ('create', 'u1', ?, 0, 1, 'planned')", []byte(tc.held))
			}
			err := TradePlaces(t.Context(), b.sql(), "u1", waiting(1, "a", "b"), tc.second, &ViewHold{})
			if held := errors.Is(err, ErrViewHolds); held != (tc.held != "") || (err != nil && !held) {
				t.Fatalf("it gave %v", err)
			}
			if got := b.places(); got != tc.want {
				t.Errorf("places %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOfTwoRowsAtOneNameTheOneThatWaitsIsMeant(t *testing.T) {
	b := linkedRows(t)
	b.exec("UPDATE copies SET old_lpath = NULL WHERE file_id = 1")
	row, err := CopyOf(t.Context(), b.sql(), "u1", "b", "7")
	if err != nil || row.FileID != 2 {
		t.Errorf("the copy at b is file %d, %v, want 2", row.FileID, err)
	}
	b.exec("INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES (9, 'u1', 'rename', ?, ?, '7', 1, 'planned')", []byte("b"), []byte("a"))
	if err := FinishRename(t.Context(), b.sql(), &Op{ID: 9, Disk: "u1", Kind: OpRename, Path: "b", Path2: "a", FileKey: "7"}, &RenameDone{Nlink: 3}, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := b.places(), "1:-:false:true 2:-:false:false 3:-:false:true "; got != want {
		t.Errorf("places %q, want %q", got, want)
	}
}
