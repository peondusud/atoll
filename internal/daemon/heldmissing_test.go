package daemon

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/names"
)

// failingReads is folderDisks whose disks answer the mount check, as a mount does from the cache once its device fails
// (specs.md §10), while the read of the head past the cache fails on those of failing.
type failingReads struct {
	*folderDisks
	mu      sync.Mutex
	failing map[string]bool
	reads   map[string]int
}

func (m *failingReads) fail(mount string, failing bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failing[mount] = failing
}

func (m *failingReads) read(mount string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reads[mount]
}

func (m *failingReads) ReadPastCache(fs names.Filesystem, entry *disks.MountEntry) disks.DeviceSeen {
	m.mu.Lock()
	failing := m.failing[entry.MountPoint]
	m.reads[entry.MountPoint]++
	m.mu.Unlock()
	if failing {
		return disks.DeviceSeen{Device: disks.DeviceUnreadable, Note: "EIO"}
	}
	return m.Device(fs, entry)
}

// A pass's confirmation finds missing a disk whose device fails every read, for a reason a USB reset gives, so that its
// remount is wanted. The mount check still answers for it, from the cache: the checks that follow hold it missing all
// the same, as it is found again only by a confirmation that passes, read at once. Its remount stays wanted, and no
// pass is called for a disk back, at each check while its reads fail (specs.md §10, §15.13; the maintainer,
// 2026-12-09).
func TestADiskHeldMissingIsFoundAgainOnlyByAConfirmation(t *testing.T) {
	c, folders := lightBench(t)
	m := &failingReads{folderDisks: folders, failing: map[string]bool{}, reads: map[string]int{}}
	l := branchLoop(t, c, m, &fakeMergerfs{})
	ctx := t.Context()
	t2 := c.Disks[1].Mount
	if err := os.WriteFile(filepath.Join(t2, "media", "a"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	if n := m.read(c.Disks[0].Mount); n != 0 && l.disks["t1"].state == disks.Missing {
		t.Fatalf("t1 is missing after %d reads", n)
	}
	m.fail(t2, true)
	// A copy the walk of t2 no longer finds, so that the pass confirms the disk before it takes the copy for gone.
	if err := os.Remove(filepath.Join(t2, "media", "a")); err != nil {
		t.Fatal(err)
	}
	l.check(ctx)
	st := l.disks["t2"]
	if st.state == disks.Missing {
		t.Fatal("the check alone found t2 missing: it answers from the cache")
	}
	l.pass(ctx, []string{BecauseRescan})
	if st.state != disks.Missing || !st.reset {
		t.Fatalf("after the pass, t2 is %s, reset %v", st.state, st.reset)
	}
	for i := range 3 {
		l.back = false
		before := m.read(t2)
		l.check(ctx)
		if st.state != disks.Missing || !remountWanted(&c.Disks[1], st) || l.back {
			t.Errorf("check %d took the disk for back: t2 is %s, the remount wanted %v, a pass called for a disk back %v", i+1, st.state,
				remountWanted(&c.Disks[1], st), l.back)
		}
		if got := m.read(t2) - before; got != 1 {
			t.Errorf("check %d read t2 past the cache %d times, want once", i+1, got)
		}
		l.pass(ctx, []string{BecauseRescan})
		if st.state != disks.Missing {
			t.Errorf("pass %d left t2 %s", i+1, st.state)
		}
	}
	// Its reads answer again: the next check's confirmation passes, the disk is back, and a pass is called for it.
	m.fail(t2, false)
	l.back = false
	l.check(ctx)
	if st.state != disks.Online || !l.back || remountWanted(&c.Disks[1], st) {
		t.Errorf("its reads answering again, t2 is %s, a pass called for a disk back %v, the remount wanted %v", st.state, l.back,
			remountWanted(&c.Disks[1], st))
	}
	// A disk not held missing is read by no check: the mount check alone, which wakes no disk.
	before := m.read(t2)
	l.check(ctx)
	if got := m.read(t2) - before; got != 0 {
		t.Errorf("a check of a disk it holds online read it past the cache %d times", got)
	}
}
