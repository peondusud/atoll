package catalog

import (
	"slices"
	"strings"
	"testing"
)

func TestACopyAtANameTheViewEmptiedWaitsForTheFileTheViewBroughtThereAlone(t *testing.T) {
	type op struct {
		kind, from, to, key string
		folder              bool
		state               string
		taken               bool
	}
	folder := op{kind: "rename", from: "A", to: "B", folder: true, state: "done"}
	file := op{kind: "rename", from: "A/g.mkv", to: "B/g.mkv", key: "1", state: "done"}
	unlink := op{kind: "unlink", from: "B/g.mkv", key: "1", state: "done"}
	replace := op{kind: "replace", from: "B/x.mkv", to: "B/g.mkv", key: "5", state: "done"}
	with := func(o op, state string, taken bool) op {
		o.state, o.taken = state, taken
		return o
	}
	for _, c := range []struct {
		name string
		ops  []op
		disk string
		wait bool
	}{
		{"its folder renamed, then deleted", []op{folder, unlink}, "online", true},
		{"its folder renamed, then replaced", []op{folder, replace}, "online", true},
		{"itself renamed, then deleted", []op{file, unlink}, "online", true},
		{"itself renamed, then replaced", []op{file, replace}, "online", true},
		{"its folder renamed, then deleted, its disk failed", []op{folder, unlink}, "failed", true},
		{"its folder renamed, then deleted, its one disk failed", []op{folder, unlink}, "failed", false},
		{"its folder renamed, then replaced, its one disk taken out", []op{folder, replace}, "retired", false},
		{"moved there directly, then deleted", []op{unlink}, "online", false},
		{"moved there directly, then replaced", []op{replace}, "online", false},
		{"moved there directly, then replaced, its disk taken out", []op{replace}, "retired", false},
		{"deleted before its folder was renamed", []op{unlink, folder}, "online", false},
		{"its folder's rename taken in", []op{with(folder, "done", true), unlink}, "online", false},
		{"its folder's rename only planned", []op{with(folder, "planned", false), unlink}, "online", false},
		{"a folder whose name begins the same renamed", []op{{kind: "rename", from: "A/g", to: "B/g", folder: true, state: "done"}, unlink}, "online", false},
		{"its deletion taken in", []op{folder, with(unlink, "done", true)}, "online", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, _ := newPool(t)
			ctx := t.Context()
			if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0), oneDisk("t2", "u2", 1), oneDisk("t3", "u3", 2)}); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteWalk(ctx, db, "t2", 1, &Walk{Copies: []NewCopy{{Path: "A/g.mkv", Size: 4, FileKey: "1", Nlink: 1, Mode: 0o644}}}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(c.name, "one disk") {
				if _, err := WriteWalk(ctx, db, "t3", 1, &Walk{Copies: []NewCopy{{Path: "A/g.mkv", Size: 4, FileKey: "3", Nlink: 1, Mode: 0o644}}}); err != nil {
					t.Fatal(err)
				}
			}
			exec(t, db, "UPDATE disks SET state = ? WHERE id = 't2'", c.disk)
			for i, o := range c.ops {
				var to, key, opID, taken any
				if o.to != "" {
					to = []byte(o.to)
				}
				if o.key != "" {
					key = o.key
				}
				if o.kind != "rename" {
					opID = int64(i + 100)
					exec(t, db, `INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (?, 't2', 'trash', ?, '1', 5, 'done')`, opID, []byte("B/g.mkv"))
				}
				if o.taken {
					taken = int64(9)
				}
				exec(t, db, `INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, taken_ns) VALUES (?, 't2', ?, ?, ?, ?, ?, ?, ?, ?)`,
					o.kind, []byte(o.from), to, o.folder, key, opID, o.state, int64(i+2), taken)
			}
			written, err := WriteWalk(ctx, db, "t1", 10, &Walk{Copies: []NewCopy{{Path: "B/g.mkv", Size: 7, FileKey: "9", Nlink: 1, Mode: 0o644}}})
			if err != nil {
				t.Fatal(err)
			}
			var left []string
			held := 1
			if c.wait {
				left, held = []string{"B/g.mkv"}, 0
			}
			got := countOf(t, db, "SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('B/g.mkv' AS BLOB) AND c.disk_id = 't1'")
			if !slices.Equal(written.NoRow, left) || got != held {
				t.Errorf("left with no row %q, %d copies recorded on t1: want %q and %d", written.NoRow, got, left, held)
			}
		})
	}
}
