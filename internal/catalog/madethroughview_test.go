package catalog

import (
	"maps"
	"slices"
	"testing"
)

func TestMadeThroughView(t *testing.T) {
	type op struct {
		kind, disk, from, to, key, state string
		folder, taken                    bool
	}
	create := op{kind: "create", disk: "t1", from: "a.save", state: "done"}
	taken := create
	taken.taken = true
	renamed := op{kind: "rename", disk: "t1", from: "a.save", to: "a", key: "7", state: "done"}
	with := func(o op, edit func(o *op)) op {
		edit(&o)
		return o
	}
	for name, c := range map[string]struct {
		ops  []op
		want map[string]int64
	}{
		"nothing done":          {nil, map[string]int64{}},
		"made alone":            {[]op{create}, map[string]int64{}},
		"made, then renamed":    {[]op{create, renamed}, map[string]int64{"t1\x007": 10}},
		"its making taken in":   {[]op{taken, renamed}, map[string]int64{"t1\x007": 10}},
		"made, then replacing":  {[]op{create, with(renamed, func(o *op) { o.kind = "replace" })}, map[string]int64{"t1\x007": 10}},
		"renamed, not made":     {[]op{renamed}, map[string]int64{}},
		"made on another disk":  {[]op{with(create, func(o *op) { o.disk = "t2" }), renamed}, map[string]int64{}},
		"making undone":         {[]op{with(create, func(o *op) { o.state = "undone" }), renamed}, map[string]int64{}},
		"a folder's rename":     {[]op{create, with(renamed, func(o *op) { o.folder = true })}, map[string]int64{}},
		"made, then deleted":    {[]op{create, {kind: "unlink", disk: "t1", from: "a.save", key: "7", state: "done"}}, map[string]int64{"t1\x007": 10}},
		"another at that name":  {[]op{create, renamed, with(renamed, func(o *op) { o.key = "8" })}, map[string]int64{"t1\x007": 10}},
		"renamed on, then gone": {[]op{create, renamed, {kind: "unlink", disk: "t1", from: "a", key: "7", state: "done"}, {kind: "rename", disk: "t1", from: "a", to: "b", key: "9", state: "done"}}, map[string]int64{"t1\x007": 10}},
		"replaced since": {
			[]op{create, renamed, {kind: "replace", disk: "t1", from: "x", to: "a", key: "9", state: "done"}, {kind: "rename", disk: "t1", from: "a", to: "b", key: "9", state: "done"}},
			map[string]int64{"t1\x007": 10},
		},
		"made twice": {[]op{create, renamed, create, with(renamed, func(o *op) { o.kind, o.key = "replace", "8" })}, map[string]int64{"t1\x007": 10, "t1\x008": 30}},
		"the inode given again": {
			[]op{create, renamed, create, with(renamed, func(o *op) { o.kind = "replace" })},
			map[string]int64{"t1\x007": 30},
		},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newPool(t)
			for i, o := range c.ops {
				var to, key, at, trash any
				if o.to != "" {
					to = []byte(o.to)
				}
				if o.key != "" {
					key = o.key
				}
				if o.taken {
					at = 1000
				}
				if o.kind == "replace" {
					trash = i + 1
					if _, err := db.ExecContext(t.Context(), `INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state)
						VALUES (?, ?, 'trash', x'61', '99', 1, 'done')`, trash, o.disk); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := db.ExecContext(t.Context(), `INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, taken_ns)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, o.kind, o.disk, []byte(o.from), to, o.folder, key, trash, o.state, (i+1)*10, at); err != nil {
					t.Fatal(err)
				}
			}
			open, err := OpenViewOps(t.Context(), db)
			if err != nil {
				t.Fatal(err)
			}
			got, err := MadeThroughView(t.Context(), db, open)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(got, c.want) {
				t.Errorf("made %v, want %v", got, c.want)
			}
		})
	}
	db, _ := newPool(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := MadeThroughView(t.Context(), db, []ViewOp{{Kind: ViewRename, FileKey: "7", Folder: true}, {Kind: ViewCreate}}); err != nil || len(got) != 0 {
		t.Errorf("with no file's inode in the journal: %v, %v", got, err)
	}
	if _, err := MadeThroughView(t.Context(), db, []ViewOp{{Kind: ViewRename, FileKey: "7"}}); err == nil {
		t.Error("no error from a closed catalog")
	}
	if _, err := CopySeenSince(t.Context(), db, 1, "t1"); err == nil {
		t.Error("no error for a copy the catalog has not")
	}
}

func TestCarryRename(t *testing.T) {
	type op struct{ kind, disk, from, to, key, state string }
	first := op{"rename", "t1", "a", "b", "7", "planned"}
	for name, c := range map[string]struct {
		before []op
		path   string
		states string
	}{
		"alone":              {nil, "b", "planned"},
		"after another":      {[]op{first}, "a", "done,planned"},
		"after two":          {[]op{{"rename", "t1", "z", "a", "7", "done"}, first}, "a", "done,done,planned"},
		"one done already":   {[]op{{"rename", "t1", "a", "b", "7", "done"}}, "b", "done,planned"},
		"another disk's":     {[]op{{"rename", "t2", "a", "b", "7", "planned"}}, "b", "planned,planned"},
		"another inode's":    {[]op{{"rename", "t1", "a", "b", "8", "planned"}}, "b", "planned,planned"},
		"to another name":    {[]op{{"rename", "t1", "a", "c", "7", "planned"}}, "b", "planned,planned"},
		"no rename":          {[]op{{"trash", "t1", "a", "b", "7", "planned"}}, "b", "planned,planned"},
		"the latest of both": {[]op{{"rename", "t1", "y", "b", "7", "planned"}, first}, "a", "planned,done,planned"},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newPool(t)
			var id int64
			for _, o := range append(c.before, op{"rename", "t1", "b", "c", "7", "planned"}) {
				res, err := db.ExecContext(t.Context(), "INSERT INTO ops(disk_id, kind, path, path2, file_key, started_ns, state) VALUES (?, ?, ?, ?, ?, 1, ?)",
					o.disk, o.kind, []byte(o.from), []byte(o.to), o.key, o.state)
				if err != nil {
					t.Fatal(err)
				}
				if id, err = res.LastInsertId(); err != nil {
					t.Fatal(err)
				}
			}
			if err := CarryRename(t.Context(), db, &Op{ID: id, Disk: "t1", Path: "b", Path2: "c", FileKey: "7"}); err != nil {
				t.Fatal(err)
			}
			var path, states string
			if err := db.QueryRowContext(t.Context(), "SELECT CAST(path AS TEXT) FROM ops WHERE id = ?", id).Scan(&path); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRowContext(t.Context(), "SELECT group_concat(state) FROM (SELECT state FROM ops ORDER BY id)").Scan(&states); err != nil {
				t.Fatal(err)
			}
			if path != c.path || states != c.states {
				t.Errorf("from %s, %s; want from %s, %s", path, states, c.path, c.states)
			}
		})
	}
}

func TestPlacesOfCopy(t *testing.T) {
	type op struct{ kind, disk, from, to, key, state string }
	sent := op{"rename", "t1", "a", "b", "7", "planned"}
	with := func(edit func(o *op)) []op {
		o := sent
		edit(&o)
		return []op{o}
	}
	for name, c := range map[string]struct {
		old    string
		ops    []op
		viewed bool
		want   []string
	}{
		"at its file's name":       {"", nil, false, []string{"a"}},
		"at an old name":           {"z", nil, false, []string{"z"}},
		"sent on":                  {"", []op{sent}, false, []string{"a", "b"}},
		"sent on from an old name": {"z", with(func(o *op) { o.from = "z" }), false, []string{"z", "b"}},
		"sent on from elsewhere":   {"z", []op{sent}, false, []string{"z"}},
		"sent on twice":            {"", []op{sent, {"rename", "t1", "a", "c", "7", "planned"}}, false, []string{"a", "c"}},
		"by the view itself":       {"", []op{sent}, true, []string{"a"}},
		"sent on and recorded":     {"", with(func(o *op) { o.state = "done" }), false, []string{"a"}},
		"on another disk":          {"", with(func(o *op) { o.disk = "t2" }), false, []string{"a"}},
		"another inode":            {"", with(func(o *op) { o.key = "8" }), false, []string{"a"}},
		"to the trash":             {"", with(func(o *op) { o.kind = "trash" }), false, []string{"a"}},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newPool(t)
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
					t.Fatal(err)
				}
			}
			var old any
			if c.old != "" {
				old = []byte(c.old)
			}
			for i, id := range []string{"t1", "t2"} {
				exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state)
					VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', ?, '[]', 'online')`, id, id, "/"+id, i)
			}
			exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (1, x'61', 1, 1, 1, 'deferred', 'ok', 1, 1)")
			exec("INSERT INTO copies(file_id, disk_id, old_lpath, file_key, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (1, 't1', ?, '7', 1, 1, 1, 'user', 1, 'ok')", old)
			for i, o := range c.ops {
				exec("INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES (?, ?, ?, ?, ?, ?, 1, ?)", i+1, o.disk, o.kind, []byte(o.from), []byte(o.to), o.key, o.state)
			}
			if c.viewed {
				exec("INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, rename_op_id, state, at_ns) VALUES ('rename', 't1', x'61', x'62', 0, '7', 1, 'planned', 1)")
			}
			path, places, err := PlacesOfCopy(t.Context(), db, 1, "t1")
			if err != nil || path != "a" || !slices.Equal(places, c.want) {
				t.Errorf("%q at %q, %v; want a at %q", path, places, err, c.want)
			}
			if path, places, err := PlacesOfCopy(t.Context(), db, 1, "t2"); err != nil || path != "" || places != nil {
				t.Errorf("with no copy there: %q at %q, %v", path, places, err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if _, _, err := PlacesOfCopy(t.Context(), db, 1, "t1"); err == nil {
				t.Error("no error from a closed catalog")
			}
		})
	}
}
