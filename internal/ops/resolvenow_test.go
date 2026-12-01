package ops

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A move that failed is resolved at once, as a reprise would resolve it, by what its names hold (specs.md §17.2): a
// move to the trash that went through finishes, one that did not is undone, and the folders it made in the trash go.

// movedToTrash journals the move of a copy to the trash and runs it, killed right before a call of a kind once one of
// another went through, or not at all for an empty kind; it gives the operation and the row the move compared the copy
// with.
func (p *pool) movedToTrash(after, call string) (*Op, *catalog.KnownCopy) {
	p.t.Helper()
	row := p.copyRow("Films/a")
	op := p.beginTrash("Films/a", row)
	fail := (&killer{}).fail
	if call != "" {
		fail = (&killedBefore{after: after, call: call}).fail
	}
	_, _ = p.disk(fail).ToTrash(op, row)
	return op, row
}

func TestAMoveToTheTrashIsResolvedAtOnce(t *testing.T) {
	const trashed = "Atoll/trash/2026-01-01/1/Films/a"
	film := func(mount string) {
		put(t, mount, "media/Films/a", "film")
		put(t, mount, "media/Films/other", "x")
	}
	for _, tc := range []struct {
		name string
		// after and call say where the move stopped: right before the first call of a kind once one of another went.
		after, call string
		moved       bool
	}{
		{"stopped before the move", "mkdir", "rename", false},
		{"stopped once moved", "rename", "syncentry", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := func(p *pool) bool {
				if tc.moved {
					return holding(p.mount, trashed, "film") && absent(p.mount, "media/Films/a")
				}
				return holding(p.mount, "media/Films/a", "film") && absent(p.mount, "Atoll/trash/2026-01-01")
			}
			state := map[bool]string{true: "done", false: "undone"}[tc.moved]
			t.Run("ResolveNow", func(t *testing.T) {
				p := newPool(t, film)
				op, _ := p.movedToTrash(tc.after, tc.call)
				finished, err := p.disk(nil).ResolveNow(t.Context(), p.db, op, repriseNow, retention)
				if err != nil || finished != tc.moved || p.opState(op.ID) != state || !at(p) {
					t.Errorf("%v, finished %v, the operation %s", err, finished, p.opState(op.ID))
				}
			})
			// A copy whose row went meanwhile, or that the row at its place no longer speaks of, another inode there, has
			// its inode alone to go by, as one no pass recorded (specs.md §17.2).
			for _, row := range []struct{ name, query string }{
				{"its row gone", "DELETE FROM copies"},
				{"its row another file's", "UPDATE copies SET file_key = '999999999', size = size + 1"},
			} {
				t.Run("ResolveNow, "+row.name, func(t *testing.T) {
					p := newPool(t, film)
					op, _ := p.movedToTrash(tc.after, tc.call)
					if _, err := p.db.ExecContext(t.Context(), row.query); err != nil {
						t.Fatal(err)
					}
					finished, err := p.disk(nil).ResolveNow(t.Context(), p.db, op, repriseNow, retention)
					if err != nil || finished != tc.moved || p.opState(op.ID) != state || !at(p) {
						t.Errorf("%v, finished %v, the operation %s", err, finished, p.opState(op.ID))
					}
				})
			}
			// A copy no row records, as the view leaves one on a full disk (specs.md §21.2): what the move compared it
			// with goes in its place.
			t.Run("ResolveTrashNow", func(t *testing.T) {
				p := newPool(t, film)
				op, row := p.movedToTrash(tc.after, tc.call)
				if _, err := p.db.ExecContext(t.Context(), "DELETE FROM copies"); err != nil {
					t.Fatal(err)
				}
				finished, err := p.disk(nil).ResolveTrashNow(t.Context(), p.db, op, row, repriseNow, retention)
				if err != nil || finished != tc.moved || p.opState(op.ID) != state || !at(p) {
					t.Errorf("%v, finished %v, the operation %s", err, finished, p.opState(op.ID))
				}
			})
			// The view commits it itself: the operation stays planned, and the folders an undone one made go.
			t.Run("ResolveViewTrash", func(t *testing.T) {
				p := newPool(t, film)
				op, _ := p.movedToTrash(tc.after, tc.call)
				done, warn, err := p.disk(nil).ResolveViewTrash(t.Context(), p.db, op, nil)
				if err != nil || done != tc.moved || warn || p.opState(op.ID) != "planned" || !at(p) {
					t.Errorf("%v, done %v, warn %v, the operation %s", err, done, warn, p.opState(op.ID))
				}
			})
		})
	}
	// Only a move of a copy to the trash is resolved so: neither another operation, nor the move of a link of the guard,
	// and nothing is looked at for them.
	t.Run("another operation", func(t *testing.T) {
		p := newPool(t, film)
		row := p.copyRow("Films/a")
		rename := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "Films/a", Path2: "Films/b", FileKey: row.FileKey.String}
		link := &Op{ID: 8, Disk: "t1", Kind: catalog.OpTrash, Path: "Films/a", Path2: "2026-01-01/8/Films/a", Link: 42, FileKey: row.FileKey.String}
		looks := &refusing{call: "stat"}
		d := p.disk(looks.fail)
		for _, op := range []*Op{rename, link} {
			if finished, err := d.ResolveTrashNow(t.Context(), p.db, op, row, repriseNow, retention); err == nil || finished {
				t.Errorf("ResolveTrashNow, a %s, link %d: %v, finished %v", op.Kind, op.Link, err, finished)
			}
			if done, warn, err := d.ResolveViewTrash(t.Context(), p.db, op, row); err == nil || done || warn {
				t.Errorf("ResolveViewTrash, a %s, link %d: %v, done %v, warn %v", op.Kind, op.Link, err, done, warn)
			}
		}
		if looks.calls != 0 || !holding(p.mount, "media/Films/a", "film") {
			t.Errorf("%d looks", looks.calls)
		}
	})
}
