package writer

import (
	"errors"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// A replacement whose rename failed once its copy was in the trash is resolved at once only on its disk's own answer
// that the rename cannot be made, ErrGone or ErrPathTaken, and never while the copy waits in tmp/ or the disk is lost:
// any other failure leaves it planned, for the view's reprise (unmade; flaw 77 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-12, "undone and put back"; specs.md §21.2).
func TestAFailedReplacementIsResolvedOnlyOnItsDisksOwnAnswer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failed   error
		resolved bool
	}{
		{"an I/O error", syscall.EIO, false},
		{"its source gone", ops.ErrGone, true},
		{"its name taken", ops.ErrPathTaken, true},
		{"its source gone, the copy waiting in tmp/", errors.Join(ops.ErrGone, ops.ErrWaitsInTmp), false},
		{"its source gone, its disk lost", errors.Join(ops.ErrGone, ops.ErrDiskLost), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.exec(`INSERT INTO ops(id, disk_id, kind, path, file_key, started_ns, state) VALUES (1, 't2', 'trash', CAST('Films/b.mkv' AS BLOB), '', 1, 'done')`)
			b.exec(`INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, op_id, state, at_ns) VALUES ('replace', 't2', CAST('Films/a.mkv' AS BLOB), CAST('Films/b.mkv' AS BLOB), 0, 1, 'planned', 1)`)
			open, err := catalog.OpenViewOps(t.Context(), b.w.db)
			if err != nil || len(open) != 1 {
				t.Fatalf("%v, %v", open, err)
			}
			var resolved bool
			if err := b.w.handles.Use("t2", func(d *ops.Disk) error {
				resolved, _ = b.w.unmade(t.Context(), d, &open[0], tc.failed)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if resolved != tc.resolved {
				t.Errorf("resolved %v, want %v", resolved, tc.resolved)
			}
			if got := b.viewStates("replace"); !tc.resolved && (len(got) != 1 || got[0] != "planned") {
				t.Errorf("the replacement's row: %v, want it planned", got)
			}
		})
	}
}
