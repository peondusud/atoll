package catalog

import (
	"slices"
	"testing"
)

// A copy a walk finds where its disk has no row, at the name of a file Atoll's own view renamed away by an operation no
// pass took in yet, or below a folder it so renamed, is another file: it gets no row, and the walk gives its name back,
// for the next pass to record once the rename is taken in (flaw 150; specs.md §15.10). Anything else at that name is
// recorded as before: a copy of another size, a conflict.
func TestACopyAtANameTheViewRenamedAwayWaitsWithNoRow(t *testing.T) {
	type op struct {
		kind, from, to string
		folder         bool
		state          string
		taken          bool
	}
	for _, c := range []struct {
		name string
		ops  []op
		wait bool
	}{
		{"renamed away", []op{{kind: "rename", from: "A/h.mkv", to: "A/g", state: "done"}}, true},
		{"renamed away onto another", []op{{kind: "replace", from: "A/h.mkv", to: "A/g", state: "done"}}, true},
		{"its folder renamed away", []op{{kind: "rename", from: "A", to: "C", folder: true, state: "done"}}, true},
		{"a folder whose name begins the same", []op{{kind: "rename", from: "A/h", to: "C", folder: true, state: "done"}}, false},
		{"another name renamed away", []op{{kind: "rename", from: "A/x", to: "A/g", state: "done"}}, false},
		{"renamed there", []op{{kind: "rename", from: "A/x", to: "A/h.mkv", state: "done"}}, false},
		{"its rename taken in", []op{{kind: "rename", from: "A/h.mkv", to: "A/g", state: "done", taken: true}}, false},
		{"its rename only planned", []op{{kind: "rename", from: "A/h.mkv", to: "A/g", state: "planned"}}, false},
		{"nothing of the view's", nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, _ := newPool(t)
			ctx := t.Context()
			if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0), oneDisk("t2", "u2", 1)}); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteWalk(ctx, db, "t2", 1, &Walk{Copies: []NewCopy{{Path: "A/h.mkv", Size: 4, FileKey: "1", Nlink: 1, Mode: 0o644}}}); err != nil {
				t.Fatal(err)
			}
			for i, o := range c.ops {
				var key, opID, taken any
				if !o.folder {
					key = "1"
				}
				if o.kind == "replace" {
					opID = int64(i + 100)
					exec(t, db, `INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (?, 't2', 'trash', ?, '2', 5, 'done')`, opID, []byte(o.to))
				}
				if o.taken {
					taken = int64(9)
				}
				exec(t, db, `INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, taken_ns) VALUES (?, 't2', ?, ?, ?, ?, ?, ?, ?, ?)`,
					o.kind, []byte(o.from), []byte(o.to), o.folder, key, opID, o.state, int64(i+2), taken)
			}
			written, err := WriteWalk(ctx, db, "t1", 10, &Walk{Copies: []NewCopy{{Path: "A/h.mkv", Size: 7, FileKey: "9", Nlink: 1, Mode: 0o644}}})
			if err != nil {
				t.Fatal(err)
			}
			held := countOf(t, db, "SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('A/h.mkv' AS BLOB) AND c.disk_id = 't1'")
			conflict := countOf(t, db, "SELECT count(*) FROM files WHERE lpath = CAST('A/h.mkv' AS BLOB) AND state = 'conflict'")
			if c.wait {
				if !slices.Equal(written.NoRow, []string{"A/h.mkv"}) || held != 0 || conflict != 0 {
					t.Errorf("no row %q, %d copies on t1, %d conflicts: want it left with no row", written.NoRow, held, conflict)
				}
				return
			}
			if len(written.NoRow) != 0 || held != 1 || conflict != 1 {
				t.Errorf("no row %q, %d copies on t1, %d conflicts: want it recorded, a conflict", written.NoRow, held, conflict)
			}
		})
	}
}
