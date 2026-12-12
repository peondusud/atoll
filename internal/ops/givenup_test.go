package ops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// What Atoll's own view sent to the trash in an operation it gave up goes back (specs.md §17.2, §21.2, §25; the
// maintainer's remedy (a) of 2026-12-10): atoll disk remove took out the failed disk the view's operation needed, here
// the disk of a replacement's rename, so the copy the replacement sent to the trash of another disk, t1, is a
// command's or the daemon's to resolve, and its reprise puts it at its path again, the name presented with what it
// held.

// givenUpTrash journals a replacement through the view whose rename is on a failed disk, t0, and whose copy, Films/a,
// goes to the trash of t1; runs that move, killed right before a call of a kind once one of another went through, or
// whole for an empty kind; then takes t0 out, which gives the replacement up. It gives the move to the trash.
func (p *pool) givenUpTrash(after, call string) *Op {
	p.t.Helper()
	ctx := p.t.Context()
	if _, err := p.db.ExecContext(ctx, `INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state)
		VALUES ('t0', 'gone', 'ext4', '/gone', 'media', 'Atoll', 'data', 9, '[]', 'failed')`); err != nil {
		p.t.Fatal(err)
	}
	row := p.copyRow("Films/a")
	v := &catalog.ViewOp{Kind: catalog.ViewReplace, Disk: "t0", Path: "Films/new", Path2: "Films/a", FileKey: "5", AtNS: repriseNow}
	op, err := catalog.BeginViewTrash(ctx, p.db, v, &catalog.TrashStart{Disk: "t1", Path: "Films/a", FileKey: row.FileKey.String, Size: row.Size,
		Reason: "overwritten", NowNS: repriseNow, ExpiresNS: AddRetention(repriseNow, retention)})
	if err != nil {
		p.t.Fatal(err)
	}
	fail := (&killer{}).fail
	if call != "" {
		fail = (&killedBefore{after: after, call: call}).fail
	}
	_, _ = p.disk(fail).ToTrash(op, row)
	if planned, err := catalog.PlannedOps(ctx, p.db); err != nil || len(planned) != 0 {
		p.t.Fatalf("before the removal, the move is the view's: %+v, %v", planned, err)
	}
	if n, err := catalog.DropPlannedOn(ctx, p.db, "t0", repriseNow); err != nil || n != 1 {
		p.t.Fatalf("given up: %d, %v", n, err)
	}
	return op
}

