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
