package writer

import (
	"errors"
	"testing"
)

// Something new, when the view may write to no disk at all now, is refused as a write to a disk it may not write to,
// which the FUSE layer answers EROFS: so while a disk tells a catalog older than it (specs.md §9, §21.2; the
// maintainer, 2026-12-10). With a disk it may write to, and room on none it may, the answer is the one of a pool with
// no room, ENOSPC, as before. Nothing is journaled either way.
func TestSomethingNewWithNoDiskTheViewMayWriteTo(t *testing.T) {
	for _, tc := range []struct {
		name string
		drop []string
		full bool
		want error
	}{
		{"no disk it may write to", []string{"t1", "t2"}, false, ErrNoHandle},
		{"no disk it may write to, and no room", []string{"t1", "t2"}, true, ErrNoHandle},
		{"one disk it may write to, with no room", []string{"t2"}, true, ErrNoSpace},
		{"both, with no room", nil, true, ErrNoSpace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			for _, id := range tc.drop {
				b.w.handles.Drop(id)
			}
			if tc.full {
				b.machine.free[b.mount["t1"]], b.machine.free[b.mount["t2"]] = 0, 0
			}
			if _, _, err := b.w.Create(t.Context(), "Films/new.mkv", 0o644, root); !errors.Is(err, tc.want) {
				t.Errorf("a file made: %v, want %v", err, tc.want)
			}
			if _, err := b.w.Mkdir(t.Context(), "Series", 0o755, root); !errors.Is(err, tc.want) {
				t.Errorf("a folder made: %v, want %v", err, tc.want)
			}
			if n := b.count("SELECT count(*) FROM view_ops"); n != 0 {
				t.Errorf("%d operations journaled", n)
			}
			if b.on("t1", "Films/new.mkv") != "absent" || b.on("t2", "Films/new.mkv") != "absent" {
				t.Errorf("a file made on a disk")
			}
		})
	}
}

// A hard link is made on the disk of the copy the view presents, through its handle: with none on that disk now, it is
// refused as one across disks, EXDEV, and nothing is journaled nor made (Link; specs.md §21.2).
func TestALinkOnADiskWithNoHandleIsAcrossDisks(t *testing.T) {
	b := newBench(t, "ext4")
	n := b.lookup("Films/a.mkv")
	if n == nil {
		t.Fatal("not presented")
	}
	b.w.handles.Drop(n.Disk)
	if _, err := b.w.Link(t.Context(), "Films/a.mkv", "Films/b.mkv", root); !errors.Is(err, ErrCrossDisk) {
		t.Errorf("the link: %v, want %v", err, ErrCrossDisk)
	}
	if n := b.count("SELECT count(*) FROM view_ops"); n != 0 {
		t.Errorf("%d operations journaled", n)
	}
	if b.on("t1", "Films/b.mkv") != "absent" || b.on("t2", "Films/b.mkv") != "absent" {
		t.Error("a link made on a disk")
	}
}