func TestACopyTheViewGaveUpGoesBackFromTheTrash(t *testing.T) {
	const trashed = "Atoll/trash/2026-01-01/1/Films/a"
	film := func(mount string) {
		put(t, mount, "media/Films/a", "film")
		put(t, mount, "media/Films/other", "x")
	}
	back := func(p *pool) bool {
		return holding(p.mount, "media/Films/a", "film") && absent(p.mount, "Atoll/trash/2026-01-01")
	}
	const undoneEvents = "SELECT count(*) FROM events WHERE kind = 'op-undone'"

	t.Run("moved whole: it goes back, with its event", func(t *testing.T) {
		p := newPool(t, film)
		op := p.givenUpTrash("", "")
		if !holding(p.mount, trashed, "film") || !absent(p.mount, "media/Films/a") {
			t.Fatal("the move did not go through")
		}
		key := keyAt(t, p.mount, trashed)
		out, err := p.recover()
		if err != nil || out.Finished || len(out.Trashed) != 0 || p.opState(op.ID) != "undone" || !back(p) {
			t.Errorf("%v, %+v, the operation %s, back %v", err, out, p.opState(op.ID), back(p))
		}
		if got := keyAt(t, p.mount, "media/Films/a"); got != key {
			t.Errorf("the file at the path is inode %s, the copy was %s", got, key)
		}
		if n := p.count("SELECT count(*) FROM trash"); n != 0 {
			t.Errorf("%d rows of the trash left", n)
		}
		if n := p.count(undoneEvents); n != 1 {
			t.Errorf("%d op-undone events, want 1", n)
		}
		if n := p.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = 'Films/a' AND c.disk_id = 't1' AND c.state = 'ok'"); n != 1 {
			t.Errorf("the copy's row: %d, want it as it was", n)
		}
		// Nothing is left for a second reprise.
		if planned, err := catalog.PlannedOps(t.Context(), p.db); err != nil || len(planned) != 0 {
			t.Errorf("left planned: %+v, %v", planned, err)
		}
	})
	t.Run("stopped before the move: nothing happened", func(t *testing.T) {
		p := newPool(t, film)
		op := p.givenUpTrash("mkdir", "rename")
		out, err := p.recover()
		if err != nil || out.Finished || p.opState(op.ID) != "undone" || !back(p) || p.count("SELECT count(*) FROM trash") != 0 || p.count(undoneEvents) != 0 {
			t.Errorf("%v, %+v, the operation %s, back %v, %d events", err, out, p.opState(op.ID), back(p), p.count(undoneEvents))
		}
	})
	t.Run("both names: the one in the trash goes", func(t *testing.T) {
		p := newPool(t, film)
		op := p.givenUpTrash("mkdir", "rename")
		// As a move by link then unlink leaves it, stopped between the two.
		if err := os.MkdirAll(filepath.Join(p.mount, filepath.FromSlash(filepath.Dir(trashed))), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(filepath.Join(p.mount, "media", "Films", "a"), filepath.Join(p.mount, filepath.FromSlash(trashed))); err != nil {
			t.Fatal(err)
		}
		out, err := p.recover()
		if err != nil || out.Finished || p.opState(op.ID) != "undone" || !back(p) || p.count("SELECT count(*) FROM trash") != 0 || p.count(undoneEvents) != 0 {
			t.Errorf("%v, %+v, the operation %s, back %v, %d events", err, out, p.opState(op.ID), back(p), p.count(undoneEvents))
		}
	})
	t.Run("its name taken by another file: the entry stays", func(t *testing.T) {
		p := newPool(t, film)
		op := p.givenUpTrash("", "")
		put(t, p.mount, "media/Films/a", "another")
		out, err := p.recover()
		if err != nil || !out.Finished || p.opState(op.ID) != "done" || !holding(p.mount, trashed, "film") || !holding(p.mount, "media/Films/a", "another") {
			t.Errorf("%v, %+v, the operation %s", err, out, p.opState(op.ID))
		}
		if n := p.count("SELECT count(*) FROM trash"); n != 1 {
			t.Errorf("%d rows of the trash, want the entry's", n)
		}
	})
	// A move of Atoll's own, which no view gave up, finishes as the table says.
	t.Run("a move of Atoll's own finishes", func(t *testing.T) {
		p := newPool(t, film)
		op, _ := p.movedToTrash("", "")
		out, err := p.recover()
		if err != nil || !out.Finished || p.opState(op.ID) != "done" || !holding(p.mount, trashed, "film") || !absent(p.mount, "media/Films/a") {
			t.Errorf("%v, %+v, the operation %s", err, out, p.opState(op.ID))
		}
	})
}

// The way back fails, or stops: the operation stays planned, given up, the copy at one of its two names, and the next
// reprise puts it back.
func TestTheWayBackOfACopyTheViewGaveUpWithFaults(t *testing.T) {
	const trashed = "Atoll/trash/2026-01-01/1/Films/a"
	film := func(mount string) { put(t, mount, "media/Films/a", "film") }
	somewhere := func(p *pool) bool {
		return holding(p.mount, trashed, "film") != holding(p.mount, "media/Films/a", "film")
	}
	for _, tc := range []struct {
		name string
		fail func() func(call, name string) error
		// killed says that the reprise stops as kill -9 would, where the other fault is the disk's, EIO.
		killed bool
	}{
		{"killed before the rename back", func() func(string, string) error { return (&killedBefore{after: "stat", call: "rename"}).fail }, true},
		{"killed before a sync", func() func(string, string) error { return (&killedBefore{after: "rename", call: "sync"}).fail }, true},
		{"the rename back refused", func() func(string, string) error { return (&refusing{call: "rename"}).fail }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPool(t, film)
			op := p.givenUpTrash("", "")
			planned, err := catalog.PlannedOps(t.Context(), p.db)
			if err != nil || len(planned) != 1 || !planned[0].GivenUp {
				t.Fatalf("planned: %+v, %v", planned, err)
			}
			_, err = p.disk(tc.fail()).Recover(t.Context(), p.db, planned, repriseNow, retention)
			if err == nil || tc.killed != errors.Is(err, errKilled) {
				t.Fatalf("the reprise: %v, want it to fail", err)
			}
			if p.opState(op.ID) != "planned" || !somewhere(p) {
				t.Fatalf("after the fault: the operation %s, the copy at one name %v", p.opState(op.ID), somewhere(p))
			}
			if _, err := p.recover(); err != nil || p.opState(op.ID) != "undone" || !holding(p.mount, "media/Films/a", "film") || !absent(p.mount, trashed) {
				t.Errorf("the next reprise: %v, the operation %s", err, p.opState(op.ID))
			}
		})
	}
}
