package writer

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// stoppedRemoval removes Shows, held by t1 and t2, through the view, t2 dropping as the removal reaches it, once t1, its
// first holder, removed its folder there: the removal ends planned. It gives the time the removal was journaled.
func stoppedRemoval(t *testing.T, b *bench) int64 {
	t.Helper()
	ctx := t.Context()
	for _, disk := range []string{"t1", "t2"} {
		if err := os.Mkdir(filepath.Join(b.mount[disk], "media", "Shows"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := b.w.db.ExecContext(ctx, "INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, file_key) VALUES (?, ?, 'dir', 493, 5, 'user', ?)",
			[]byte("Shows"), disk, strconv.FormatUint(b.inode(disk, "Shows"), 10)); err != nil {
			t.Fatal(err)
		}
	}
	b.machine.setFail(b.mount["t2"], func(call, _ string) error {
		if call == "rmdir" {
			return syscall.EIO
		}
		return nil
	})
	_ = b.w.Rmdir(ctx, "Shows", root)
	b.machine.setFail(b.mount["t2"], nil)
	if _, err := os.Lstat(filepath.Join(b.mount["t1"], "media", "Shows")); !os.IsNotExist(err) {
		t.Fatalf("t1 still holds the folder: %v", err)
	}
	var state string
	var at int64
	if err := b.w.db.QueryRowContext(ctx, "SELECT state, at_ns FROM view_ops WHERE kind = 'rmdir'").Scan(&state, &at); err != nil {
		t.Fatal(err)
	}
	if state != catalog.OpPlanned {
		t.Fatalf("the removal stopped at t2 is %s, not planned", state)
	}
	return at
}

// Flaw 58 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-08, holder-back: a folder's
// removal that stopped at a holder other than its first, one that could not be relied on, stayed planned while the view
// ran, as its first holder never left and the view's check resolved only what was journaled on a disk it found back on
// a mount of its own: it waited for the view's next start, and no pass took in what the view did since. The check
// resolves it now once a holder other than its first is back so, confirmed, journaled before the check first found that
// mount: done, its folder gone from its first holder, the folder t2 keeps keyed for a pass to take away, and nothing
// removed by the check itself. Nothing is resolved while no holder is back, nor for a removal journaled on the mount
// the check first found that holder on, as the removal then stopped on that very mount.
func TestARemovalStoppedAtAHolderNotItsFirstIsResolvedOnceThatHolderIsBack(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ready func(at int64) Ready
		want  string
	}{
		{"no holder back", func(int64) Ready {
			return func(string) (int64, bool) { return 0, false }
		}, catalog.OpPlanned},
		{"t2 back, the removal journaled on that mount", func(at int64) Ready {
			return func(d string) (int64, bool) { return at, d == "t2" }
		}, catalog.OpPlanned},
		{"t2 back on a mount of its own, confirmed", func(at int64) Ready {
			return func(d string) (int64, bool) { return at + 1, d == "t2" }
		}, catalog.OpDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			ctx := t.Context()
			at := stoppedRemoval(t, b)
			if err := b.w.Recheck(ctx, tc.ready(at)); err != nil {
				t.Fatal(err)
			}
			var state string
			if err := b.w.db.QueryRowContext(ctx, "SELECT state FROM view_ops WHERE kind = 'rmdir'").Scan(&state); err != nil {
				t.Fatal(err)
			}
			if state != tc.want {
				t.Fatalf("the removal is %s once the view's check ran, want %s", state, tc.want)
			}
			if _, err := os.Lstat(filepath.Join(b.mount["t2"], "media", "Shows")); err != nil {
				t.Errorf("t2's folder went with the check: %v", err)
			}
			var key string
			if err := b.w.db.QueryRowContext(ctx, "SELECT COALESCE(folder_key, '') FROM view_holders WHERE disk_id = 't2'").Scan(&key); err != nil {
				t.Fatal(err)
			}
			if want := strconv.FormatUint(b.inode("t2", "Shows"), 10); key != want {
				t.Errorf("t2's folder keyed %q, want %s, for a pass to take it away", key, want)
			}
		})
	}
}
