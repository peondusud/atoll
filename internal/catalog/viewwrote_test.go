package catalog

import "testing"

// ViewWroteInto counts only what wrote into the file at that path on that disk, done and not taken in: a write or an
// attribute's change; neither one still open, undone or taken in, nor another operation there, nor one on a folder,
// at another path or on another disk (conformance/models/README.md, flaw 108).
func TestViewWroteIntoCountsOnlyAWriteDoneThere(t *testing.T) {
	for _, tc := range []struct {
		name, kind, state, disk, path string
		folder                        int
		taken                         bool
		want                          bool
	}{
		{"a write done", "write", "done", "u1", "F/a.mkv", 0, false, true},
		{"an attribute set", "xattr", "done", "u1", "F/a.mkv", 0, false, true},
		{"a write still open", "write", "open", "u1", "F/a.mkv", 0, false, false},
		{"a write undone", "write", "undone", "u1", "F/a.mkv", 0, false, false},
		{"a write taken in", "write", "done", "u1", "F/a.mkv", 0, true, false},
		{"a deletion", "unlink", "done", "u1", "F/a.mkv", 0, false, false},
		{"a folder's mode", "write", "done", "u1", "F/a.mkv", 1, false, false},
		{"another path", "write", "done", "u1", "F/b.mkv", 0, false, false},
		{"another disk", "write", "done", "u2", "F/a.mkv", 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openForOps(t)
			var taken any
			if tc.taken {
				taken = 2
			}
			if _, err := b.db.ExecContext(t.Context(), "INSERT INTO view_ops (kind, state, disk_id, lpath, folder, file_key, at_ns, taken_ns) VALUES (?, ?, ?, ?, ?, '11', 1, ?)",
				tc.kind, tc.state, tc.disk, []byte(tc.path), tc.folder, taken); err != nil {
				t.Fatal(err)
			}
			if got, err := ViewWroteInto(t.Context(), b.sql(), "u1", "F/a.mkv"); err != nil || got != tc.want {
				t.Errorf("%t, %v, want %t", got, err, tc.want)
			}
		})
	}
}
