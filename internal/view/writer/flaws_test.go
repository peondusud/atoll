//go:build flaws

package writer

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// Flaw 58 (conformance/models/README.md), open, found by TLC in ViewNamesRmdirLive on 2026-12-08: a folder's removal
// that stops at a holder other than its first, one that cannot be relied on, stays planned while the view runs. Its
// first holder never left, and the view's check resolves only what was journaled on a disk it finds back on a mount of
// its own: the removal waits for the view's next start, and no pass takes it in meanwhile.
func TestFlaw58ARemovalStoppedAtAHolderNotItsFirstIsResolvedOnceThatHolderIsBack(t *testing.T) {
	b := newBench(t, "ext4")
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
	// t2 drops as the removal reaches it, once t1, its first holder, removed its folder.
	b.machine.setFail(b.mount["t2"], func(call, _ string) error {
		if call == "rmdir" {
			return syscall.EIO
		}
		return nil
	})
	_ = b.w.Rmdir(ctx, "Shows", root)
	b.machine.setFail(b.mount["t2"], nil)
	state := func() string {
		t.Helper()
		var s string
		if err := b.w.db.QueryRowContext(ctx, "SELECT state FROM view_ops WHERE kind = 'rmdir'").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if _, err := os.Lstat(filepath.Join(b.mount["t1"], "media", "Shows")); !os.IsNotExist(err) {
		t.Fatalf("t1 still holds the folder: %v", err)
	}
	if s := state(); s != catalog.OpPlanned {
		t.Fatalf("the removal stopped at t2 is %s, not planned", s)
	}
	// The view's check finds t2 back on a mount of its own, confirmed: what was journaled before may be resolved there.
	if err := b.w.Recheck(ctx, func(disk string) (int64, bool) { return math.MaxInt64, disk == "t2" }); err != nil {
		t.Fatal(err)
	}
	if s := state(); s == catalog.OpPlanned {
		t.Error("the removal stays planned once the holder it stopped at is back: only the view's next start resolves it")
	}
}
