package view

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

type viewAct struct {
	kind, disk, from, to string
	folder               bool
	holders              []string
}

type copiesOnDisks struct {
	db   *sql.DB
	tree *Tree
	top  map[string]string
}

func (c *copiesOnDisks) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := c.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func (c *copiesOnDisks) inode(t *testing.T, disk, path string) string {
	t.Helper()
	dir, err := fsx.OpenDir(filepath.Join(c.top[disk], filepath.Dir(path)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	st, err := dir.Stat(filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	return strconv.FormatUint(st.Ino, 10)
}

func newCopiesOnDisks(t *testing.T, films, links []string) *copiesOnDisks {
	t.Helper()
	c := &copiesOnDisks{db: takenCatalog(t), top: map[string]string{"t1": t.TempDir(), "t2": t.TempDir()}}
	roots := NewDiskRoots()
	t.Cleanup(roots.Close)
	for _, at := range append(append([]string{}, films...), links...) {
		file := filepath.Join(c.top[at[:2]], at[3:])
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range films {
		if err := os.WriteFile(filepath.Join(c.top[at[:2]], at[3:]), []byte("film"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range links {
		if err := os.Symlink("nowhere", filepath.Join(c.top[at[:2]], at[3:])); err != nil {
			t.Fatal(err)
		}
	}
	for disk, top := range c.top {
		root, err := fsx.OpenDir(top)
		if err != nil {
			t.Fatal(err)
		}
		roots.Set(disk, root)
	}
	c.tree = NewTree(c.db, roots, Owner{}, 1)
	return c
}

func (c *copiesOnDisks) act(t *testing.T, i int, a *viewAct) {
	t.Helper()
	var op, to any
	if a.kind == "replace" {
		c.exec(t, "INSERT INTO ops(id, disk_id, kind, path, started_ns, state) VALUES (?, ?, 'rename', CAST(? AS BLOB), 1, 'done')", i, a.disk, a.from)
		op = i
	}
	if a.to != "" {
		to = []byte(a.to)
	}
	c.exec(t, `INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES (?, ?, ?, CAST(? AS BLOB), ?, ?, ?, 'done', 1)`,
		i, a.kind, a.disk, a.from, to, a.folder, op)
	for _, disk := range a.holders {
		c.exec(t, "INSERT INTO view_holders(view_op_id, disk_id) VALUES (?, ?)", i, disk)
	}
}

func TestTheNameACopyLeftBehindTakes(t *testing.T) {
	const a, b, c, d = "Films/a.mkv", "Films/b.mkv", "Films/c.mkv", "Films/d.mkv"
	rename := func(disk, from, to string) viewAct { return viewAct{kind: "rename", disk: disk, from: from, to: to} }
	folder := func(holders ...string) viewAct {
		return viewAct{kind: "rename", disk: "t1", from: "Films", to: "Movies", folder: true, holders: holders}
	}
	for _, tc := range []struct {
		name    string
		acts    []viewAct
		links   []string
		at      string
		unknown bool
		sent    string
		want    string
	}{
		{name: "no act of the view", at: a},
		{name: "renamed on another disk", acts: []viewAct{rename("t1", a, c)}, at: a, want: c},
		{name: "a file the catalog does not know", acts: []viewAct{rename("t1", a, c)}, at: a, unknown: true},
		{name: "renamed twice", acts: []viewAct{rename("t1", a, c), rename("t1", c, d)}, at: a, want: d},
		{name: "another file renamed", acts: []viewAct{rename("t1", b, c)}, at: a},
		{name: "its folder renamed, which its disk missed", acts: []viewAct{folder("t1")}, at: a, want: "Movies/a.mkv"},
		{name: "its folder renamed on its disk too", acts: []viewAct{folder("t1", "t2")}, at: a},
		{name: "another folder renamed, then the film", acts: []viewAct{{kind: "rename", disk: "t1", from: "Shows", to: "Series", folder: true}, rename("t1", a, c)}, at: a, want: c},
		{name: "renamed on its own disk", acts: []viewAct{rename("t2", a, c)}, at: a},
		{name: "renamed on its own disk, then on another", acts: []viewAct{rename("t2", a, c), rename("t1", c, d)}, at: c, want: d},
		{name: "renamed onto another file", acts: []viewAct{{kind: "replace", disk: "t1", from: a, to: b}}, at: a, want: b},
		{name: "renamed, then replaced", acts: []viewAct{rename("t1", a, c), {kind: "replace", disk: "t1", from: b, to: c}}, at: a},
		{name: "renamed, then saved anew", acts: []viewAct{rename("t1", a, c), {kind: "replace", disk: "t1", from: "Films/new.tmp", to: c}}, at: a},
		{name: "renamed, another file replaced", acts: []viewAct{rename("t1", a, c), {kind: "replace", disk: "t1", from: d, to: b}}, at: a, want: c},
		{name: "renamed, then deleted", acts: []viewAct{rename("t1", a, c), {kind: "unlink", disk: "t1", from: c}}, at: a},
		{name: "a link at its new name", acts: []viewAct{rename("t1", a, c)}, links: []string{"t1:" + c}, at: a},
		{name: "on its way to the name before", acts: []viewAct{rename("t1", a, c)}, at: d, sent: d, want: c},
		{name: "where nothing places it", acts: []viewAct{rename("t1", a, c)}, at: d},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newCopiesOnDisks(t, []string{"t2:" + tc.at}, tc.links)
			key := w.inode(t, "t2", tc.at)
			if tc.unknown {
				key = "none"
			}
			for i, path := range []string{a, b} {
				w.exec(t, `INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
					VALUES (?, CAST(? AS BLOB), 4, 9, 1, 'deferred', 'ok', 0, 0)`, i+1, path)
				for _, disk := range []string{"t1", "t2"} {
					inode := "row " + disk + path
					if disk == "t2" && path == a {
						inode = key
					}
					w.exec(t, `INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, mode, uid, gid, nlink, file_key)
						VALUES (?, ?, 4, 9, 'user', 0, 'ok', 420, 1, 2, 1, ?)`, i+1, disk, inode)
				}
			}
			if tc.sent != "" {
				w.exec(t, `INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state)
					VALUES (90, 't2', 'rename', CAST(? AS BLOB), CAST(? AS BLOB), ?, 1, 'planned')`, a, tc.sent, key)
			}
			for i := range tc.acts {
				w.act(t, i+1, &tc.acts[i])
			}
			if got, err := w.tree.NameOfCopy(t.Context(), "t2", tc.at); err != nil || got != tc.want {
				t.Errorf("the copy at %s takes %q, %v, want %q", tc.at, got, err, tc.want)
			}
		})
	}
}

func TestAFileSeenSinceARenameIsNotTheOneRenamed(t *testing.T) {
	const a, c = "Films/a.mkv", "Films/c.mkv"
	for _, tc := range []struct {
		name    string
		seen    int64
		renamed bool
		want    int64
	}{
		{"seen before the rename", 0, true, 1},
		{"seen as the rename was journaled", 1, true, 1},
		{"seen since the rename", 2, true, 0},
		{"seen since, at its own name", 2, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := a
			if tc.renamed {
				at = c
			}
			w := newCopiesOnDisks(t, []string{"t1:" + at}, nil)
			w.exec(t, `INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
				VALUES (1, CAST(? AS BLOB), 4, 9, 1, 'deferred', 'ok', ?, 0)`, a, tc.seen)
			w.exec(t, `INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, mode, uid, gid, nlink, file_key)
				VALUES (1, 't1', 4, 9, 'user', 0, 'ok', 420, 1, 2, 1, 'none')`)
			if tc.renamed {
				w.act(t, 1, &viewAct{kind: "rename", disk: "t1", from: a, to: c})
			}
			if got, err := w.tree.FileAt(t.Context(), at); err != nil || got != tc.want {
				t.Errorf("%s presents file %d, %v, want %d", at, got, err, tc.want)
			}
		})
	}
}
