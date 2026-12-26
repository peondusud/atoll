package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

const (
	newCopyFiles = "SELECT id || ':' || CAST(lpath AS TEXT) || '=' || state || '/' || size FROM files ORDER BY id"
	newCopyRows  = "SELECT file_id || '@' || disk_id || COALESCE('#' || file_key, '') FROM copies ORDER BY file_id, disk_id"
)

func newCopyPool(t *testing.T, queries ...string) *testDB {
	t.Helper()
	b := &testDB{t: t, db: open(t)}
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
		('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online'), ('u2', 'b', 'ext4', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`)
	b.exec(`INSERT INTO files(id, lpath, lpath_key, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES
		(1, CAST('a' AS BLOB), 'A', 10, 5, 1, 'deferred', 'ok', 1, 1), (2, CAST('b' AS BLOB), 'B', 10, 5, 1, 'deferred', 'ok', 1, 1),
		(3, CAST('c' AS BLOB), 'C', 10, 5, 1, 'deferred', 'conflict', 1, 1)`)
	b.exec(`INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES
		(1, 'u1', '11', 1, 10, 5, 6, 'user', 1, 'ok'), (2, 'u1', '12', 1, 10, 5, 6, 'user', 1, 'ok'), (3, 'u1', '13', 1, 10, 5, 6, 'user', 1, 'ok')`)
	for _, q := range queries {
		b.exec(q)
	}
	return b
}

func TestWhatAWalkMakesOfACopyNewToItsDisk(t *testing.T) {
	const (
		others  = " 2:b=ok/10 3:c=conflict/10"
		rows    = " 2@u1#12 3@u1#13"
		leaving = "INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES ('trash', 1, 'u1', 'u1', 'queued', 'deleted')"
		lost    = "UPDATE disks SET state = 'failed' WHERE id = 'u1'"
	)
	moved := func(id int, kind, disk, from, to, key string, folder int, presented string) string {
		op := "NULL"
		if kind == "replace" {
			op = "(SELECT max(id) FROM ops)"
		}
		return fmt.Sprintf(`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, presented_id)
			VALUES (%d, '%s', '%s', CAST('%s' AS BLOB), CAST('%s' AS BLOB), %d, '%s', %s, 'done', 9, %s)`, id, kind, disk, from, to, folder, key, op, presented)
	}
	landing := func(id int, disk string) string {
		return fmt.Sprintf("INSERT INTO ops(id, disk_id, kind, path, started_ns, state) VALUES (%d, '%s', 'rename', CAST('x' AS BLOB), 1, 'done')", id, disk)
	}
	trashed := func(id int, disk, key string) string {
		return fmt.Sprintf("INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (%d, '%s', 'trash', CAST('a' AS BLOB), '%s', 1, 'done')", id, disk, key)
	}
	over := func(more ...string) []string {
		return append(more[:len(more):len(more)], moved(1, "replace", "u1", "b", "a", "12", 0, "1"), landing(2, "u2"), moved(2, "replace", "u2", "tmp", "a", "k", 0, "2"),
			"DELETE FROM copies WHERE file_id = 2", "DELETE FROM files WHERE id = 2")
	}
	const onU3 = `INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
		('u3', 'c', 'ext4', '/c', 'media', 'Atoll', 'data', 2, '[]', 'online')`
	const alone, joined = "1@u1#11 3@u1#13", "1@u1#11 1@u2#k 3@u1#13"
	made := "INSERT INTO view_ops(id, kind, disk_id, lpath, folder, state, at_ns) VALUES (1, 'create', 'u2', CAST('n' AS BLOB), 0, 'done', 9)"
	for _, tc := range []struct {
		name  string
		setup []string
		size  int64
		files string
		rows  string
		said  string
	}{
		{"the file's size", nil, 10, "1:a=ok/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []"},
		{"another size", nil, 7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []"},
		{"another size, the file's deletion decided", []string{leaving}, 7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []"},
		{
			"a save there of the file there",
			[]string{landing(1, "u2"), moved(2, "replace", "u2", "tmp", "a", "k", 0, "1")},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{
			"a save there that names no file",
			[]string{landing(1, "u2"), moved(2, "replace", "u2", "tmp", "a", "k", 0, "NULL")},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{
			"a save there of what the catalog did not hold",
			[]string{landing(1, "u2"), moved(2, "replace", "u2", "tmp", "a", "k", 0, "0")},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{
			"a save there of another file, renamed onto it since the view deleted the file there",
			[]string{
				"INSERT INTO ops(id, disk_id, kind, path, started_ns, state) VALUES (1, 'u1', 'trash', CAST('a' AS BLOB), 1, 'done')",
				"INSERT INTO view_ops(id, kind, disk_id, lpath, folder, file_key, op_id, state, at_ns) VALUES (1, 'unlink', 'u1', CAST('a' AS BLOB), 0, '11', 1, 'done', 9)",
				landing(2, "u2"),
				moved(2, "rename", "u1", "b", "a", "12", 0, "NULL"),
				moved(3, "replace", "u2", "tmp", "a", "k", 0, "2"),
			},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{
			"a save there of another file",
			[]string{landing(1, "u2"), moved(2, "replace", "u2", "tmp", "a", "k", 0, "2")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"a save of the file the view brought back there",
			[]string{made, landing(1, "u2"), moved(2, "replace", "u2", "tmp", "z", "k", 0, "1"), moved(3, "rename", "u2", "z", "a", "k", 0, "NULL")},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{
			"a save of the file elsewhere, another file renamed there since",
			[]string{landing(1, "u2"), moved(2, "replace", "u2", "tmp", "z", "k", 0, "1"), moved(3, "rename", "u2", "y", "a", "other", 0, "NULL")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{"the file renamed away through the view", []string{moved(1, "rename", "u1", "a", "z", "11", 0, "NULL")}, 7, "1:a=ok/10" + others, "1@u1#11" + rows, "[] [a] []"},
		{
			"the file renamed away through the view, its deletion decided",
			[]string{leaving, moved(1, "rename", "u1", "a", "z", "11", 0, "NULL")},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{"a folder of that name renamed away through the view", []string{moved(1, "rename", "u1", "a", "z", "9", 1, "NULL")}, 10, "1:a=ok/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []"},
		{"the file lost with its disk", []string{lost}, 7, "2:b=ok/10 3:c=conflict/10 4:a=pending/7", "2@u1#12 3@u1#13 4@u2#k", "[] [] []"},
		{"the file lost with its disk, its deletion decided", []string{lost, leaving}, 7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []"},
		{
			"the file's copy on the disk still at its old name",
			[]string{"INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state, old_lpath, old_lpath_key) VALUES (1, 'u2', '21', 1, 10, 5, 6, 'atoll', 1, 'ok', CAST('o' AS BLOB), 'O')"},
			10, "1:a=ok/10" + others, "1@u1#11 1@u2#21" + rows, "[] [a] [a]",
		},
		{
			"the file replaced through the view by one it took back since, then saved again",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL")},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{
			"the file replaced so, then made again",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), strings.Replace(strings.Replace(made, "(1,", "(3,", 1), "'n'", "'a'", 1)},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{"the file replaced so, still to go, then a save over the one that replaced it, gone since", over(trashed(1, "u1", "11")), 7, "1:a=ok/10 3:c=conflict/10", alone, "[] [a] []"},
		{"the same, another copy of the file at its place since", over(trashed(1, "u1", "99")), 7, "1:a=conflict/10 3:c=conflict/10", joined, "[] [] []"},
		{"the same, the copy sent to the trash another file's", over(trashed(1, "u1", "13")), 7, "1:a=conflict/10 3:c=conflict/10", joined, "[] [] []"},
		{"the same, the copy sent to the trash on another disk", over(trashed(1, "u2", "11")), 7, "1:a=conflict/10 3:c=conflict/10", joined, "[] [] []"},
		{"the same, the disk of the copy sent to the trash failed", over(trashed(1, "u1", "11"), lost), 7, "3:c=conflict/10 4:a=pending/7", "3@u1#13 4@u2#k", "[] [] []"},
		{
			"the same, that disk failed, the file on another",
			over(trashed(1, "u1", "11"), lost, onU3, "INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (1, 'u3', '31', 1, 10, 5, 6, 'atoll', 1, 'ok')"),
			7, "1:a=ok/10 3:c=conflict/10", "1@u1#11 1@u3#31 3@u1#13", "[] [a] []",
		},
		{
			"the same, a copy of the file only to come on another",
			over(trashed(1, "u1", "11"), lost, onU3, "INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (1, 'u3', 'atoll', 1, 'pending')"),
			7, "3:c=conflict/10 4:a=pending/7", "3@u1#13 4@u2#k", "[] [] []",
		},
		{
			"another file replaced so, then a save",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "3"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"a file replaced so of which the journal says nothing",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "NULL"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the file replaced so, then a save of the view on another disk",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u1", "tmp", "a", "k", 0, "NULL")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the file replaced so, then a save of another inode",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "other", 0, "NULL")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the file replaced so after the save",
			[]string{landing(1, "u1"), moved(1, "rename", "u2", "tmp", "a", "k", 0, "NULL"), moved(2, "replace", "u1", "b", "a", "12", 0, "1"), moved(3, "rename", "u1", "a", "b", "12", 0, "NULL")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the file replaced so, the save still open",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL"), "UPDATE view_ops SET kind = 'create', lpath = lpath2, lpath2 = NULL, state = 'open' WHERE id = 3"},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{
			"the file replaced so, the save undone",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL"), "UPDATE view_ops SET state = 'undone' WHERE id = 3"},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the file replaced so, the save taken in",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL"), "UPDATE view_ops SET taken_ns = 9 WHERE id = 3"},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the file replaced so, a folder of no known inode renamed there since",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL"), "UPDATE view_ops SET folder = 1, file_key = NULL WHERE id = 3"},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the replacement undone, then a save",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL"), "UPDATE view_ops SET state = 'undone' WHERE id = 1", landing(2, "u1"), moved(4, "replace", "u1", "y", "a", "77", 0, "3")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the replacement taken in, then a save",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL"), "UPDATE view_ops SET taken_ns = 9 WHERE id = 1", landing(2, "u1"), moved(4, "replace", "u1", "y", "a", "77", 0, "3")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"the file replaced at another name, then a save",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL"), "UPDATE view_ops SET lpath2 = CAST('z' AS BLOB) WHERE id = 1", landing(2, "u1"), moved(4, "replace", "u1", "y", "a", "77", 0, "3")},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"a file in conflict replaced so, then a save",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), moved(2, "rename", "u1", "a", "b", "12", 0, "NULL"), moved(3, "rename", "u2", "tmp", "a", "k", 0, "NULL"), "UPDATE files SET state = 'conflict' WHERE id = 1"},
			7, "1:a=conflict/10" + others, "1@u1#11 1@u2#k" + rows, "[] [] []",
		},
		{
			"another file replaced there, its own deletion decided",
			[]string{leaving, landing(1, "u1"), moved(1, "replace", "u1", "y", "a", "77", 0, "3")},
			7, "1:a=ok/10" + others, "1@u1#11 1@u2" + rows, "[{1 6 1}] [] []",
		},
		{
			"a save of another file the view renamed there before",
			[]string{landing(1, "u1"), moved(1, "replace", "u1", "b", "a", "12", 0, "1"), landing(2, "u2"), moved(2, "replace", "u2", "tmp", "a", "k", 0, "2")},
			7, "1:a=ok/10" + others, "1@u1#11" + rows, "[] [a] []",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newCopyPool(t, tc.setup...)
			out, err := WriteWalk(t.Context(), b.sql(), "u2", 20, &Walk{Copies: []NewCopy{{Path: "a", Size: tc.size, MtimeNS: 5, CtimeNS: 6, FileKey: "k", Nlink: 1, Mode: 0o644}}})
			if err != nil {
				t.Fatal(err)
			}
			if got := rowsOf(t, b.sql(), newCopyFiles); got != tc.files {
				t.Errorf("the files: %s, want %s", got, tc.files)
			}
			if got := rowsOf(t, b.sql(), newCopyRows); got != tc.rows {
				t.Errorf("the copies: %s, want %s", got, tc.rows)
			}
			if got := fmt.Sprintf("%v %v %v", out.Again, out.NoRow, out.Behind); got != tc.said {
				t.Errorf("the walk says %s, want %s", got, tc.said)
			}
		})
	}
}

func TestARestoredCopyIsNoSecondRowOfItsFileOnTheDisk(t *testing.T) {
	b := newCopyPool(t, "INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state, old_lpath, old_lpath_key) VALUES (1, 'u2', 'atoll', 1, 'ok', CAST('o' AS BLOB), 'O')")
	err := inTransaction(t.Context(), b.sql(), func(tx *sql.Tx) error {
		return writeCopies(t.Context(), tx, "u2", 20, sql.NullInt64{}, []NewCopy{{Path: "a", Size: 10, FileKey: "k", Nlink: 1}}, nil)
	})
	if err == nil {
		t.Errorf("the copies: %s, want an error", rowsOf(t, b.sql(), newCopyRows))
	}
}

func TestWhatTheDisksAndTheirEntriesRecord(t *testing.T) {
	b := newCopyPool(t,
		`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state, marker_seen_ns) VALUES
			('u3', 'c', 'ext4', '/c', 'media', 'Atoll', 'data', 2, '[]', 'missing', 7), ('u4', 'd', 'ext4', '/d', 'media', 'Atoll', 'data', 3, '[]', 'missing', NULL)`,
		`INSERT INTO entries(lpath, lpath_key, disk_id, kind, mode, mtime_ns, created_by, file_key, btime_ns) VALUES (CAST('F' AS BLOB), 'F', 'u1', 'dir', 493, 5, 'user', '101', 4),
			(CAST('G' AS BLOB), 'G', 'u1', 'dir', 493, 5, 'user', NULL, NULL)`,
		`INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES (3, 'u1', 'create', CAST('a' AS BLOB), CAST('3.part' AS BLOB), '33', 3, 'planned')`)
	db := b.sql()
	ctx := t.Context()
	over, cancel := context.WithCancel(ctx)
	cancel()
	folder := func(ctx context.Context, path string) string {
		key, born, known, err := EntryFolderAt(ctx, db, "u1", path)
		return fmt.Sprintf("%q %d %v %v", key, born, known, err != nil)
	}
	first := func(v any, err error) string { return fmt.Sprintf("%v %v", v, err != nil) }
	for _, tc := range []struct{ name, got, want string }{
		{"the disks held missing", first(HeldMissing(ctx, db)), "map[u3:true u4:true] false"},
		{"the markers seen", first(MarkersSeen(ctx, db)), "map[u3:c] false"},
		{"an entry's inode", first(EntryKeyAt(ctx, db, "u1", "F")), "101 false"},
		{"an entry with no inode", first(EntryKeyAt(ctx, db, "u1", "G")), " false"},
		{"no entry", first(EntryKeyAt(ctx, db, "u1", "H")), " false"},
		{"an entry not read", first(EntryKeyAt(over, db, "u1", "F")), " true"},
		{"a folder", folder(ctx, "F"), `"101" 4 true false`},
		{"a folder with no inode", folder(ctx, "G"), `"" 0 false false`},
		{"no folder", folder(ctx, "H"), `"" 0 false false`},
		{"a folder not read", folder(over, "F"), `"" 0 false true`},
		{"a part", first(PartKey(ctx, db, "u1", "3.part")), "33 false"},
		{"no part", first(PartKey(ctx, db, "u1", "4.part")), " false"},
		{"a part not read", first(PartKey(over, db, "u1", "3.part")), " true"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, tc.got, tc.want)
		}
	}
}

func TestTheCopiesSavesPutAreRecordedPastThoseLeftAlone(t *testing.T) {
	b := newCopyPool(t, `INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (1, 'u2', 'atoll', 1, 'pending'), (2, 'u2', 'atoll', 1, 'pending')`,
		`INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) VALUES ('replicate', 1, 'u1', 'u2', 'running'), ('replicate', 2, 'u1', 'u2', 'queued')`)
	if err := RecordSaved(t.Context(), b.sql(), "u2", []SavedCopy{{FileID: 1, AtNS: 9}, {FileID: 3, AtNS: 9}, {FileID: 2, AtNS: 9}}); err != nil {
		t.Fatal(err)
	}
	if got, want := rowsOf(t, b.sql(), "SELECT file_id || '=' || state FROM copies WHERE disk_id = 'u2' ORDER BY file_id"), "1=pending 2=ok"; got != want {
		t.Errorf("the copies on the disk: %s, want %s", got, want)
	}
	if got, want := rowsOf(t, b.sql(), "SELECT file_id || '=' || state FROM jobs ORDER BY file_id"), "1=running"; got != want {
		t.Errorf("the jobs: %s, want %s", got, want)
	}
}
