package catalog

import (
	"testing"
)

// The entries of one operation are read whatever their path: its own once it is done, and none for an operation still
// planned, for one that sent nothing to the trash, or for one whose entry is gone (specs.md §17.4).
func TestTrashEntriesOfOp(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	begin := func(path string) *Op {
		t.Helper()
		op, err := BeginTrash(ctx, b.sql(), &TrashStart{Disk: "u1", Path: path, FileKey: "7", Reason: "deleted", NowNS: day, ExpiresNS: 31 * day})
		if err != nil {
			t.Fatal(err)
		}
		return op
	}
	first, second, planned := begin("z/a"), begin("a"), begin("m")
	for _, op := range []*Op{first, second} {
		if err := FinishTrash(ctx, b.sql(), op, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	paths := func(id int64) []string {
		t.Helper()
		entries, err := TrashEntriesOfOp(ctx, b.sql(), id)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range entries {
			if e.OpID != id || e.Disk != "u1" || e.Reason != "deleted" {
				t.Errorf("the operation %d gives %+v", id, e)
			}
			got = append(got, e.Path)
		}
		return got
	}
	for _, c := range []struct {
		name string
		id   int64
		want string
	}{
		{"the first, below a folder", first.ID, "z/a"},
		{"the second", second.ID, "a"},
		{"one still planned", planned.ID, ""},
		{"one the catalog never gave", 99, ""},
	} {
		got := paths(c.id)
		if (c.want == "" && len(got) != 0) || (c.want != "" && (len(got) != 1 || got[0] != c.want)) {
			t.Errorf("%s: %v, want %q", c.name, got, c.want)
		}
	}
	// Two rows of one operation, which nothing writes, come by path.
	b.exec("INSERT INTO trash(lpath, disk_id, trash_path, op_id, reason, deleted_ns, expires_ns) VALUES (CAST('0' AS BLOB), 'u1', CAST('x' AS BLOB), ?, 'deleted', 1, 2)", first.ID)
	if got := paths(first.ID); len(got) != 2 || got[0] != "0" || got[1] != "z/a" {
		t.Errorf("two rows of one operation: %v", got)
	}
	// An entry gone is no entry.
	b.exec("DELETE FROM trash WHERE op_id = ?", second.ID)
	if got := paths(second.ID); len(got) != 0 {
		t.Errorf("an entry gone: %v", got)
	}
}
