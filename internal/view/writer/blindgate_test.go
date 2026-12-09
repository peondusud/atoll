package writer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// A folder's rename through the view starts only where its checks found a handle on every disk that holds it: one they
// found none on, though the view took one there before the gate, holds the rename back as a disk away, ErrHolderAway,
// and nothing is renamed on any disk (specs.md §21.2, the gate; the second review of 2026-12-09 of the day's fixes, its
// items 1 and 2). Before, the gate read the handles alone: the rename went on the other disks, and left that one to a
// pass, which no check had looked at. The look for a colliding name on an NTFS holder, before the checks of access,
// counts as one of them. back is the disk whose handle is dropped before the rename, and given back at the first call
// of fsx on the disk at that names Films, a check's look: on t2 once t1 is checked, on t1 before t2 is.
func TestTheGateHoldsBackARenameWhereACheckFoundNoHandle(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fs       string
		back, at string
		setup    func(b *bench)
	}{
		{"its access checked with no handle", "ext4", "t1", "t2", func(*bench) {}},
		{"its names looked at with no handle", "ntfs", "t2", "t1", func(b *bench) {
			// On t2, NTFS, a folder made there directly whose name collides with the new one: the look the rename
			// skipped refuses it there.
			if err := os.Mkdir(filepath.Join(b.mount["t2"], "media", "MOVIES"), 0o755); err != nil {
				b.t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, tc.fs)
			tc.setup(b)
			h, err := ops.Open(b.machine, b.w.disk(tc.back), 0)
			if err != nil {
				t.Fatal(err)
			}
			b.w.handles.Drop(tc.back)
			calls := b.swapAt(tc.at, "", "Films", 1, func() { b.w.handles.Set(tc.back, h) })
			err = b.w.Rename(t.Context(), "Films", "Movies", false, root)
			if !b.w.handles.Has(tc.back) {
				t.Fatalf("%s's handle never given back: %v, at the calls %v", tc.back, err, calls())
			}
			if !errors.Is(err, ErrHolderAway) {
				t.Errorf("the rename answers %v, want ErrHolderAway, at the calls %v", err, calls())
			}
			b.nothingRenamed()
		})
	}
}
