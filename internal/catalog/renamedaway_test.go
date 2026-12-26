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

func TestACopyAtANameFacesTheFileThatCameThereOnceTheOneRenamedAwayFollowed(t *testing.T) {
	type op struct {
		kind, disk, from, to, state, key string
	}
	away := op{"rename", "t2", "S/h", "S/g", "done", "2"}
	for name, c := range map[string]struct {
		ops  []op
		at   string
		left string
		wait bool
		own  string
		disk string
	}{
		"it followed":                          {[]op{away}, "S/g", "", false, "", "t2"},
		"it followed, by a replacement":        {[]op{{"replace", "t2", "S/h", "S/g", "done", "2"}}, "S/g", "", false, "", "t2"},
		"it has yet to follow":                 {[]op{away}, "F/g", "", true, "", "t2"},
		"it followed on, renamed since":        {[]op{away, {"rename", "t2", "S/g", "S/i", "done", "2"}}, "S/i", "", false, "", "t2"},
		"it followed on, replacing another":    {[]op{away, {"replace", "t2", "S/g", "S/i", "done", "2"}}, "S/i", "", false, "", "t2"},
		"its next rename is only planned":      {[]op{away, {"rename", "t2", "S/g", "S/i", "planned", "2"}}, "S/i", "", true, "", "t2"},
		"it is where it was before":            {[]op{{"rename", "t2", "S/i", "S/h", "done", "2"}, away}, "S/i", "", true, "", "t2"},
		"it is where an earlier rename put it": {[]op{{"rename", "t2", "S/j", "S/i", "done", "2"}, away}, "S/i", "", true, "", "t2"},
		"linked there since":                   {[]op{away, {"link", "t2", "S/g", "S/i", "done", "2"}}, "S/i", "", true, "", "t2"},
		"renamed on another disk":              {[]op{away, {"rename", "t1", "S/g", "S/i", "done", "2"}}, "S/i", "", true, "", "t2"},
		"its copy is there, behind its file":   {[]op{away}, "S/i", "S/g", false, "", "t2"},
		"its copy is behind, elsewhere":        {[]op{away}, "S/g", "S/i", true, "", "t2"},
		"another file moved since":             {[]op{{"rename", "t2", "S/h", "S/g", "done", "7"}, {"rename", "t2", "F/x", "F/g", "done", "2"}}, "F/g", "", true, "", "t2"},
		"another disk's file moved since":      {[]op{away, {"rename", "t1", "F/x", "F/g", "done", "2"}}, "F/g", "", true, "", "t1"},
		"its own copy went, not its file":      {[]op{away}, "F/g", "", true, "S/g", "t2"},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newPool(t)
			ctx := t.Context()
			if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0), oneDisk("t2", "u2", 1)}); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteWalk(ctx, db, "t2", 1, &Walk{Copies: []NewCopy{
				{Path: "S/h", Size: 4, FileKey: "1", Nlink: 1, Mode: 0o644}, {Path: c.at, Size: 5, FileKey: "2", Nlink: 1, Mode: 0o644}}}); err != nil {
				t.Fatal(err)
			}
			if c.left != "" {
				exec(t, db, "UPDATE copies SET old_lpath = ? WHERE file_key = '2'", []byte(c.left))
			}
			exec(t, db, "UPDATE copies SET disk_id = ? WHERE file_key = '2'", c.disk)
			if c.own != "" {
				exec(t, db, "UPDATE copies SET file_key = '5' WHERE file_key = '2'")
				exec(t, db, "UPDATE copies SET file_key = '2', old_lpath = ? WHERE file_key = '1'", []byte(c.own))
			}
			for i, o := range c.ops {
				var opID any
				if o.kind == "replace" {
					opID = int64(i + 100)
					exec(t, db, `INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (?, 't2', 'trash', ?, '3', 5, 'done')`, opID, []byte(o.to))
				}
				exec(t, db, `INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns) VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?)`,
					o.kind, o.disk, []byte(o.from), []byte(o.to), o.key, opID, o.state, int64(i+2))
			}
			written, err := WriteWalk(ctx, db, "t1", 10, &Walk{Copies: []NewCopy{{Path: "S/h", Size: 7, FileKey: "9", Nlink: 1, Mode: 0o644}}})
			if err != nil {
				t.Fatal(err)
			}
			held := countOf(t, db, "SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 't1' AND f.lpath = CAST('S/h' AS BLOB)")
			if c.wait != slices.Equal(written.NoRow, []string{"S/h"}) || c.wait != (held == 0) {
				t.Errorf("no row %q, %d copies on t1: want it to wait %v", written.NoRow, held, c.wait)
			}
		})
	}
}

