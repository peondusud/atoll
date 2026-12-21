package catalog

import (
	"testing"
)

// ForgetSourceReplaced drops the row of a disk's copy while it sits at the place given, and the file once no copy is
// left (observation 36; specs.md §14.2).
func TestForgetSourceReplacedDropsTheCopyAtItsPlaceAlone(t *testing.T) {
	db, _ := newPool(t)
	ctx := t.Context()
	if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0), oneDisk("t3", "u3", 1)}); err != nil {
		t.Fatal(err)
	}
	for i, disk := range []string{"t1", "t3"} {
		if _, err := WriteWalk(ctx, db, disk, int64(i+1), &Walk{Copies: []NewCopy{{Path: "A/h", Size: 4, FileKey: "7", Nlink: 1, Mode: 0o644}}}); err != nil {
			t.Fatal(err)
		}
	}
	var id int64
	if err := db.QueryRowContext(ctx, "SELECT id FROM files WHERE lpath = CAST('A/h' AS BLOB)").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if forgot, err := ForgetSourceReplaced(ctx, db, id, "t3", "A/g"); err != nil || forgot {
		t.Errorf("a copy at another place: forgot %v, %v", forgot, err)
	}
	if forgot, err := ForgetSourceReplaced(ctx, db, id, "t3", "A/h"); err != nil || !forgot {
		t.Errorf("the copy at its place: forgot %v, %v", forgot, err)
	}
	if n := countOf(t, db, "SELECT count(*) FROM copies WHERE file_id = ?", id); n != 1 {
		t.Errorf("%d copies left, want t1's", n)
	}
	// A copy behind its file's rename sits at its old name.
	exec(t, db, "UPDATE copies SET old_lpath = CAST('A/g' AS BLOB) WHERE file_id = ? AND disk_id = 't1'", id)
	if forgot, err := ForgetSourceReplaced(ctx, db, id, "t1", "A/h"); err != nil || forgot {
		t.Errorf("a copy behind, at its file's path: forgot %v, %v", forgot, err)
	}
	if forgot, err := ForgetSourceReplaced(ctx, db, id, "t1", "A/g"); err != nil || !forgot {
		t.Errorf("a copy behind, at its old name: forgot %v, %v", forgot, err)
	}
	if n := countOf(t, db, "SELECT count(*) FROM files WHERE id = ?", id); n != 0 {
		t.Error("a file with no copy left stays")
	}
}
