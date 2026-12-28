package catalog

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func rowsOf(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	return strings.Join(readNames(t, db, query), " ")
}

const (
	copyRows  = "SELECT file_id || '@' || disk_id || '=' || state || COALESCE('<' || CAST(old_lpath AS TEXT), '') FROM copies ORDER BY file_id, disk_id"
	fileRows  = "SELECT id || ':' || CAST(lpath AS TEXT) || '=' || state FROM files ORDER BY id"
	trashJobs = "SELECT id || ':' || file_id || '@' || dst_disk || '=' || state || '/' || reason FROM jobs WHERE kind = 'trash' ORDER BY id"
)

func TestTheReadersOfRowsSayWhatIsThere(t *testing.T) {
	fb := newFaultBench(t, func(b *testDB) {
		busyPool(b)
		b.exec(`INSERT INTO files(id, lpath, lpath_key, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES
			(6, CAST('F/k' AS BLOB), 'F/K', 6, 5, 1, 'deferred', 'ok', 1, 1), (7, CAST('F/l' AS BLOB), 'F/L', 6, 5, 1, 'deferred', 'ok', 1, 1)`)
		b.exec(`INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, btime_ns, created_by, first_seen_ns, state, gone_ns, gone_kind, old_lpath, old_lpath_key, restored) VALUES
			(6, 'u1', '66', 1, 6, 5, 6, 4, 'user', 1, 'ok', NULL, NULL, CAST('G/k' AS BLOB), 'G/K', 1),
			(7, 'u1', '66', 1, 6, 5, 6, 8, 'user', 1, 'ok', 20, 'moved', NULL, NULL, 0),
			(7, 'u2', '67', 1, 6, 5, 6, NULL, 'user', 1, 'stale', NULL, NULL, NULL, NULL, 1)`)
		b.exec(`INSERT INTO jobs(id, kind, file_id, src_disk, dst_disk, payload, priority, state, reason) VALUES
			(10, 'trash', 7, 'u2', 'u2', '{"through_view":true}', 0, 'queued', 'deleted'),
			(11, 'trash', 6, 'u1', 'u1', NULL, 0, 'queued', 'deleted'),
			(12, 'trash', 1, 'u1', 'u1', NULL, 0, 'running', 'deleted')`)
		b.exec(`INSERT INTO events(id, ts_ns, level, kind, data) VALUES
			(20, 20, 'info', 'copy-gone', '{"disk":"u1","path_b64":"` + base64.StdEncoding.EncodeToString([]byte("A/\xff")) + `","file":2,"gone_ns":11}'),
			(21, 21, 'info', 'copy-gone', '{"disk":"u1","file":3,"gone_ns":11}'),
			(22, 22, 'info', 'copy-gone', '{"disk":"u2","path":"A/other","file":4,"gone_ns":11}'),
			(23, 23, 'info', 'repair', '{"op":7,"chunks":[0,2],"mtime_ns":5}'),
			(24, 24, 'info', 'repair', '{"op":8,"chunks":[0]}'),
			(25, 25, 'info', 'mkdir', '{"op":5,"mode":493}'),
			(26, 26, 'info', 'mkdir', '{"op":15,"mode":448,"uid":1,"gid":2}'),
			(27, 27, 'info', 'mkdir', '{"op":16,"mode":448,"uid":1}'),
			(28, 28, 'info', 'mkdir', '{"op":17}')`)
		b.exec(`INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES
			(33, 'u2', 'create', CAST('F/l' AS BLOB), CAST('33.part' AS BLOB), '330', 33, 'done'),
			(34, 'u2', 'create', CAST('F/l' AS BLOB), CAST('34.chunks' AS BLOB), '340', 34, 'done')`)
	})
	db := mustReset(fb)
	ctx := t.Context()
	first := func(v any, err error) string { return fmt.Sprintf("%v, %v", v, err) }
	for _, tc := range []struct{ name, got, want string }{
		{"QueuedDeletions", first(QueuedDeletions(ctx, db)), "[{6 u1 false} {7 u2 true}], <nil>"},
		{"GonePaths", first(GonePaths(ctx, db, "u1", []int64{1, 2, 3, 4})), "map[1:A/x 2:A/\xff], <nil>"},
		{"PendingOn a cache", first(PendingOn(ctx, db, "c1")), "[{10 }], <nil>"},
		{"PendingOn none", first(PendingOn(ctx, db, "u1")), "[], <nil>"},
		{"RestoredCopies", first(RestoredCopies(ctx, db)), "[{6 u1} {7 u2}], <nil>"},
		{"FilesWithStale", first(FilesWithStale(ctx, db)), "[3], <nil>"},
		{"ClockedCopies moved", first(ClockedCopies(ctx, db, "u1")), "[{F/l moved}], <nil>"},
		{"ClockedCopies gone", first(ClockedCopies(ctx, db, "u2")), "[{E/e gone}], <nil>"},
		{"Leaving", first(Leaving(ctx, db, "F/", "F0")), "map[6:true 7:true], <nil>"},
		{"Leaving none", first(Leaving(ctx, db, "A/", "A0")), "map[], <nil>"},
		{"EntryKeyAt", first(EntryKeyAt(ctx, db, "u1", "A")), "101, <nil>"},
		{"EntryKeyAt none", first(EntryKeyAt(ctx, db, "u2", "E")), ", <nil>"},
		{"PartKey", first(PartKey(ctx, db, "u2", "33.part")), "330, <nil>"},
		{"PartKey of another disk", first(PartKey(ctx, db, "u1", "33.part")), ", <nil>"},
		{"PartKey of the chunks", first(PartKey(ctx, db, "u2", "34.chunks")), ", <nil>"},
		{"PartKey of another name", first(PartKey(ctx, db, "u2", "x")), ", <nil>"},
		{"TrashFolderListed", first(TrashFolderListed(ctx, db, "u1", "20260101/1")), "true, <nil>"},
		{"TrashFolderListed of another", first(TrashFolderListed(ctx, db, "u1", "20260101/2")), "false, <nil>"},
		{"AwaitedAt", first(AwaitedAt(ctx, db, "u1", "F/k", 1)), "true, <nil>"},
		{"AwaitedAt by itself", first(AwaitedAt(ctx, db, "u1", "F/k", 6)), "false, <nil>"},
		{"AwaitedAt another name", first(AwaitedAt(ctx, db, "u1", "G/k", 1)), "false, <nil>"},
		{"LeftOfDueDeletions", first(LeftOfDueDeletions(ctx, db, 9)), "[{u1 E/e}], <nil>"},
		{"LeftOfDueDeletions before", first(LeftOfDueDeletions(ctx, db, 8)), "[], <nil>"},
		{"FileOfKey by name", first(FileOfKey(ctx, db, "u1", "F/l", "66", 0, false)), "7, <nil>"},
		{"FileOfKey behind", first(FileOfKey(ctx, db, "u1", "G/k", "66", 0, false)), "6, <nil>"},
		{"FileOfKey elsewhere", first(FileOfKey(ctx, db, "u1", "F/m", "66", 0, false)), "0, <nil>"},
		{"FileOfKey by birth", first(FileOfKey(ctx, db, "u1", "F/m", "66", 8, true)), "7, <nil>"},
		{"FileOfKey born since", first(FileOfKey(ctx, db, "u1", "F/l", "66", 9, true)), "0, <nil>"},
		{"FileOfKey alone, no birth", first(FileOfKey(ctx, db, "u2", "x", "67", 9, true)), "7, <nil>"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	for op, want := range map[int64]string{7: "[0 2] 5 true <nil>", 8: "[] 0 false <nil>", 9: "[] 0 false <nil>"} {
		if bad, at, ok, err := RepairOf(ctx, db, op); fmt.Sprint(bad, at, ok, err) != want {
			t.Errorf("RepairOf %d: %v %d %v %v, want %s", op, bad, at, ok, err, want)
		}
	}
	for op, want := range map[int64]string{5: "493 - -", 15: "448 1 2", 16: "none", 17: "none", 18: "none"} {
		like, err := MkdirLikeOf(ctx, db, op)
		if err != nil {
			t.Fatal(err)
		}
		got := "none"
		switch {
		case like != nil && like.UID == nil && like.GID == nil:
			got = fmt.Sprintf("%d - -", like.Mode)
		case like != nil:
			got = fmt.Sprintf("%d %d %d", like.Mode, *like.UID, *like.GID)
		}
		if got != want {
			t.Errorf("MkdirLikeOf %d: %s, want %s", op, got, want)
		}
	}
	for path, want := range map[string]string{"B": "102 4 true <nil>", "Z": " 0 false <nil>"} {
		if key, born, has, err := EntryFolderAt(ctx, db, "u1", path); fmt.Sprintf("%s %d %v %v", key, born, has, err) != want {
			t.Errorf("EntryFolderAt %s: %s %d %v %v, want %s", path, key, born, has, err, want)
		}
	}
	var below []string
	each := func(stop bool) string {
		below = nil
		if err := EachClockedBelow(ctx, db, "u1", "F", func(c *ClockedCopy) bool {
			below = append(below, fmt.Sprintf("%d %d %s", c.FileID, c.GoneNS, c.GoneKind.String))
			return !stop
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(below, " ")
	}
	if got := each(false); got != "7 20 moved" {
		t.Errorf("EachClockedBelow: %q", got)
	}
	if _, err := db.ExecContext(ctx, "UPDATE copies SET gone_ns = 21, gone_kind = 'gone', old_lpath = NULL, old_lpath_key = NULL WHERE file_id = 6"); err != nil {
		t.Fatal(err)
	}
	if each(false); len(below) != 2 {
		t.Errorf("EachClockedBelow: %q, want two", below)
	}
	if each(true); len(below) != 1 {
		t.Errorf("EachClockedBelow told to stop: %q, want one", below)
	}
	op := &Op{Path: "Q/q", Disk: "u1", Path2: "20260101/1/Q/q", EntryMtimeNS: sql.NullInt64{Int64: 9, Valid: true}}
	if err := EntryOf(ctx, db, op); err != nil || op.EntrySize.Int64 != 3 || op.EntryMtimeNS.Valid {
		t.Errorf("EntryOf: %+v, %v", op, err)
	}
	op.Path2 = "20260101/9/Q/q"
	if err := EntryOf(ctx, db, op); err != nil || op.EntrySize.Valid {
		t.Errorf("EntryOf with no row: %+v, %v", op, err)
	}
	names := PlannedNamesOn([]Op{
		{Disk: "u1", Kind: OpRename, Path: "a", Path2: "b"}, {Disk: "u2", Kind: OpRename, Path: "c", Path2: "d"},
		{Disk: "u1", Kind: OpTrash, Path: "e", Path2: "f", Link: 3}, {Disk: "u1", Kind: OpLink, Path: "g"}, {Disk: "u1", Kind: OpTrash, Path: "h", Path2: "i"},
	}, "u1")
	if got := strings.Join(names, " "); got != "a b h" {
		t.Errorf("PlannedNamesOn: %q", got)
	}
}

func TestTheWritersOfRowsChangeThoseAlone(t *testing.T) {
	type rule struct {
		name  string
		setup string
		do    func(ctx context.Context, db *sql.DB) (any, error)
		said  string
		rows  map[string]string
	}
	yes := func(v any, err error) (any, error) { return v, err }
	none := func(err error) (any, error) { return nil, err }
	deletedOf2 := "INSERT INTO jobs(id, kind, file_id, src_disk, dst_disk, state, reason) VALUES (20, 'trash', 2, 'u2', 'u2', 'queued', 'deleted'), (21, 'trash', 2, 'u1', 'u1', 'queued', 'renamed');"
	for _, r := range []rule{
		{"ForgetCopyBehind", "", func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(ForgetCopyBehind(ctx, db, 2, "u2", "Z/b"))
		}, "true",
			map[string]string{copyRows + " LIMIT 5": "1@c1=ok 1@u1=ok 1@u2=ok 2@c1=pending 2@u1=ok"}},
		{"ForgetCopyBehind elsewhere", "", func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(ForgetCopyBehind(ctx, db, 2, "u2", "A/b"))
		}, "false",
			map[string]string{"SELECT count(*) || '' FROM copies": "12"}},
		{"ForgetCopyBehind the last", "DELETE FROM copies WHERE file_id = 2 AND disk_id <> 'u2';", func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(ForgetCopyBehind(ctx, db, 2, "u2", "Z/b"))
		}, "true", map[string]string{"SELECT count(*) || '' FROM files WHERE id = 2": "0"}},
		{"ForgetCopyBehind another's, its file with none", "DELETE FROM copies WHERE file_id = 2;", func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(ForgetCopyBehind(ctx, db, 2, "u2", "Z/b"))
		}, "false", map[string]string{"SELECT count(*) || '' FROM files WHERE id = 2": "1"}},
		{"ForgetSourceReplaced none, its file with none", "DELETE FROM copies WHERE file_id = 2;", func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(ForgetSourceReplaced(ctx, db, 2, "u2", "Z/b"))
		}, "false", map[string]string{"SELECT count(*) || '' FROM files WHERE id = 2": "1"}},
		{"PlaceCopyAt", "", func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(PlaceCopyAt(ctx, db, 2, "u2", "Z/b", "Y/b", "22"))
		}, "true", map[string]string{"SELECT CAST(old_lpath AS TEXT) || '/' || old_lpath_key FROM copies WHERE old_lpath IS NOT NULL": "Y/b/Y/B"}},
		{"PlaceCopyAt of another inode", "", func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(PlaceCopyAt(ctx, db, 2, "u2", "Z/b", "Y/b", "29"))
		}, "false", map[string]string{"SELECT CAST(old_lpath AS TEXT) FROM copies WHERE old_lpath IS NOT NULL": "Z/b"}},
		{"TakeBack", "UPDATE copies SET size = 4, mtime_ns = 3 WHERE file_id = 3 AND disk_id = 'u2'; INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (3, 'c1', 'atoll', 1, 'pending');",
			func(ctx context.Context, db *sql.DB) (any, error) { return none(TakeBack(ctx, db, 77, 3, "u2")) }, "<nil>", map[string]string{
				"SELECT disk_id || '=' || state FROM copies WHERE file_id = 3 ORDER BY disk_id":                                               "u1=stale u2=ok",
				"SELECT size || '/' || mtime_ns || '/' || updated_ns || '/' || (blake3 IS NULL) FROM files WHERE id = 3":                      "4/3/77/1",
				"SELECT (SELECT count(*) FROM jobs WHERE file_id = 3 AND state = 'queued') || '/' || (SELECT count(*) FROM job_chunks) || ''": "0/0",
			}},
		{"DropDeletedCopy", deletedOf2, func(ctx context.Context, db *sql.DB) (any, error) { return yes(DropDeletedCopy(ctx, db, 2, "u2")) }, "true",
			map[string]string{"SELECT disk_id FROM copies WHERE file_id = 2 ORDER BY disk_id": "c1 u1", trashJobs: "2:3@u2=queued/overwritten 5:4@u1=canceled/renamed 21:2@u1=queued/renamed"}},
		{"DropDeletedCopy for another reason", deletedOf2, func(ctx context.Context, db *sql.DB) (any, error) { return yes(DropDeletedCopy(ctx, db, 2, "u1")) }, "false",
			map[string]string{"SELECT disk_id FROM copies WHERE file_id = 2 ORDER BY disk_id": "c1 u1 u2"}},
		{"ForgetSentByView", deletedOf2, func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(ForgetSentByView(ctx, db, 2, "u2", "22"))
		}, "true",
			map[string]string{"SELECT disk_id FROM copies WHERE file_id = 2 ORDER BY disk_id": "c1 u1", "SELECT id || '' FROM jobs WHERE file_id = 2 AND kind = 'trash'": "21"}},
		{"ForgetSentByView of another inode", deletedOf2, func(ctx context.Context, db *sql.DB) (any, error) {
			return yes(ForgetSentByView(ctx, db, 2, "u2", "29"))
		}, "false",
			map[string]string{"SELECT disk_id FROM copies WHERE file_id = 2 ORDER BY disk_id": "c1 u1 u2", "SELECT id || '' FROM jobs WHERE file_id = 2 AND kind = 'trash' ORDER BY id": "20 21"}},
		{"EndConflictOfOneVersion", `DELETE FROM copies WHERE file_id = 4 AND disk_id = 'u2'; UPDATE files SET blake3 = zeroblob(32) WHERE id = 4;`, func(ctx context.Context, db *sql.DB) (any, error) {
			return none(EndConflictOfOneVersion(ctx, db, 77, 4))
		}, "<nil>", map[string]string{"SELECT state || conflict_held || (blake3 IS NULL) || '/' || updated_ns FROM files WHERE id = 4": "pending01/77"}},
		{"EndConflictOfOneVersion, read", `DELETE FROM copies WHERE file_id = 4 AND disk_id = 'u2'; UPDATE copies SET verified_ns = 3 WHERE file_id = 4; UPDATE files SET blake3 = zeroblob(32) WHERE id = 4;`, func(ctx context.Context, db *sql.DB) (any, error) {
			return none(EndConflictOfOneVersion(ctx, db, 77, 4))
		}, "<nil>", map[string]string{"SELECT state || conflict_held || (blake3 IS NULL) || '/' || updated_ns FROM files WHERE id = 4": "pending00/77"}},
		{"EndConflictOfOneVersion, two sizes", ``, func(ctx context.Context, db *sql.DB) (any, error) {
			return none(EndConflictOfOneVersion(ctx, db, 77, 4))
		}, "<nil>", map[string]string{"SELECT state || conflict_held || (blake3 IS NULL) || '/' || updated_ns FROM files WHERE id = 4": "conflict11/1"}},
		{"EndConflictOfOneVersion, corrupt and holding one", `UPDATE files SET conflict_held = 1 WHERE id = 5;`, func(ctx context.Context, db *sql.DB) (any, error) {
			return none(EndConflictOfOneVersion(ctx, db, 77, 5))
		}, "<nil>", map[string]string{"SELECT state || conflict_held || (blake3 IS NULL) || '/' || updated_ns FROM files WHERE id = 5": "corrupt00/77"}},
		{"EndConflictOfOneVersion, no conflict", ``, func(ctx context.Context, db *sql.DB) (any, error) {
			return none(EndConflictOfOneVersion(ctx, db, 77, 1))
		}, "<nil>", map[string]string{"SELECT state || conflict_held || (blake3 IS NULL) || '/' || updated_ns FROM files WHERE id = 1": "ok00/1"}},
		{"ConflictBeside", "UPDATE copies SET verified_ns = 8 WHERE file_id = 5;", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(ConflictBeside(ctx, db, 5, "u1", []string{"u2"}, 77))
		}, "<nil>", map[string]string{"SELECT disk_id || '=' || state || (verified_ns IS NULL) FROM copies WHERE file_id = 5 ORDER BY disk_id": "u1=ok1 u2=ok1",
			"SELECT state || conflict_held || '/' || updated_ns FROM files WHERE id = 5": "conflict0/77"}},
		{"ConflictBeside a sound copy", "", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(ConflictBeside(ctx, db, 1, "u1", []string{"u2"}, 77))
		}, "<nil>", map[string]string{"SELECT conflict_held || '/' || updated_ns || '/' || state FROM files WHERE id = 1": "0/1/ok"}},
		{"ReadFrom", "", func(ctx context.Context, db *sql.DB) (any, error) {
			job := &ReplicateJob{ID: 1, FileID: 3, Src: "u1", Dst: "u2", Part: "3.part", Refresh: true}
			err := ReadFrom(ctx, db, job, "c1")
			if err != nil {
				return nil, err
			}
			return job.Part, nil
		}, "", map[string]string{"SELECT src_disk || (SELECT count(*) FROM job_chunks) || COALESCE(json_extract(payload, '$.part'), '-') || json_extract(payload, '$.refresh') FROM jobs WHERE id = 1": "c10-1"}},
		{"TakeInRestored", "UPDATE copies SET restored = 1 WHERE file_id IN (1, 2);", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(TakeInRestored(ctx, db, []RestoredCopy{{1, "u1"}, {2, "u2"}}))
		}, "<nil>", map[string]string{"SELECT file_id || disk_id FROM copies WHERE restored = 1 ORDER BY file_id, disk_id": "1c1 1u2 2c1 2u1"}},
		{"FollowCopy", "", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(FollowCopy(ctx, db, 2, &RowChange{Disk: "u2", Follow: true, FollowNlink: 1}))
		}, "<nil>", map[string]string{"SELECT count(*) || '' FROM copies WHERE old_lpath IS NOT NULL": "0"}},
		{"RecordVersions", "", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(RecordVersions(ctx, db, 77, 4, []ChangedCopy{{Disk: "u1", FileKey: "14", Nlink: 1, Size: 12, MtimeNS: 9, CtimeNS: 9}}, []ChangedCopy{{Disk: "u2", Size: 99}}))
		}, "<nil>", map[string]string{"SELECT disk_id || size FROM copies WHERE file_id = 4 ORDER BY disk_id": "u112 u299"}},
		{"RejectGuard", `UPDATE copies SET gone_ns = 10, gone_kind = 'gone' WHERE file_id = 1 AND disk_id = 'u1'; UPDATE copies SET gone_ns = 11, gone_kind = 'gone' WHERE file_id = 2 AND disk_id = 'u1';
			UPDATE copies SET gone_ns = 9, gone_kind = 'moved' WHERE file_id = 3 AND disk_id = 'u1'; UPDATE copies SET gone_ns = 9, gone_kind = 'gone' WHERE file_id = 4 AND disk_id = 'u1';`,
			func(ctx context.Context, db *sql.DB) (any, error) {
				up, err := RejectGuard(ctx, db, "u1", 77, nil)
				return up.Int64, err
			}, "10", map[string]string{
				"SELECT file_id || disk_id FROM copies WHERE disk_id = 'u1' ORDER BY file_id":                       "2u1 3u1 5u1",
				"SELECT id || state || conflict_held || (blake3 IS NULL) FROM files WHERE id IN (1, 4) ORDER BY id": "1ok01 4pending01",
			}},
		{"RejectGuard, a copy seen before the one that goes", `UPDATE copies SET gone_ns = 10, gone_kind = 'gone', first_seen_ns = 5 WHERE file_id = 1 AND disk_id = 'u1'; UPDATE copies SET verified_ns = 3 WHERE file_id = 1 AND disk_id = 'u2';`,
			func(ctx context.Context, db *sql.DB) (any, error) {
				up, err := RejectGuard(ctx, db, "u1", 77, nil)
				return up.Int64, err
			}, "10", map[string]string{"SELECT (blake3 IS NULL) || '' FROM files WHERE id = 1": "0"}},
		{"RejectGuard, the last copy", `DELETE FROM copies WHERE file_id = 1 AND disk_id <> 'u1'; UPDATE copies SET gone_ns = 10, gone_kind = 'gone' WHERE file_id = 1;`,
			func(ctx context.Context, db *sql.DB) (any, error) {
				up, err := RejectGuard(ctx, db, "u1", 77, nil)
				return up.Int64, err
			}, "10", map[string]string{"SELECT count(*) || '' FROM files WHERE id = 1": "0"}},
		{"RejectGuard, a verified copy seen at the same time", `UPDATE copies SET gone_ns = 10, gone_kind = 'gone' WHERE file_id = 1 AND disk_id = 'u1'; UPDATE copies SET verified_ns = 3 WHERE file_id = 1 AND disk_id = 'u2';`,
			func(ctx context.Context, db *sql.DB) (any, error) {
				up, err := RejectGuard(ctx, db, "u1", 77, nil)
				return up.Int64, err
			}, "10", map[string]string{"SELECT (blake3 IS NULL) || '' FROM files WHERE id = 1": "0"}},
		{"RejectGuard, a verified copy seen since", `UPDATE copies SET gone_ns = 10, gone_kind = 'gone' WHERE file_id = 1 AND disk_id = 'u1'; UPDATE copies SET verified_ns = 3, first_seen_ns = 4 WHERE file_id = 1 AND disk_id <> 'u1';`,
			func(ctx context.Context, db *sql.DB) (any, error) {
				up, err := RejectGuard(ctx, db, "u1", 77, nil)
				return up.Int64, err
			}, "10", map[string]string{"SELECT (blake3 IS NULL) || '' FROM files WHERE id = 1": "1"}},
		{"RejectGuard with none tripped", "", func(ctx context.Context, db *sql.DB) (any, error) {
			up, err := RejectGuard(ctx, db, "u2", 77, nil)
			return up.Valid, err
		}, "false", map[string]string{"SELECT count(*) || '' FROM events WHERE kind = 'guard-reject'": "0"}},
		{"FinishFolderRename", "INSERT INTO jobs(id, kind, src_disk, dst_disk, payload, state) VALUES (30, 'rename', 'u2', 'u2', '{\"from_b64\":\"WQ==\",\"to_b64\":\"Qg==\"}', 'queued');", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(FinishFolderRename(ctx, db, &Op{ID: 4, Disk: "u2", Path: "Y", Path2: "B"}, 0))
		}, "<nil>", map[string]string{"SELECT id || '' FROM jobs WHERE kind = 'rename' ORDER BY id": "3"}},
		{"BeginTrash of a name the view leaves alone", "", func(ctx context.Context, db *sql.DB) (any, error) {
			op, err := BeginTrash(ctx, db, &TrashStart{Disk: "u1", Path: "C/d", FileKey: "14", Reason: "deleted", NowNS: 77, ExpiresNS: 99, ViewFree: true, HeldFree: true})
			if err != nil {
				return nil, err
			}
			return op.Path, nil
		}, "C/d", nil},
		{"ApplyDecisions, in their order", "", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(ApplyDecisions(ctx, db, 77, []FileChange{{ID: 1, Path: "A/a", NewPath: "A/n", Kept: true, KeptDisk: "u1"}, {ID: 4, Path: "C/d", Kept: true, KeptDisk: "u2"}}))
		}, "<nil>", map[string]string{"SELECT json_extract(data, '$.disk') FROM events WHERE kind = 'copy-kept' ORDER BY id": "u1 u2"}},
		{"ApplyDecisions, a file that goes where another comes", "DELETE FROM copies WHERE file_id = 1;", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(ApplyDecisions(ctx, db, 77, []FileChange{{ID: 2, Path: "A/b", NewPath: "A/a"}, {ID: 1, Path: "A/a", DropFile: true}}))
		}, "<nil>", map[string]string{fileRows + " LIMIT 1": "2:A/a=ok"}},
		{"ApplyDecisions, a file that goes to a name another leaves", "DELETE FROM copies WHERE file_id = 2;", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(ApplyDecisions(ctx, db, 77, []FileChange{{ID: 1, Path: "A/a", NewPath: "A/b"}, {ID: 2, Path: "A/b", NewPath: "A/a", DropFile: true}}))
		}, "<nil>", map[string]string{fileRows + " LIMIT 1": "1:A/b=ok"}},
		{"ApplyDecisions, a conflict that ends with stale copies alone", "UPDATE copies SET state = 'stale' WHERE file_id = 4; INSERT INTO jobs(id, kind, file_id, src_disk, dst_disk, state, reason) VALUES (22, 'trash', 4, 'u1', 'u2', 'queued', 'overwritten');",
			func(ctx context.Context, db *sql.DB) (any, error) {
				return none(ApplyDecisions(ctx, db, 77, []FileChange{{ID: 4, Path: "C/d", ClearConflict: true}}))
			}, "<nil>", map[string]string{"SELECT disk_id || state FROM copies WHERE file_id = 4 ORDER BY disk_id": "u1ok u2ok",
				"SELECT id || '' FROM jobs WHERE file_id = 4 ORDER BY id": "5", "SELECT state || conflict_held FROM files WHERE id = 4": "pending0"}},
		{"ApplyDecisions, a conflict that ends with one in sync", "UPDATE copies SET state = 'stale' WHERE file_id = 4 AND disk_id = 'u2'; INSERT INTO jobs(id, kind, file_id, src_disk, dst_disk, state, reason) VALUES (22, 'trash', 4, 'u1', 'u2', 'queued', 'overwritten');",
			func(ctx context.Context, db *sql.DB) (any, error) {
				return none(ApplyDecisions(ctx, db, 77, []FileChange{{ID: 4, Path: "C/d", ClearConflict: true}}))
			}, "<nil>", map[string]string{"SELECT disk_id || state FROM copies WHERE file_id = 4 ORDER BY disk_id": "u1ok u2stale",
				"SELECT id || '' FROM jobs WHERE file_id = 4 ORDER BY id": "5 22"}},
		{"ApplyDecisions, no conflict to end", "UPDATE copies SET state = 'stale' WHERE file_id = 3;", func(ctx context.Context, db *sql.DB) (any, error) {
			return none(ApplyDecisions(ctx, db, 77, []FileChange{{ID: 3, Path: "B/c", ClearConflict: true}}))
		}, "<nil>", map[string]string{"SELECT disk_id || state FROM copies WHERE file_id = 3 ORDER BY disk_id": "u1stale u2stale"}},
	} {
		t.Run(r.name, func(t *testing.T) {
			fb := newFaultBench(t, func(b *testDB) {
				busyPool(b)
				if r.setup != "" {
					b.exec(r.setup)
				}
			})
			got, err := r.do(t.Context(), mustReset(fb))
			if err != nil || fmt.Sprint(got) != r.said {
				t.Fatalf("it says %v, %v, want %s", got, err, r.said)
			}
			for query, want := range r.rows {
				if rows := rowsOf(t, fb.db, query); rows != want {
					t.Errorf("%s\n%s\nwant %s", query, rows, want)
				}
			}
			fb.dirty = true
			fb.sweep(r.name, sweepOptions{keeps: true}, r.do)
		})
	}
	fb := newFaultBench(t, busyPool)
	if err := TakeBack(t.Context(), mustReset(fb), 77, 1, "zz"); err == nil {
		t.Error("TakeBack of a disk with no copy says nothing")
	}
	for _, s := range []TrashStart{{Path: "A/a", ViewFree: true}, {Path: "D/d", HeldFree: true}} {
		fb.dirty = true
		db := mustReset(fb)
		if _, err := db.ExecContext(t.Context(), "INSERT INTO view_ops(id, kind, disk_id, lpath, folder, state, at_ns) VALUES (9, 'unlink', 'u2', CAST('D' AS BLOB), 1, 'planned', 9)"); err != nil {
			t.Fatal(err)
		}
		s.Disk, s.FileKey, s.Reason, s.NowNS, s.ExpiresNS = "u1", "11", "deleted", 77, 99
		if op, err := BeginTrash(t.Context(), db, &s); !errors.Is(err, ErrViewHolds) {
			t.Errorf("BeginTrash of %q, that the view holds: %+v, %v", s.Path, op, err)
		}
	}
	if err := TakeInRestored(t.Context(), nil, nil); err != nil {
		t.Error(err)
	}
}

