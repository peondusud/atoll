package view

import (
	"testing"
)

func TestTheCopyALateCopysNameIsFreedOf(t *testing.T) {
	const a, b, c, d = "Films/a.mkv", "Films/b.mkv", "Films/c.mkv", "Films/d.mkv"
	type act struct {
		viewAct
		presented any
		state     string
	}
	over := func(from string, presented any) act {
		return act{viewAct: viewAct{kind: "replace", disk: "t1", from: from, to: b}, presented: presented}
	}
	for _, tc := range []struct {
		name      string
		acts      []act
		set       string
		replacing int64
		want      bool
	}{
		{name: "nothing replaced it"},
		{name: "being replaced now", replacing: 2, want: true},
		{name: "another file being replaced now", replacing: 1},
		{name: "replaced", acts: []act{over(a, 2)}, want: true},
		{name: "another file replaced there", acts: []act{over(a, 1)}},
		{name: "replaced, the journal without the file", acts: []act{over(a, nil)}},
		{name: "a replacement not made", acts: []act{{viewAct: over(a, 2).viewAct, presented: 2, state: "undone"}}},
		{name: "a replacement under way", acts: []act{{viewAct: over(a, 2).viewAct, presented: 2, state: "planned"}}},
		{name: "replaced at another name", acts: []act{{viewAct: viewAct{kind: "replace", disk: "t1", from: a, to: c}, presented: 2}}},
		{name: "a folder renamed, then replaced", acts: []act{{viewAct: viewAct{kind: "rename", disk: "t1", from: "Shows", to: "Series", folder: true}}, over(a, 2)}, want: true},
		{name: "replaced, then saved on its disk", acts: []act{over(a, 2), {viewAct: viewAct{kind: "replace", disk: "t2", from: c, to: b}}}},
		{name: "replaced, then its name left on its disk", acts: []act{over(a, 2), {viewAct: viewAct{kind: "rename", disk: "t2", from: b, to: d}}}},
		{name: "replaced, then its name left on another disk", acts: []act{over(a, 2), {viewAct: viewAct{kind: "rename", disk: "t1", from: b, to: d}}}, want: true},
		{name: "replaced, then its folder renamed", acts: []act{over(a, 2), {viewAct: viewAct{kind: "rename", disk: "t1", from: "Shows", to: "Series", folder: true}}}},
		{name: "in conflict", acts: []act{over(a, 2)}, set: "UPDATE files SET state = 'conflict' WHERE id = 2"},
		{name: "corrupt", acts: []act{over(a, 2)}, set: "UPDATE files SET state = 'corrupt' WHERE id = 2"},
		{name: "in excess", acts: []act{over(a, 2)}, set: "UPDATE copies SET state = 'surplus' WHERE file_id = 2 AND disk_id = 't2'", want: true},
		{name: "its copy corrupt", acts: []act{over(a, 2)}, set: "UPDATE copies SET state = 'corrupt' WHERE file_id = 2 AND disk_id = 't2'"},
		{name: "its copy stale", acts: []act{over(a, 2)}, set: "UPDATE copies SET state = 'stale' WHERE file_id = 2 AND disk_id = 't2'"},
		{name: "changed since", acts: []act{over(a, 2)}, set: "UPDATE copies SET ctime_ns = 2 WHERE file_id = 2 AND disk_id = 't2'"},
		{name: "another file there", acts: []act{over(a, 2)}, set: "UPDATE copies SET file_key = 'none' WHERE file_id = 2 AND disk_id = 't2'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newCopiesOnDisks(t, []string{"t2:" + b}, nil)
			for i, path := range []string{a, b} {
				w.exec(t, `INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
					VALUES (?, CAST(? AS BLOB), 4, 9, 1, 'deferred', 'ok', 0, 0)`, i+1, path)
				for _, disk := range []string{"t1", "t2"} {
					key := "row " + disk + path
					if disk == "t2" && path == b {
						key = w.inode(t, "t2", b)
					}
					w.exec(t, `INSERT INTO copies(file_id, disk_id, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state, mode, uid, gid, nlink, file_key)
						VALUES (?, ?, 4, 9, 1, 'user', 0, 'ok', 420, 1, 2, 1, ?)`, i+1, disk, key)
				}
			}
			for i := range tc.acts {
				w.act(t, i+1, &tc.acts[i].viewAct)
				w.exec(t, "UPDATE view_ops SET presented_id = ? WHERE id = ?", tc.acts[i].presented, i+1)
				if tc.acts[i].state != "" {
					w.exec(t, "UPDATE view_ops SET state = ? WHERE id = ?", tc.acts[i].state, i+1)
				}
			}
			if tc.set != "" {
				w.exec(t, tc.set)
			}
			got, err := w.tree.ReplacedCopyAt(t.Context(), "t2", b, tc.replacing)
			if err != nil {
				t.Fatal(err)
			}
			if (got != nil) != tc.want {
				t.Fatalf("the copy: %+v, want one: %v", got, tc.want)
			}
			if got != nil && (got.FileID != 2 || got.Path != b || got.FilePath != b || got.Size.Int64 != 4 || got.MtimeNS.Int64 != 9 || got.CtimeNS.Int64 != 1 || got.FileKey.String != w.inode(t, "t2", b)) {
				t.Errorf("the copy: %+v", got)
			}
		})
	}
}
