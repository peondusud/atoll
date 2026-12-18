package writer

import (
	"slices"
	"testing"
)

// The disks that hold a folder the view presents count those an open operation of the view made it, or something
// below it, on, each followed through the folder renames journaled after it; a removal and a part make nothing there
// and are passed over (folderHolders; specs.md §21.2).
func TestTheHoldersOfAFolderFollowTheViewsOpenOperations(t *testing.T) {
	const (
		mkdirNew  = `('mkdir', 't1', CAST('New' AS BLOB), NULL, 1, NULL, 'planned')`
		rmdirNew  = `('rmdir', 't2', CAST('New' AS BLOB), NULL, 1, NULL, 'planned')`
		partNew   = `('part', 't2', CAST('New/x.mkv' AS BLOB), NULL, 0, 1, 'planned')`
		createOld = `('create', 't2', CAST('Old/f.mkv' AS BLOB), NULL, 0, NULL, 'planned')`
		moveOld   = `('rename', 't1', CAST('Old' AS BLOB), CAST('New' AS BLOB), 1, NULL, 'planned')`
		moveFile  = `('rename', 't1', CAST('Zed/g.mkv' AS BLOB), CAST('Q/g.mkv' AS BLOB), 0, NULL, 'planned')`
		writeNew  = `('write', 't1', CAST('New/f.mkv' AS BLOB), NULL, 0, NULL, 'planned')`
	)
	for _, tc := range []struct {
		name string
		rows []string
		want []string
	}{
		{"made there", []string{mkdirNew}, []string{"t1"}},
		{"made there past a removal", []string{rmdirNew, mkdirNew}, []string{"t1"}},
		{"made there past a part", []string{partNew, mkdirNew}, []string{"t1"}},
		{"moved there with what was made below it", []string{createOld, moveOld}, []string{"t1", "t2"}},
		{"moved there, a file renamed since", []string{createOld, moveOld, moveFile}, []string{"t1", "t2"}},
		{"moved there, written since at its new name", []string{createOld, moveOld, writeNew}, []string{"t1", "t2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.exec(`INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (1, 't1', 'mkdir', CAST('Films/e' AS BLOB), '', 1, 'done')`)
			for _, row := range tc.rows {
				b.exec(`INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES ` + row[:len(row)-1] + `, 1)`)
			}
			got, err := b.w.folderHolders(t.Context(), "New")
			if err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("%v, %v, want %v", got, err, tc.want)
			}
		})
	}
}
