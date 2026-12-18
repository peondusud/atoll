package catalog

import "testing"

// ViewWroteInto counts only what wrote into the file at that path on that disk, done and not taken in: a write, an
// attribute's change, or a file of its own renamed over it; neither one still open or planned, undone or taken in, nor
// another operation there, the file renamed over another included, nor one on a folder, at another path or on another
// disk (conformance/models/README.md, flaw 108 and its second form).
func TestViewWroteIntoCountsOnlyAWriteDoneThere(t *testing.T) {
	for _, tc := range []struct {
		name, kind, state, disk, path, path2 string
		folder                               int
		taken                                bool
		want                                 bool
	}{
		{"a write done", "write", "done", "u1", "F/a.mkv", "", 0, false, true},
		{"an attribute set", "xattr", "done", "u1", "F/a.mkv", "", 0, false, true},
		{"a file saved over it", "replace", "done", "u1", "F/.a.part", "F/a.mkv", 0, false, true},
		{"a write still open", "write", "open", "u1", "F/a.mkv", "", 0, false, false},
		{"a save over it still planned", "replace", "planned", "u1", "F/.a.part", "F/a.mkv", 0, false, false},
		{"a write undone", "write", "undone", "u1", "F/a.mkv", "", 0, false, false},
		{"a write taken in", "write", "done", "u1", "F/a.mkv", "", 0, true, false},
		{"a save over it taken in", "replace", "done", "u1", "F/.a.part", "F/a.mkv", 0, true, false},
		{"a deletion", "unlink", "done", "u1", "F/a.mkv", "", 0, false, false},
		{"the file renamed over another", "replace", "done", "u1", "F/a.mkv", "F/b.mkv", 0, false, false},
		{"the file renamed", "rename", "done", "u1", "F/.a.part", "F/a.mkv", 0, false, false},
		{"a folder's mode", "write", "done", "u1", "F/a.mkv", "", 1, false, false},
		{"another path", "write", "done", "u1", "F/b.mkv", "", 0, false, false},
		{"another disk", "write", "done", "u2", "F/a.mkv", "", 0, false, false},
		{"a save on another disk", "replace", "done", "u2", "F/.a.part", "F/a.mkv", 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openForOps(t)
			var taken any
			if tc.taken {
				taken = 2
			}
			var path2 any
			if tc.path2 != "" {
				path2 = []byte(tc.path2)
			}
			// A replacement names the operation that sends the copy replaced to the trash.
			var op any
			if tc.kind == "replace" {
				if _, err := b.db.ExecContext(t.Context(), "INSERT INTO ops(id, disk_id, kind, path, started_ns, state) VALUES (7, ?, 'trash', ?, 1, 'done')", tc.disk, path2); err != nil {
					t.Fatal(err)
				}
				op = 7
			}
			if _, err := b.db.ExecContext(t.Context(), "INSERT INTO view_ops (kind, state, disk_id, lpath, lpath2, folder, file_key, op_id, at_ns, taken_ns) VALUES (?, ?, ?, ?, ?, ?, '11', ?, 1, ?)",
				tc.kind, tc.state, tc.disk, []byte(tc.path), path2, tc.folder, op, taken); err != nil {
				t.Fatal(err)
			}
			if got, err := ViewWroteInto(t.Context(), b.sql(), "u1", "F/a.mkv"); err != nil || got != tc.want {
				t.Errorf("%t, %v, want %t", got, err, tc.want)
			}
		})
	}
}
