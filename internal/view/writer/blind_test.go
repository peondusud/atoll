package writer

import (
	"errors"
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

// A folder's removal, and its rename past the gate, act on no disk the operation's checks found no handle on, though
// the view took one there between its checks and its acts: what that disk holds, which no check looked at, stays for a
// pass, which looks at it then (specs.md §21.2; the review of 2026-12-09 of scrutineer's fixes, its item 5, and the
// second review of that day's fixes, its item 3, which found these acts tested by nothing). Series, empty, is on t1
// and t2; t2's handle is dropped before the operation and given back at its act on t1, the second call of fsx on t1
// that names Series, the check's look first. The rename runs past the gate, which now holds it back (Ungated). A file's
// rename and attribute have no call of fsx between their check and their act, where a handle comes back only from
// another thread: no test here reaches them.
func TestWriterRemovesAndRenamesOnNoDiskItsCheckFoundNoHandleOn(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(b *bench) error
		left string // what t2 keeps, and t1 no longer holds
		made string // what t1 holds after it, "" for nothing
	}{
		{"removed", func(b *bench) error { return b.w.Rmdir(b.t.Context(), "Series", root) }, "Series", ""},
		{"renamed past the gate", func(b *bench) error {
			b.w.Ungated()
			return b.w.Rename(b.t.Context(), "Series", "Shows", false, root)
		}, "Series", "Shows"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			for _, disk := range []string{"t1", "t2"} {
				if err := os.Mkdir(filepath.Join(b.mount[disk], "media", "Series"), 0o755); err != nil {
					t.Fatal(err)
				}
				b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Series' AS BLOB), ?, 'dir', 493, 5, 'user')`, disk)
			}
			h, err := ops.Open(b.machine, b.w.disk("t2"), 0)
			if err != nil {
				t.Fatal(err)
			}
			b.w.handles.Drop("t2")
			calls := b.swapAt("t1", "", "Series", 2, func() { b.w.handles.Set("t2", h) })
			if err := tc.do(b); err != nil {
				t.Errorf("%v, at the calls %v", err, calls())
			}
			if !b.w.handles.Has("t2") {
				t.Fatalf("t2's handle never given back, at the calls %v", calls())
			}
			for disk, want := range map[string]map[string]bool{"t1": {tc.left: false}, "t2": {tc.left: true}} {
				if tc.made != "" {
					want[tc.made] = disk == "t1"
				}
				for name, there := range want {
					if _, err := os.Lstat(filepath.Join(b.mount[disk], "media", name)); (err == nil) != there {
						t.Errorf("%s on %s: %v, want it there: %v, at the calls %v", name, disk, err, there, calls())
					}
				}
			}
		})
	}
}

// A change the view makes nowhere for want of a handle answers EROFS, as a write to a disk the view may not write to,
// before anything is journaled or changed (the second review of 2026-12-09 of the day's fixes, its item 4): a file's
// attributes on its disk with no handle, or a folder's on holders that all have none, journaled a write and answered
// that it was not found; an extended attribute of a folder whose first holder, the one its answer is, has no handle
// was set on its other holders, and answered EROFS, the operation undone.
func TestWriterAnswersEROFSWhereItChangesNothingForWantOfAHandle(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dropped []string
		do      func(b *bench) error
	}{
		{"a file's mode", []string{"t2"}, func(b *bench) error {
			_, err := b.w.Setattr(b.t.Context(), "Films/a.mkv", b.lookup("Films/a.mkv"), &ops.UserAttrs{Mode: ptr(uint32(0o600))}, Asked{Caller: root})
			return err
		}},
		{"a folder's mode", []string{"t1", "t2"}, func(b *bench) error {
			_, err := b.w.Setattr(b.t.Context(), "Films", b.lookup("Films"), &ops.UserAttrs{Mode: ptr(uint32(0o700))}, Asked{Caller: root})
			return err
		}},
		{"a folder's extended attribute", []string{"t1"}, func(b *bench) error {
			return b.w.SetXattr(b.t.Context(), "Films", b.lookup("Films"), "user.a", []byte("1"), 0, root)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			if n := b.lookup("Films/a.mkv"); n == nil || n.Disk != "t2" {
				t.Fatalf("the original: %+v", n)
			}
			journaled := b.count("SELECT count(*) FROM view_ops")
			for _, disk := range tc.dropped {
				b.w.handles.Drop(disk)
			}
			if err := tc.do(b); !errors.Is(err, ErrNoHandle) {
				t.Errorf("%v, want ErrNoHandle", err)
			}
			if got := b.count("SELECT count(*) FROM view_ops"); got != journaled {
				t.Errorf("%d operations journaled, want %d", got, journaled)
			}
			for _, disk := range []string{"t1", "t2"} {
				if got := modeOn(t, b, disk, "Films/a.mkv"); got != 0o644 {
					t.Errorf("Films/a.mkv on %s: %v", disk, got)
				}
				if got := modeOn(t, b, disk, "Films"); got == 0o700 {
					t.Errorf("Films on %s: %v", disk, got)
				}
				if size, err := syscall.Getxattr(filepath.Join(b.mount[disk], "media", "Films"), "user.a", nil); err == nil || size > 0 {
					t.Errorf("Films on %s has user.a: %d, %v", disk, size, err)
				}
			}
		})
	}
}
