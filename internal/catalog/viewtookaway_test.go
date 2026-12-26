package catalog

import "testing"

func TestViewTookAway(t *testing.T) {
	type op struct {
		kind, disk, from, to, key, state string
		folder                           bool
	}
	away := op{"rename", "t1", "a", "b", "7", "done", false}
	back := op{"replace", "t1", "b", "a", "7", "done", false}
	for name, c := range map[string]struct {
		ops  []op
		want bool
	}{
		"nothing done":               {nil, false},
		"renamed":                    {[]op{away}, true},
		"renamed over another":       {[]op{{"replace", "t1", "a", "b", "7", "done", false}}, true},
		"renamed, then back":         {[]op{away, back}, false},
		"back, then renamed again":   {[]op{away, back, away}, true},
		"undone":                     {[]op{{"rename", "t1", "a", "b", "7", "undone", false}}, false},
		"another name":               {[]op{{"rename", "t1", "c", "b", "7", "done", false}}, false},
		"another file":               {[]op{{"rename", "t1", "a", "b", "8", "done", false}}, false},
		"that inode, another disk's": {[]op{{"rename", "t2", "a", "b", "7", "done", false}}, false},
		"a folder":                   {[]op{{"rename", "t1", "a", "b", "7", "done", true}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newPool(t)
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
					t.Fatal(err)
				}
			}
			if err := SyncDisks(t.Context(), db, []Disk{
				{ID: "t1", UUID: "11111111-1111-4111-8111-111111111111", FS: "ext4", Mount: "/t1", Root: "media", Workdir: "Atoll", Role: "data", State: "online"},
				{ID: "t2", UUID: "22222222-2222-4222-8222-222222222222", FS: "ext4", Mount: "/t2", Root: "media", Workdir: "Atoll", Role: "data", Position: 1, State: "online"},
			}); err != nil {
				t.Fatal(err)
			}
			exec("INSERT INTO files(id, lpath, lpath_key, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (1, CAST('a' AS BLOB), 'a', 1, 1, 1, 'deferred', 'ok', 1, 1)")
			exec("INSERT INTO copies(file_id, disk_id, file_key, size, created_by, first_seen_ns, state) VALUES (1, 't1', '7', 1, 'user', 1, 'ok')")
			for i, o := range c.ops {
				var op any
				if o.kind == "replace" {
					exec("INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (?, ?, 'trash', x'61', '9', 1, 'done')", i+1, o.disk)
					op = i + 1
				}
				exec("INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, taken_ns) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 2)",
					i+1, o.kind, o.disk, []byte(o.from), []byte(o.to), o.folder, o.key, op, o.state)
			}
			got, err := ViewTookAway(t.Context(), db, int64(len(c.ops)+1), "a", 1)
			if err != nil || got != c.want {
				t.Errorf("got %v, %v, want %v", got, err, c.want)
			}
			if got, err := ViewTookAway(t.Context(), db, 1, "a", 1); err != nil || got {
				t.Errorf("before the first: %v, %v", got, err)
			}
		})
	}
	db, _ := newPool(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ViewTookAway(t.Context(), db, 10, "a", 1); err == nil {
		t.Error("no error from a closed catalog")
	}
}