func TestTheGraceEndsWithTheFirstDiskAway(t *testing.T) {
	fb := newFaultBench(t, busyPool)
	for _, tc := range []struct {
		name, setup string
		now, want   int64
	}{
		{"none away", "", 100, 0},
		{"one away", "UPDATE disks SET state = 'missing', last_seen_ns = 50 WHERE id = 'u1'", 100, 111},
		{"at its end", "UPDATE disks SET state = 'missing', last_seen_ns = 50 WHERE id = 'u1'", 110, 111},
		{"past it", "UPDATE disks SET state = 'missing', last_seen_ns = 50 WHERE id = 'u1'", 111, 0},
		{"the first of two", "UPDATE disks SET state = 'missing', last_seen_ns = 50 + position WHERE id <> 'c1'", 100, 111},
		{"the first past it", "UPDATE disks SET state = 'missing', last_seen_ns = 50 + position WHERE id <> 'c1'", 111, 112},
		{"failed", "UPDATE disks SET state = 'failed', last_seen_ns = 50 WHERE id = 'u1'", 100, 0},
		{"never seen", "UPDATE disks SET state = 'missing', last_seen_ns = 0 WHERE id = 'u1'", 10, 0},
		{"with no copy", "UPDATE disks SET state = 'missing', last_seen_ns = 50 WHERE id = 'c1'; DELETE FROM copies WHERE disk_id = 'c1'", 100, 0},
	} {
		fb.dirty = true
		db := mustReset(fb)
		if tc.setup != "" {
			if _, err := db.ExecContext(t.Context(), tc.setup); err != nil {
				t.Fatal(err)
			}
		}
		if end, err := GraceEnd(t.Context(), db, 60, tc.now); err != nil || end.Valid != (tc.want != 0) || end.Int64 != tc.want {
			t.Errorf("%s: %+v, %v, want %d", tc.name, end, err, tc.want)
		}
	}
	fb.dirty = true
	fb.sweep("GraceEnd", sweepOptions{}, func(ctx context.Context, db *sql.DB) (any, error) {
		end, err := GraceEnd(ctx, db, 60, 100)
		return end, err
	})
}

func TestACatalogOfAnotherPoolIsRefused(t *testing.T) {
	db := open(t)
	if err := writeMeta(t.Context(), db, "p"); err != nil {
		t.Fatal(err)
	}
	if err := writeMeta(t.Context(), db, "p"); err != nil {
		t.Errorf("the same pool again: %v", err)
	}
	if err := writeMeta(t.Context(), db, "q"); err == nil || !strings.Contains(err.Error(), `"p"`) || errors.Is(err, sql.ErrNoRows) {
		t.Errorf("another pool: %v", err)
	}
}
