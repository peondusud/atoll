package catalog

import (
	"database/sql"
	"testing"
)

// A copy the view moved short of where its file goes follows with its row behind where it sits: old_lpath and its key
// say that place, the clock of the name gone ends, and the link count and change time are the walk's, as any row that
// follows; another that follows to the file's new path sits there (specs.md §15.12; the maintainer's remedy,
// 2026-12-04, "follow", flaws 36 and 37).
func TestARowFollowsBehindWhereTheViewPutItsCopy(t *testing.T) {
	b := newBusyPool(t)
	b.exec("UPDATE copies SET gone_ns = 7, gone_kind = 'moved' WHERE file_id = 2 AND disk_id IN ('u1', 'u2')")
	err := ApplyDecisions(t.Context(), b.sql(), 100, []FileChange{{ID: 2, Path: "A/b", NewPath: "Q/c", Rows: []RowChange{
		{Disk: "u1", Follow: true, FollowNlink: 1},
		{Disk: "u2", Follow: true, FollowNlink: 3, FollowCtime: sql.NullInt64{Int64: 9, Valid: true}, FollowTo: "Q/b"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.count(`SELECT count(*) FROM copies WHERE file_id = 2 AND disk_id = 'u2' AND old_lpath = CAST('Q/b' AS BLOB)
		AND old_lpath_key = ? AND gone_ns IS NULL AND gone_kind IS NULL AND nlink = 3 AND ctime_ns = 9`, keyOf("Q/b")); got != 1 {
		t.Error("the copy the view moved short of the file's path is not behind where it sits")
	}
	if got := b.count(`SELECT count(*) FROM copies WHERE file_id = 2 AND disk_id = 'u1' AND old_lpath IS NULL AND old_lpath_key IS NULL
		AND gone_ns IS NULL AND nlink = 1`); got != 1 {
		t.Error("the copy at the file's new path does not sit there")
	}
	if got := b.count("SELECT count(*) FROM files WHERE id = 2 AND lpath = CAST('Q/c' AS BLOB)"); got != 1 {
		t.Error("the file did not take its new path")
	}
}
