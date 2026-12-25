package catalog

import (
	"slices"
	"testing"
)

func TestMovedFromReadsTheCopiesMovedFromBelowAFolder(t *testing.T) {
	const behind = `;UPDATE copies SET old_lpath = CAST('D/x' AS BLOB)`
	for _, tc := range []struct {
		name, row string
		moved     bool
	}{
		{"a copy there", copyRow("D/x", "t1", "'ok'", "NULL", "NULL"), false},
		{"a copy moved", clockRow("D/x", "t1", "moved"), true},
		{"a copy moved from deeper", clockRow("D/E/x", "t1", "moved"), true},
		{"a copy gone", clockRow("D/x", "t1", "gone"), false},
		{"a copy moved from an old path below", clockRow("A/x", "t1", "moved") + behind, true},
		{"a copy gone from an old path below", clockRow("A/x", "t1", "gone") + behind, false},
		{"a copy below moved from an old path elsewhere", clockRow("D/x", "t1", "moved") + `;UPDATE copies SET old_lpath = CAST('A/x' AS BLOB)`, false},
		{"a copy moved from elsewhere", clockRow("A/x", "t1", "moved"), false},
		{"a copy moved from beside", clockRow("DD/x", "t1", "moved"), false},
		{"a copy moved from the folder's own name", clockRow("D", "t1", "moved"), false},
		{"a copy of another disk moved", clockRow("D/x", "t2", "moved"), false},
		{"a copy of another disk moved from an old path below", clockRow("A/x", "t2", "moved") + behind, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openForOps(t)
			b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
				('t1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online'), ('t2', 'b', 'ext4', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`)
			b.exec(tc.row)
			moved, err := MovedFrom(t.Context(), b.sql(), "t1", "D")
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Equal(moved, []int64{1}); got != tc.moved || !got && len(moved) > 0 {
				t.Errorf("moved from below D on t1: %v, want the file: %v", moved, tc.moved)
			}
		})
	}
}
