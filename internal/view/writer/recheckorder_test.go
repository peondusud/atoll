package writer

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A recheck while the view runs passes over a row of a disk not back yet, and resolves the rows after it of a disk
// that is: one planned operation left as it is stops none of the others (reprise; specs.md §21.2).
func TestARecheckResolvesTheRowsAfterOneItPassesOver(t *testing.T) {
	b := newBench(t, "ext4")
	if err := os.MkdirAll(filepath.Join(b.mount["t2"], "media", "Shows"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, disk := range []string{"t1", "t2"} {
		v := &catalog.ViewOp{Kind: catalog.ViewMkdir, Disk: disk, Path: "Shows", Folder: true, AtNS: 1}
		if err := catalog.BeginViewOp(t.Context(), b.w.db, v); err != nil {
			t.Fatal(err)
		}
	}
	onlyT2 := func(disk string) (int64, bool) { return 1 << 62, disk == "t2" }
	if err := b.w.Recheck(t.Context(), onlyT2); err != nil {
		t.Fatal(err)
	}
	if got := b.viewStates("mkdir"); !slices.Equal(got, []string{"planned", "done"}) {
		t.Errorf("the folders made on t1 and t2: %v, want t1's left planned and t2's done", got)
	}
}

// A reprise that cannot resolve a row, its disk failing as it looks, leaves it planned and resolves the rows after it
// (reprise; specs.md §21.2).
func TestARepriseResolvesTheRowsAfterOneItCannotResolve(t *testing.T) {
	b := newBench(t, "ext4")
	if err := os.MkdirAll(filepath.Join(b.mount["t2"], "media", "Shows"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, disk := range []string{"t1", "t2"} {
		v := &catalog.ViewOp{Kind: catalog.ViewMkdir, Disk: disk, Path: "Shows", Folder: true, AtNS: 1}
		if err := catalog.BeginViewOp(t.Context(), b.w.db, v); err != nil {
			t.Fatal(err)
		}
	}
	b.machine.setFail(b.mount["t1"], func(call, name string) error {
		if call == "stat" && name == "Shows" {
			return syscall.EIO
		}
		return nil
	})
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := b.viewStates("mkdir"); !slices.Equal(got, []string{"planned", "done"}) {
		t.Errorf("the folders made on t1 and t2: %v, want t1's left planned and t2's done", got)
	}
}

// A reprise resolves the rows after a move of a new file for room, whether it resolved the move or left it planned
// (reprise; specs.md §21.2).
func TestARepriseResolvesTheRowsAfterAMove(t *testing.T) {
	for _, tc := range []struct {
		name string
		// opState is the state of the operation the move runs: done, the move ends with it; planned, of a disk the view
		// holds no handle on, it stays.
		opState string
		move    string
	}{
		{"a move resolved", "done", "done"},
		{"a move left planned", "planned", "planned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			if err := os.MkdirAll(filepath.Join(b.mount["t2"], "media", "Shows"), 0o755); err != nil {
				t.Fatal(err)
			}
			b.exec(`INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (1, 't9', 'trash', CAST('Films/new.mkv' AS BLOB), '5', 1, ?)`, tc.opState)
			b.exec(`INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, op_id, state, at_ns, disk2_id) VALUES ('move', 't1', CAST('Films/new.mkv' AS BLOB), NULL, 0, '5', 1, 'planned', 1, 't9')`)
			v := &catalog.ViewOp{Kind: catalog.ViewMkdir, Disk: "t2", Path: "Shows", Folder: true, AtNS: 1}
			if err := catalog.BeginViewOp(t.Context(), b.w.db, v); err != nil {
				t.Fatal(err)
			}
			if err := b.w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := b.viewStates("move"); !slices.Equal(got, []string{tc.move}) {
				t.Errorf("the move: %v, want %s", got, tc.move)
			}
			if got := b.viewStates("mkdir"); !slices.Equal(got, []string{"done"}) {
				t.Errorf("the folder made on t2 after the move: %v, want it done", got)
			}
		})
	}
}
