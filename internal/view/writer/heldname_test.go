package writer

import (
	"errors"
	"testing"
)

// A file's rename, replacement or deletion of the view left planned holds the name it leaves: nothing is made at it
// until its reprise resolves the operation (heldName; specs.md §21.2; flaws 88 and 89 of conformance/models/README.md,
// the maintainer's remedies "hold the old name" and "hold the deleted name too"). An operation of another kind, one
// done, one at another name, or a folder's holds nothing there. internal/jobs pins it through a failed rename and a failed
// deletion (viewrenameheld_test.go); this pins each part of the rule in the writer's own tests.
func TestANameAPlannedOperationOfTheViewLeavesIsHeld(t *testing.T) {
	const at = "Films/b.mkv"
	for _, tc := range []struct {
		name string
		row  string
		held bool
	}{
		{"a rename planned", `('rename', 't1', CAST('Films/b.mkv' AS BLOB), CAST('Films/c.mkv' AS BLOB), 0, NULL, 'planned')`, true},
		{"a replacement planned", `('replace', 't1', CAST('Films/b.mkv' AS BLOB), CAST('Films/c.mkv' AS BLOB), 0, 1, 'planned')`, true},
		{"a deletion planned", `('unlink', 't1', CAST('Films/b.mkv' AS BLOB), NULL, 0, NULL, 'planned')`, true},
		{"a rename done", `('rename', 't1', CAST('Films/b.mkv' AS BLOB), CAST('Films/c.mkv' AS BLOB), 0, NULL, 'done')`, false},
		{"a write planned", `('write', 't1', CAST('Films/b.mkv' AS BLOB), NULL, 0, NULL, 'planned')`, false},
		{"a rename planned of another name", `('rename', 't1', CAST('Films/d.mkv' AS BLOB), CAST('Films/c.mkv' AS BLOB), 0, NULL, 'planned')`, false},
		{"a folder's rename planned", `('rename', 't1', CAST('Films/b.mkv' AS BLOB), CAST('Films/c.mkv' AS BLOB), 1, NULL, 'planned')`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.exec(`INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (1, 't1', 'mkdir', CAST('Films/e' AS BLOB), '', 1, 'done')`)
			b.exec(`INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES ` + tc.row[:len(tc.row)-1] + `, 1)`)
			_, _, err := b.w.Create(t.Context(), at, 0o644, root)
			if got := errors.Is(err, ErrHeld); got != tc.held {
				t.Fatalf("a new file at %s: %v, held %v, want %v", at, err, got, tc.held)
			}
			if !tc.held && err != nil {
				t.Fatalf("a new file at %s: %v", at, err)
			}
		})
	}
}
