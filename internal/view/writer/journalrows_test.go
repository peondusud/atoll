package writer

import (
	"testing"
)

// A write journaled through the view takes up the write of its file open already on its disk, newest first, past the
// rows of other names and the parts, which hold nothing at a path; a newer row that touches the path, at it, a rename
// to it, or a rename of a folder above it, away or to it, ends the search, and the write is journaled anew after it
// (journalWrite; specs.md §21.2).
func TestAWriteTakesUpTheOpenWriteOfItsFileUnlessANewerRowTouchesIt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		row   string
		taken bool
	}{
		{"none newer", "", true},
		{"a part newer", `('part', 't1', CAST('Films/a.mkv' AS BLOB), NULL, 0, 1, 'planned')`, true},
		{"a new file newer, at another name", `('create', 't1', CAST('Films/b.mkv' AS BLOB), NULL, 0, NULL, 'planned')`, true},
		{"another folder's rename newer", `('rename', 't1', CAST('Shows' AS BLOB), CAST('Series' AS BLOB), 1, NULL, 'planned')`, true},
		{"a rename of its folder newer", `('rename', 't1', CAST('Films' AS BLOB), CAST('Movies' AS BLOB), 1, NULL, 'planned')`, false},
		{"a rename to its folder newer", `('rename', 't1', CAST('Old' AS BLOB), CAST('Films' AS BLOB), 1, NULL, 'planned')`, false},
		{"a rename to it newer", `('rename', 't1', CAST('Films/c.mkv' AS BLOB), CAST('Films/a.mkv' AS BLOB), 0, NULL, 'planned')`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			n := b.lookup("Films/a.mkv")
			b.exec(`INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (1, 't1', 'mkdir', CAST('Films/e' AS BLOB), '', 1, 'done')`)
			b.exec(`INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES ('write', ?, CAST('Films/a.mkv' AS BLOB), NULL, 0, NULL, 'open', 1)`, n.Disk)
			if tc.row != "" {
				b.exec(`INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES ` + tc.row[:len(tc.row)-1] + `, 2)`)
			}
			_, _, err := b.w.journalWrite(t.Context(), "Films/a.mkv", n, root, false)
			all, _ := b.writesOf()
			if taken := err == nil && all == 1; taken != tc.taken {
				t.Errorf("the write's row taken up %v (%v, %d writes), want %v", taken, err, all, tc.taken)
			}
		})
	}
}
