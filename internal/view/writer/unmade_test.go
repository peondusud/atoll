package writer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// A replacement whose rename failed once its copy was in the trash is resolved at once only on its disk's own answer
// that the rename cannot be made, ErrGone or ErrPathTaken, and never while the copy waits in tmp/ or the disk is lost:
// any other failure leaves it planned, for the view's reprise (unmade; flaw 77 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-12, "undone and put back"; specs.md §21.2). Resolved, it is done when its file is at
// the new name after all, the caller answered nothing; else given up, the caller answered as the rename failed.
func TestAFailedReplacementIsResolvedOnlyOnItsDisksOwnAnswer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failed   error
		resolved bool
		// made: the file it moves is at the new name, by its inode.
		made bool
	}{
		{"an I/O error", syscall.EIO, false, false},
		{"its source gone", ops.ErrGone, true, false},
		{"its name taken", ops.ErrPathTaken, true, false},
		{"its source gone, the copy waiting in tmp/", errors.Join(ops.ErrGone, ops.ErrWaitsInTmp), false, false},
		{"its source gone, its disk lost", errors.Join(ops.ErrGone, ops.ErrDiskLost), false, false},
		{"its source gone, the rename made after all", ops.ErrGone, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.exec(`INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (1, 't2', 'trash', CAST('Films/b.mkv' AS BLOB), '', 1, 'done')`)
			// Films/x.mkv onto Films/b.mkv, or onto Films/a.mkv, there by the inode the row names, when it was made.
			to, key := "Films/b.mkv", "1"
			if tc.made {
				info, err := os.Stat(filepath.Join(b.mount["t2"], "media", "Films", "a.mkv"))
				if err != nil {
					t.Fatal(err)
				}
				to, key = "Films/a.mkv", fmt.Sprintf("%d", info.Sys().(*syscall.Stat_t).Ino)
			}
			b.exec(`INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns, file_key) VALUES ('replace', 't2', CAST('Films/x.mkv' AS BLOB), CAST(? AS BLOB), 0, 1, 'planned', 1, ?)`, to, key)
			open, err := catalog.OpenViewOps(t.Context(), b.w.db)
			if err != nil || len(open) != 1 {
				t.Fatalf("%v, %v", open, err)
			}
			var resolved bool
			var answer error
			if err := b.w.handles.Use("t2", func(d *ops.Disk) error {
				resolved, answer = b.w.unmade(t.Context(), d, &open[0], tc.failed)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if resolved != tc.resolved {
				t.Errorf("resolved %v, want %v", resolved, tc.resolved)
			}
			// Given up, the caller is answered as the rename failed; else nothing.
			if resolved && !tc.made && !errors.Is(answer, tc.failed) || (!resolved || tc.made) && answer != nil {
				t.Errorf("answered %v", answer)
			}
			if got := b.viewStates("replace"); tc.made && (len(got) != 1 || got[0] != "done") {
				t.Errorf("the replacement's row: %v, want it done", got)
			}
			if got := b.viewStates("replace"); !tc.resolved && (len(got) != 1 || got[0] != "planned") {
				t.Errorf("the replacement's row: %v, want it planned", got)
			}
		})
	}
}

// A replacement through tmp/, on a driver with no RENAME_NOREPLACE, resolved at once as made after all, settles tmp/
// first, as its reprise would: the file's old name there, which still holds it, goes, and nothing stays in tmp/
// (renameMade; specs.md §17.1, §21.2). Looking at the new name alone would leave it there for good.
func TestAFailedReplacementThroughTmpMadeAfterAllLeavesNothingInTmp(t *testing.T) {
	b := newBench(t, "ext4")
	at := filepath.Join(b.mount["t2"], "media", "Films", "a.mkv")
	info, err := os.Stat(at)
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("%d", info.Sys().(*syscall.Stat_t).Ino)
	b.exec(`INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (1, 't2', 'trash', CAST('Films/b.mkv' AS BLOB), '', 1, 'done')`)
	b.exec(`INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES (2, 't2', 'rename', CAST('Films/x.mkv' AS BLOB), CAST('Films/a.mkv' AS BLOB), ?, 1, 'planned')`, key)
	b.exec(`INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, op_id, rename_op_id, state, at_ns, file_key) VALUES ('replace', 't2', CAST('Films/x.mkv' AS BLOB), CAST('Films/a.mkv' AS BLOB), 0, 1, 2, 'planned', 1, ?)`, key)
	// The rename made, its old name still in tmp/ at its operation's name.
	tmp := filepath.Join(b.mount["t2"], "Atoll", "tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(at, filepath.Join(tmp, "2.part")); err != nil {
		t.Fatal(err)
	}
	open, err := catalog.OpenViewOps(t.Context(), b.w.db)
	if err != nil || len(open) != 1 || open[0].RenameOp != 2 {
		t.Fatalf("%+v, %v", open, err)
	}
	var resolved bool
	var answer error
	if err := b.w.handles.Use("t2", func(d *ops.Disk) error {
		resolved, answer = b.w.unmade(t.Context(), d, &open[0], ops.ErrGone)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !resolved || answer != nil {
		t.Errorf("resolved %v, answered %v", resolved, answer)
	}
	if got := b.viewStates("replace"); len(got) != 1 || got[0] != "done" {
		t.Errorf("the replacement's row: %v, want it done", got)
	}
	if got := b.inTmp("t2"); len(got) != 0 {
		t.Errorf("tmp/ of t2 holds %v", got)
	}
	if b.on("t2", "Films/a.mkv") == "absent" {
		t.Error("the new name holds nothing")
	}
}
