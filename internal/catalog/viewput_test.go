package catalog

import (
	"database/sql"
	"testing"
)

type journaled struct {
	kind, disk, from, to, key, state string
	folder, taken                    bool
	presented                        any
}

func journalOf(t *testing.T, films map[int64]string, copies map[int64]string, ops ...journaled) *sql.DB {
	t.Helper()
	db, _ := newPool(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"t1", "t2"} {
		exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state)
			VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', ?, '[]', 'online')`, id, id, "/"+id, i)
	}
	for id, path := range films {
		exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, ?, 1, 1, 1, 'deferred', 'ok', 1, 1)", id, []byte(path))
	}
	for id, key := range copies {
		exec("INSERT INTO copies(file_id, disk_id, file_key, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (?, 't1', ?, 1, 1, 1, 'atoll', 1, 'ok')", id, key)
	}
	for i, o := range ops {
		var to, key, taken, sent, from any
		if o.to != "" {
			to = []byte(o.to)
		}
		if o.key != "" {
			key = o.key
		}
		if o.taken {
			taken = 1
		}
		if o.kind == "move" {
			from = "t2"
		}
		if o.kind == "replace" || o.kind == "move" {
			sent = i + 1
			exec("INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES (?, ?, 'trash', ?, x'74', '99', 1, 'done')", sent, o.disk, []byte(o.from))
		}
		exec("INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, taken_ns, presented_id, disk2_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)",
			i+1, o.kind, o.disk, []byte(o.from), to, o.folder, key, sent, o.state, taken, o.presented, from)
	}
	return db
}