func TestWhatTheViewSavedAgainAtANameItRenamedAFileAwayFromIsAnotherFile(t *testing.T) {
	type op struct {
		kind, disk, from, to, key, state string
		folder, taken                    bool
		presented                        any
	}
	away := op{kind: "rename", disk: "t2", from: "A/h.mkv", to: "A/g", key: "1"}
	again := op{kind: "replace", disk: "t1", from: "A/h.mkv.save", to: "A/h.mkv", key: "9", presented: 0}
	unlink := op{kind: "unlink", disk: "t1", from: "A/h.mkv", key: "8"}
	put := op{kind: "rename", disk: "t1", from: "A/h.mkv.save", to: "A/h.mkv", key: "9"}
	folder := op{kind: "rename", disk: "t2", from: "A", to: "C", folder: true}
	for name, c := range map[string]struct {
		ops     []op
		deleted bool
		wait    bool
	}{
		"saved twice":                              {[]op{away, again}, false, true},
		"saved, deleted, saved":                    {[]op{away, unlink, put}, false, true},
		"its folder renamed away":                  {[]op{folder, again}, false, true},
		"saved twice, no rename of the view":       {[]op{again}, false, false},
		"saved over it, then renamed away":         {[]op{again, away}, false, true},
		"brought back, then saved over":            {[]op{away, {kind: "rename", disk: "t2", from: "A/g", to: "A/h.mkv", key: "1"}, again}, false, false},
		"brought back by a replacement":            {[]op{away, {kind: "replace", disk: "t2", from: "A/g", to: "A/h.mkv", key: "1", presented: 0}, again}, false, false},
		"presented there since":                    {[]op{away, {kind: "replace", disk: "t3", from: "A/x", to: "A/h.mkv", key: "5", presented: 1}, again}, false, false},
		"another one brought there":                {[]op{away, {kind: "rename", disk: "t2", from: "A/x", to: "A/h.mkv", key: "7"}, again}, false, true},
		"its inode on another disk brought there":  {[]op{away, {kind: "rename", disk: "t3", from: "A/x", to: "A/h.mkv", key: "1"}, again}, false, true},
		"brought elsewhere":                        {[]op{away, {kind: "rename", disk: "t2", from: "A/g", to: "A/i", key: "1"}, again}, false, true},
		"brought back before it was renamed away":  {[]op{{kind: "rename", disk: "t2", from: "A/g", to: "A/h.mkv", key: "1"}, away, again}, false, true},
		"to bring back, only planned":              {[]op{away, {kind: "rename", disk: "t2", from: "A/g", to: "A/h.mkv", key: "1", state: "planned"}, again}, false, true},
		"brought back, taken in":                   {[]op{away, {kind: "rename", disk: "t2", from: "A/g", to: "A/h.mkv", key: "1", taken: true}, again}, false, true},
		"linked back":                              {[]op{away, {kind: "link", disk: "t2", from: "A/g", to: "A/h.mkv", key: "1"}, again}, false, true},
		"its folder brought back":                  {[]op{folder, {kind: "rename", disk: "t2", from: "C", to: "A", folder: true}, again}, false, false},
		"a folder whose name begins its own":       {[]op{folder, {kind: "rename", disk: "t2", from: "C", to: "A/h", folder: true}, again}, false, true},
		"its rename taken in":                      {[]op{{kind: "rename", disk: "t2", from: "A/h.mkv", to: "A/g", key: "1", taken: true}, again}, false, false},
		"its deletion decided, the view elsewhere": {[]op{away}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newPool(t)
			ctx := t.Context()
			if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0), oneDisk("t2", "u2", 1), oneDisk("t3", "u3", 2)}); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteWalk(ctx, db, "t2", 1, &Walk{Copies: []NewCopy{
				{Path: "A/h.mkv", Size: 4, FileKey: "1", Nlink: 1, Mode: 0o644}, {Path: "A/x", Size: 5, FileKey: "7", Nlink: 1, Mode: 0o644}}}); err != nil {
				t.Fatal(err)
			}
			if c.deleted {
				exec(t, db, "INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES ('trash', 1, 't2', 't2', 'queued', 'deleted')")
			}
			for i, o := range c.ops {
				var key, opID, taken, to any
				if !o.folder {
					key = o.key
				}
				if o.to != "" {
					to = []byte(o.to)
				}
				if o.kind == "replace" || o.kind == "unlink" {
					opID = int64(i + 100)
					exec(t, db, `INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (?, ?, 'trash', ?, '3', 5, 'done')`, opID, o.disk, []byte("A/h.mkv"))
				}
				if o.taken {
					taken = int64(9)
				}
				state := o.state
				if state == "" {
					state = "done"
				}
				exec(t, db, `INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, taken_ns, presented_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					o.kind, o.disk, []byte(o.from), to, o.folder, key, opID, state, int64(i+2), taken, o.presented)
			}
			written, err := WriteWalk(ctx, db, "t1", 10, &Walk{Copies: []NewCopy{{Path: "A/h.mkv", Size: 7, FileKey: "9", Nlink: 1, Mode: 0o644}}})
			if err != nil {
				t.Fatal(err)
			}
			held := countOf(t, db, "SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('A/h.mkv' AS BLOB) AND c.disk_id = 't1'")
			if c.wait != slices.Equal(written.NoRow, []string{"A/h.mkv"}) || c.wait != (held == 0) {
				t.Errorf("no row %q, %d copies on t1: want it to wait %v", written.NoRow, held, c.wait)
			}
		})
	}
}
