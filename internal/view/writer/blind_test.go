package writer

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// An operation of the view acts on no disk its checks found no handle on, though the view took one there between its
// checks and its act: it does there what it does on a disk it holds no handle on, and what that disk holds, which its
// checks never looked at, is never changed (specs.md §21.2; the review of 2026-12-09 of scrutineer's fixes). Before, it
// acted there on anything. t2 holds at Films a folder of the account that runs the tests, 0700, which another may not
// change; t2's handle is dropped before the operation, and given back at the at-th call of fsx on t1 that names Films,
// the operation's act there, the check's look first.
func TestWriterActsOnNoDiskItsCheckFoundNoHandleOn(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   int
		do   func(b *bench) error
	}{
		{"a mode", 2, func(b *bench) error {
			_, err := b.w.Setattr(b.t.Context(), "Films", b.lookup("Films"), &ops.UserAttrs{Mode: ptr(uint32(0o777))}, Asked{Caller: another})
			return err
		}},
		{"an extended attribute", 2, func(b *bench) error {
			return b.w.SetXattr(b.t.Context(), "Films", b.lookup("Films"), "user.a", []byte("1"), 0, another)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.theirs()
			media := filepath.Join(b.mount["t2"], "media")
			planted := filepath.Join(media, "Films")
			if err := os.Rename(planted, filepath.Join(media, "Films.old")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(planted, 0o700); err != nil {
				t.Fatal(err)
			}
			h, err := ops.Open(b.machine, &b.w.config.Disks[1], 0)
			if err != nil {
				t.Fatal(err)
			}
			b.w.handles.Drop("t2")
			calls := b.swapAt("t1", "", "Films", tc.at, func() { b.w.handles.Set("t2", h) })
			err = tc.do(b)
			if !b.w.handles.Has("t2") {
				t.Fatalf("t2's handle never given back: %v, at the calls %v", err, calls())
			}
			info, err := os.Lstat(planted)
			if err != nil || info.Mode().Perm() != 0o700 {
				t.Errorf("the folder on t2: %v, %v, at the calls %v", info.Mode(), err, calls())
			}
			if size, err := syscall.Getxattr(planted, "user.a", nil); err == nil || size > 0 {
				t.Errorf("the folder on t2 has user.a: %d, %v", size, err)
			}
		})
	}
}