func TestViewPutAt(t *testing.T) {
	put := journaled{kind: "replace", disk: "t1", from: "a.save", to: "a", key: "7", state: "done"}
	with := func(edit func(o *journaled)) journaled {
		o := put
		edit(&o)
		return o
	}
	for name, c := range map[string]struct {
		op   journaled
		want bool
	}{
		"replaced there":     {put, true},
		"renamed there":      {with(func(o *journaled) { o.kind = "rename" }), true},
		"on its way there":   {with(func(o *journaled) { o.state = "planned" }), true},
		"made there":         {journaled{kind: "create", disk: "t1", from: "a", state: "open"}, true},
		"moved there":        {journaled{kind: "move", disk: "t1", from: "a", key: "8", state: "done"}, true},
		"another inode":      {with(func(o *journaled) { o.key = "8" }), false},
		"another disk":       {with(func(o *journaled) { o.disk = "t2" }), false},
		"another name":       {with(func(o *journaled) { o.to = "b" }), false},
		"renamed away":       {with(func(o *journaled) { o.from, o.to = "a", "b" }), false},
		"undone":             {with(func(o *journaled) { o.state = "undone" }), false},
		"taken in":           {with(func(o *journaled) { o.taken = true }), false},
		"a folder":           {with(func(o *journaled) { o.kind, o.folder = "rename", true }), false},
		"deleted there":      {journaled{kind: "unlink", disk: "t1", from: "a", key: "7", state: "done"}, false},
		"made at a new name": {journaled{kind: "create", disk: "t1", from: "b", state: "open"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			db := journalOf(t, nil, nil, c.op)
			if got, err := ViewPutAt(t.Context(), db, "t1", "a", "7"); err != nil || got != c.want {
				t.Errorf("%v, %v; want %v", got, err, c.want)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := ViewPutAt(t.Context(), db, "t1", "a", "7"); err == nil {
				t.Error("no error from a closed catalog")
			}
		})
	}
}

func TestMadeByAtollAt(t *testing.T) {
	db := journalOf(t, map[int64]string{1: "a", 2: "b"}, map[int64]string{1: "7", 2: "8"})
	if _, err := db.ExecContext(t.Context(), "UPDATE copies SET created_by = 'user' WHERE file_id = 2"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		disk, path, key string
		want            bool
	}{{"t1", "a", "7", true}, {"t1", "a", "8", false}, {"t1", "b", "7", false}, {"t2", "a", "7", false}, {"t1", "b", "8", false}} {
		if got, err := MadeByAtollAt(t.Context(), db, c.disk, c.path, c.key); err != nil || got != c.want {
			t.Errorf("%s at %s on %s: %v, %v; want %v", c.key, c.path, c.disk, got, err, c.want)
		}
	}
	for _, c := range []struct {
		change string
		at     string
		want   bool
	}{{"old_lpath = x'7a'", "a", false}, {"old_lpath = x'7a'", "z", true}, {"state = 'pending'", "z", false}} {
		if _, err := db.ExecContext(t.Context(), "UPDATE copies SET "+c.change+" WHERE file_id = 1"); err != nil {
			t.Fatal(err)
		}
		if got, err := MadeByAtollAt(t.Context(), db, "t1", c.at, "7"); err != nil || got != c.want {
			t.Errorf("%s, at %s: %v, %v; want %v", c.change, c.at, got, err, c.want)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := MadeByAtollAt(t.Context(), db, "t1", "a", "7"); err == nil {
		t.Error("no error from a closed catalog")
	}
}

func TestPresentNow(t *testing.T) {
	first := journaled{kind: "replace", disk: "t1", from: "a.save", to: "a", key: "7", state: "done", presented: 1}
	last := journaled{kind: "replace", disk: "t2", from: "b", to: "a", key: "9", state: "done", presented: 0}
	films, copies := map[int64]string{1: "z", 4: "a"}, map[int64]string{4: "7"}
	for name, c := range map[string]struct {
		copies map[int64]string
		ops    []journaled
		want   int64
	}{
		"the catalog holds what the view had put there": {copies, []journaled{first, last}, 4},
		"it does not":                            {map[int64]string{4: "6"}, []journaled{first, last}, 0},
		"held at another name":                   {map[int64]string{1: "7"}, []journaled{first, last}, 0},
		"put there and deleted since":            {copies, []journaled{first, {kind: "unlink", disk: "t1", from: "a", key: "7", state: "done"}, last}, 0},
		"renamed away since":                     {copies, []journaled{first, {kind: "rename", disk: "t1", from: "a", to: "c", key: "7", state: "done"}, last}, 0},
		"put there by an operation undone":       {copies, []journaled{{kind: "replace", disk: "t1", from: "a.save", to: "a", key: "7", state: "undone"}, last}, 0},
		"put there after it":                     {copies, []journaled{last, first}, 0},
		"put there by a rename taken in":         {copies, []journaled{{kind: "rename", disk: "t1", from: "c", to: "a", key: "7", state: "done", taken: true}, last}, 4},
		"a link made there since":                {copies, []journaled{first, {kind: "link", disk: "t1", from: "c", to: "a", key: "7", state: "done"}, last}, 0},
		"a replacement from before the journal":  {copies, []journaled{first, {kind: "replace", disk: "t2", from: "b", to: "a", key: "9", state: "done"}}, -1},
		"what it put there is the replacement's": {copies, []journaled{first, {kind: "replace", disk: "t1", from: "a", to: "a", key: "7", state: "done", presented: 0}}, 0},
	} {
		for _, apply := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				db := journalOf(t, films, c.copies, c.ops...)
				id := int64(0)
				for i, o := range c.ops {
					if o.presented == 0 || o.presented == nil && o.kind == "replace" && o.state == "done" {
						id = int64(i + 1)
					}
				}
				open, err := OpenViewOps(t.Context(), db)
				if err != nil {
					t.Fatal(err)
				}
				if err := PresentNow(t.Context(), db, open, apply); err != nil {
					t.Fatal(err)
				}
				var read, kept sql.NullInt64
				for i := range open {
					if open[i].ID == id {
						read = open[i].Presented
					}
				}
				if err := db.QueryRowContext(t.Context(), "SELECT presented_id FROM view_ops WHERE id = ?", id).Scan(&kept); err != nil {
					t.Fatal(err)
				}
				want, row := sql.NullInt64{Int64: c.want, Valid: true}, sql.NullInt64{Int64: c.want, Valid: true}
				if c.want < 0 {
					want, row = sql.NullInt64{}, sql.NullInt64{}
				} else if !apply {
					row.Int64 = 0
				}
				if read != want || kept != row {
					t.Errorf("applied %v: read %v, want %v; the row %v, want %v", apply, read, want, kept, row)
				}
			})
		}
	}
}
