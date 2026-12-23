package catalog

import (
	"testing"
)

// carriedSave follows a save of the view from the replacement that names the file it replaced, by the view's renames
// of that inode on that disk, to the file's path, and by nothing else (flaw 149; specs.md §15.10).
func TestACarriedSaveFollowsTheViewsRenamesOfItsInodeAlone(t *testing.T) {
	type row struct {
		kind, disk, from, to, key string
		presented                 any
		taken                     bool
	}
	save := row{kind: "replace", disk: "d1", from: "G.save", to: "G", key: "42", presented: int64(9)}
	back := row{kind: "rename", disk: "d1", from: "G", to: "F", key: "42"}
	for _, c := range []struct {
		name string
		rows []row
		want bool
	}{
		{"saved at G, renamed back to F", []row{save, back}, true},
		{"by two renames", []row{save, {kind: "rename", disk: "d1", from: "G", to: "H", key: "42"}, {kind: "rename", disk: "d1", from: "H", to: "F", key: "42"}}, true},
		{"a replacement onto F carries it too", []row{save, {kind: "replace", disk: "d1", from: "G", to: "F", key: "42", presented: int64(9)}}, true},
		{"saved at F itself, flaw 133's", []row{{kind: "replace", disk: "d1", from: "F.save", to: "F", key: "42", presented: int64(9)}}, false},
		{"another inode renamed", []row{save, {kind: "rename", disk: "d1", from: "G", to: "F", key: "43"}}, false},
		{"the save of another file", []row{{kind: "replace", disk: "d1", from: "G.save", to: "G", key: "42", presented: int64(8)}, back}, false},
		{"what the view made itself", []row{{kind: "replace", disk: "d1", from: "G.save", to: "G", key: "42", presented: int64(0)}, back}, false},
		{"journaled before migration 0039", []row{{kind: "replace", disk: "d1", from: "G.save", to: "G", key: "42"}, back}, false},
		{"deleted at G between", []row{save, {kind: "unlink", disk: "d1", from: "G"}, back}, false},
		{"something else renamed onto G between", []row{save, {kind: "replace", disk: "d1", from: "X", to: "G", key: "44", presented: int64(9)}, back}, false},
		{"renamed back on another disk", []row{save, {kind: "rename", disk: "d2", from: "G", to: "F", key: "42"}}, false},
		{"its rename taken in", []row{save, {kind: "rename", disk: "d1", from: "G", to: "F", key: "42", taken: true}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := open(t)
			ctx := t.Context()
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			for _, d := range []string{"d1", "d2"} {
				if _, err := tx.ExecContext(ctx, `INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state)
					VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', ?, '[]', 'online')`, d, "uuid-"+d, "/"+d, map[string]int{"d1": 0, "d2": 1}[d]); err != nil {
					t.Fatal(err)
				}
			}
			for i, r := range c.rows {
				var to any
				if r.to != "" {
					to = []byte(r.to)
				}
				var key any
				if r.key != "" {
					key = r.key
				}
				var taken, op any
				if r.taken {
					taken = int64(i + 10)
				}
				// A replacement names its trash's operation of ops.
				if r.kind == "replace" {
					op = int64(i + 100)
					if _, err := tx.ExecContext(ctx, `INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (?, ?, 'trash', ?, ?, 5, 'done')`,
						op, r.disk, []byte(r.to), r.key); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, presented_id, taken_ns)
					VALUES (?, ?, ?, ?, 0, ?, ?, 'done', ?, ?, ?)`, r.kind, r.disk, []byte(r.from), to, key, op, int64(i+1), r.presented, taken); err != nil {
					t.Fatal(err)
				}
			}
			got, err := carriedSave(ctx, tx, "d1", 9, "F", "42")
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("carriedSave: %v, want %v", got, c.want)
			}
		})
	}
}
