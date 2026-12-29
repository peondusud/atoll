package writer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

func roomBench(t *testing.T) *bench {
	t.Helper()
	b := newBenchEdited(t, "ext4", "", 500, 400, nil)
	for _, id := range []string{"t1", "t2"} {
		mustWrite(t, filepath.Join(b.mount[id], "media", "Films", "b.mkv"), "b on "+id)
	}
	b.exec(`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
		VALUES (2, CAST('Films/b.mkv' AS BLOB), 7, 9, 1, 'deferred', 'ok', 0, 0)`)
	b.exec(`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink)
		VALUES (2, 't1', 7, 9, 'atoll', 0, 200, 'ok', 420, 0, 0, 1), (2, 't2', 7, 9, 'user', 0, 100, 'ok', 420, 0, 0, 1)`)
	b.create("Films/new.mkv", "new")
	if err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	b.exec("UPDATE copies SET file_key = ?, btime_ns = NULL WHERE disk_id = 't1' AND file_id = 1", b.keyOn("t1", "Films/a.mkv"))
	b.known("t1", "Films/b.mkv", 2)
	b.exec("UPDATE view_ops SET at_ns = 1 + (SELECT max(ctime_ns) FROM copies)")
	b.create("Films/a.mkv", "made again")
	if a, n := b.lookup("Films/a.mkv").Disk, b.lookup("Films/new.mkv").Disk; a != "t2" || n != "t1" {
		t.Fatalf("a.mkv is presented from %s, new.mkv from %s", a, n)
	}
	return b
}

func (b *bench) known(disk, path string, file int64) {
	b.t.Helper()
	st, err := os.Stat(filepath.Join(b.mount[disk], "media", filepath.FromSlash(path)))
	if err != nil {
		b.t.Fatal(err)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		b.t.Fatal("no change time")
	}
	b.exec("UPDATE copies SET file_key = ?, btime_ns = NULL, size = ?, mtime_ns = ?, ctime_ns = ? WHERE disk_id = ? AND file_id = ?",
		b.keyOn(disk, path), st.Size(), st.ModTime().UnixNano(), sys.Ctim.Nano(), disk, file)
}

func (b *bench) trashOps() []string {
	b.t.Helper()
	rows, err := b.w.db.QueryContext(b.t.Context(), `SELECT o.disk_id || ':' || CAST(o.path AS TEXT) || ':' || o.state || ':' || COALESCE((SELECT t.reason FROM trash t WHERE t.op_id = o.id), 'none')
		FROM ops o WHERE o.kind = 'trash' AND NOT EXISTS (SELECT 1 FROM view_ops v WHERE v.op_id = o.id) ORDER BY o.id`)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			b.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		b.t.Fatal(err)
	}
	return out
}

func TestACopyTheViewReplacedMakesRoomForALateCopy(t *testing.T) {
	const room = "t1:Films/b.mkv:done:overwritten"
	for _, tc := range []struct {
		name   string
		before func(b *bench)
		at     string
		trash  []string
		ops    []string
		rows   int
	}{
		{name: "it goes to the trash first", at: "from t1", trash: []string{"b on t1"}, ops: []string{room}},
		{name: "in conflict", at: "b on t1", trash: []string{"from t1"}, ops: []string{}, rows: 1,
			before: func(b *bench) { b.exec("UPDATE files SET state = 'conflict' WHERE id = 2") }},
		{name: "corrupt", at: "b on t1", trash: []string{"from t1"}, ops: []string{}, rows: 1,
			before: func(b *bench) { b.exec("UPDATE copies SET state = 'corrupt' WHERE disk_id = 't1' AND file_id = 2") }},
		{name: "edited since the last look", at: "edited", trash: []string{"from t1"}, ops: []string{"t1:Films/b.mkv:undone:none"}, rows: 1,
			before: func(b *bench) {
				mustWrite(b.t, filepath.Join(b.mount["t1"], "media", "Films", "b.mkv"), "edited")
			}},
		{name: "changed after the replacement", at: "b on t1", trash: []string{"from t1"}, ops: []string{}, rows: 1,
			before: func(b *bench) {
				b.exec("UPDATE copies SET ctime_ns = 1 + (SELECT max(at_ns) FROM view_ops) WHERE disk_id = 't1' AND file_id = 2")
			}},
		{name: "another file, put there since", at: "theirs", trash: []string{"from t1"}, ops: []string{}, rows: 1,
			before: func(b *bench) {
				path := filepath.Join(b.mount["t1"], "media", "Films", "b.mkv")
				mustWrite(b.t, path+".tmp", "theirs")
				if err := os.Rename(path+".tmp", path); err != nil {
					b.t.Fatal(err)
				}
			}},
		{name: "its trash refuses it", at: "b on t1", trash: []string{"from t1"}, ops: []string{"t1:Films/b.mkv:undone:none"}, rows: 1,
			before: func(b *bench) {
				b.machine.setFail(b.mount["t1"], func(call, name string) error {
					if call == "rename" && name == "b.mkv" {
						return syscall.EACCES
					}
					return nil
				})
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := roomBench(t)
			if tc.before != nil {
				tc.before(b)
			}
			if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err != nil {
				t.Fatal(err)
			}
			b.machine.setFail(b.mount["t1"], nil)
			if a, at := b.on("t1", "Films/a.mkv"), b.on("t1", "Films/b.mkv"); a != "new" || at != tc.at {
				t.Errorf("t1 holds %q at a.mkv and %q at b.mkv, want %q", a, at, tc.at)
			}
			if got := texts(b.trashed("t1")); !slices.Equal(got, tc.trash) {
				t.Errorf("the trash of t1: %q, want %q", got, tc.trash)
			}
			if got := b.trashOps(); !slices.Equal(got, tc.ops) {
				t.Errorf("Atoll's own moves to the trash: %q, want %q", got, tc.ops)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND file_id = 2"); got != tc.rows {
				t.Errorf("%d rows of b.mkv on t1, want %d", got, tc.rows)
			}
		})
	}
}

func TestACopyThatMakesRoomOnADiskLostStaysPlanned(t *testing.T) {
	b := roomBench(t)
	b.machine.setFail(b.mount["t1"], func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	})
	err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root)
	b.machine.setFail(b.mount["t1"], nil)
	if !errors.Is(err, ops.ErrDiskLost) {
		t.Errorf("the rename: %v, want the disk lost", err)
	}
	if got := b.trashOps(); !slices.Equal(got, []string{"t1:Films/b.mkv:planned:overwritten"}) {
		t.Errorf("Atoll's own moves to the trash: %q", got)
	}
	if got, _ := b.renameOps(); len(got) != 0 {
		t.Errorf("the renames: %v", got)
	}
	if b.on("t1", "Films/a.mkv") != "from t1" || b.on("t1", "Films/b.mkv") != "b on t1" || b.on("t1", "Films/new.mkv") != "new" || b.on("t2", "Films/a.mkv") != "made again" {
		t.Errorf("t1 holds a %q, b %q, new %q, t2 a %q", b.on("t1", "Films/a.mkv"), b.on("t1", "Films/b.mkv"), b.on("t1", "Films/new.mkv"), b.on("t2", "Films/a.mkv"))
	}
}

func TestARenameThatMakesRoomStoppedAtEachStepLosesNothing(t *testing.T) {
	all := func() []string {
		b := roomBench(t)
		b.machine.passed()
		if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err != nil {
			t.Fatal(err)
		}
		return b.machine.passed()
	}()
	if !slices.Contains(all, "trash-folders") {
		t.Fatalf("the crash points: %v", all)
	}
	for at, point := range all {
		t.Run(fmt.Sprintf("%d %s", at+1, point), func(t *testing.T) {
			b := roomBench(t)
			b.machine.passed()
			b.machine.mu.Lock()
			b.machine.crash = at + 1
			b.machine.mu.Unlock()
			stopped := func() (stopped bool) {
				defer func() {
					if r := recover(); r != nil {
						if _, ok := r.(crashed); !ok {
							panic(r) //nolint:forbidigo // not a stop the test asked for: as it came
						}
						stopped = true
					}
				}()
				_ = b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root)
				return false
			}()
			b.machine.mu.Lock()
			b.machine.crash = 0
			b.machine.mu.Unlock()
			if !stopped {
				t.Fatalf("no stop at %s", point)
			}
			if err := b.w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			held := map[string]int{}
			for _, id := range []string{"t1", "t2"} {
				for _, name := range []string{"Films/a.mkv", "Films/b.mkv", "Films/new.mkv"} {
					held[b.on(id, name)]++
				}
				for _, text := range b.trashed(id) {
					held[text]++
				}
			}
			for _, text := range []string{"from t1", "from t2", "b on t1", "b on t2", "new", "made again"} {
				if held[text] != 1 {
					t.Errorf("%q is held %d times: %v", text, held[text], held)
				}
			}
			if n := b.lookup("Films/b.mkv"); n == nil || n.Disk != "t2" {
				t.Errorf("b.mkv is presented as %+v", n)
			}
		})
	}
}
