package readonly

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/view/writer"
)

// namesMachine is awayMachine, counting the times each disk's trash is opened to read what it names.
type namesMachine struct {
	*awayMachine
	mu     sync.Mutex
	opened map[string]int
	// unread is the folders, as "disk folder", that answer an I/O error when opened.
	unread map[string]bool
}

func (m *namesMachine) OpenRoot(mount, root string) (fsx.Dir, error) {
	key := filepath.Base(mount) + " " + root
	m.mu.Lock()
	if m.opened == nil {
		m.opened = map[string]int{}
	}
	m.opened[key]++
	unread := m.unread[key]
	m.mu.Unlock()
	if unread {
		return nil, syscall.EIO
	}
	return m.awayMachine.OpenRoot(mount, root)
}

// setUnread makes a folder of a disk answer an I/O error, or read again.
func (m *namesMachine) setUnread(key string, unread bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unread == nil {
		m.unread = map[string]bool{}
	}
	m.unread[key] = unread
}

// reads gives how many times the trash of a disk was opened.
func (m *namesMachine) reads(disk string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opened[disk+" Atoll/trash"]
}

// olderBench is a bench whose catalog gave seven operations and one file, with the check of a view that writes.
type olderBench struct {
	*runBench
	m       *namesMachine
	ch      *checker
	handles *writer.Handles
}

func newOlderBench(t *testing.T) *olderBench {
	t.Helper()
	b := newRunBench(t)
	m := &namesMachine{awayMachine: b.machine}
	b.o.Machine = m
	if err := catalog.StartOpsAfter(t.Context(), b.o.DB, 7); err != nil {
		t.Fatal(err)
	}
	roots := view.NewDiskRoots()
	t.Cleanup(roots.Close)
	handles := writer.NewHandles()
	t.Cleanup(handles.Close)
	return &olderBench{runBench: b, m: m, handles: handles, ch: &checker{o: b.o, roots: roots, handles: handles, readable: map[string]bool{}}}
}

// has says which disks the view may write to.
func (b *olderBench) has() string {
	return fmt.Sprintf("t1 %v, t2 %v", b.handles.Has("t1"), b.handles.Has("t2"))
}

// names makes, below the work folder of a disk, a folder at each path that ends with a slash and a file at any other.
func (b *olderBench) names(disk int, paths ...string) {
	b.t.Helper()
	for _, p := range paths {
		at := filepath.Join(b.config.Disks[disk].Mount, "Atoll", filepath.FromSlash(p))
		if strings.HasSuffix(p, "/") {
			if err := os.MkdirAll(at, 0o755); err != nil {
				b.t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			b.t.Fatal(err)
		}
		if err := os.WriteFile(at, nil, 0o644); err != nil {
			b.t.Fatal(err)
		}
	}
}

// A view that writes reads what each disk's trash and its links name before it opens that disk to write to it, as a
// command that writes does (specs.md §9, §21.2; the maintainer, 2026-12-10). An operation's id, or a file's, past
// those the catalog ever gave says that the catalog is older than what that disk holds, a backup put back: its next
// ids would be ones the disk already names. While such a disk is there the view may write to no disk, that one or
// another, as a run that finds it writes nothing more; it reads on. A name the catalog gave is no sign.
func TestTheViewWritesToNoDiskWhileOneTellsAnOlderCatalog(t *testing.T) {
	for _, tc := range []struct {
		name  string
		names []string
		want  string
	}{
		{"nothing named", nil, "t1 true, t2 true"},
		{"an operation past the last, on the first disk", []string{"first:trash/2026-12-10/8/Films/"}, "t1 false, t2 false"},
		{"the last operation the catalog gave", []string{"trash/2026-12-10/7/Films/"}, "t1 true, t2 true"},
		{"the chunks of the last operation", []string{"trash/2026-12-10/7.chunks/"}, "t1 true, t2 true"},
		{"the link of the only file", []string{"links/1"}, "t1 true, t2 true"},
		{"names that are not Atoll's", []string{"trash/2026-12-10/08/", "trash/2026-12-10/x9/", "links/02", "links/9x", "tmp/9.part"}, "t1 true, t2 true"},
		{"an operation past the last", []string{"trash/2026-12-10/8/Films/"}, "t1 false, t2 false"},
		{"the chunks of an operation past the last", []string{"trash/2026-12-09/3/", "trash/2026-12-10/8.chunks/"}, "t1 false, t2 false"},
		{"the link of a file past the last", []string{"links/1", "links/2"}, "t1 false, t2 false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newOlderBench(t)
			disk := "t2"
			for _, name := range tc.names {
				if on, found := strings.CutPrefix(name, "first:"); found {
					disk = "t1"
					b.names(0, on)
					continue
				}
				b.names(1, name)
			}
			b.ch.check(t.Context())
			if got := b.has(); got != tc.want {
				t.Errorf("the view may write to: %s, want %s\n%s", got, tc.want, b.said())
			}
			told := strings.Contains(b.said(), "the catalog is older than what a disk holds") && strings.Contains(b.said(), "disk="+disk)
			if want := tc.want == "t1 false, t2 false"; told != want {
				t.Errorf("the log says the catalog older: %v, want %v\n%s", told, want, b.said())
			}
			// It reads on, from either disk.
			if !b.ch.readable["t1"] || !b.ch.readable["t2"] {
				t.Errorf("the disks read: %v", b.ch.readable)
			}
		})
	}
}

// The names are read once for each mount of a disk, as its own marker is: the check of every 30 s lists no trash, and
// wakes no disk for it. A disk mounted again, or there again, is read again; one that tells an older catalog and is
// there no more holds no other disk back.
func TestTheViewReadsWhatADiskNamesOnceForEachMount(t *testing.T) {
	b := newOlderBench(t)
	t2 := b.config.Disks[1].Mount
	step := func(what, want string, reads int) {
		t.Helper()
		b.ch.check(t.Context())
		if got := b.has(); got != want || b.m.reads("t2") != reads || b.m.reads("t1") != 1 {
			t.Fatalf("%s: the view may write to: %s, want %s; the trash of t2 read %d times, want %d, of t1 %d times, want 1", what, got, want,
				b.m.reads("t2"), reads, b.m.reads("t1"))
		}
	}
	step("the first check", "t1 true, t2 true", 1)
	step("the second check", "t1 true, t2 true", 1)
	// What is made on a mount already read is not looked for: nothing but Atoll, with this catalog, writes there.
	b.names(1, "trash/2026-12-10/8/")
	step("a name made on the mount read", "t1 true, t2 true", 1)
	b.machine.remount(t2)
	step("the disk mounted again", "t1 false, t2 false", 2)
	step("the check after", "t1 false, t2 false", 2)
	if n := strings.Count(b.said(), "the catalog is older than what a disk holds"); n != 1 {
		t.Errorf("the log says the catalog older %d times, want once for the mount:\n%s", n, b.said())
	}
	// The disk away holds no other back, and is read again once there, on whatever mount.
	b.machine.setAway(t2, true)
	step("the disk away", "t1 true, t2 false", 2)
	b.machine.setAway(t2, false)
	step("the disk there again", "t1 false, t2 false", 3)
	if err := os.Rename(filepath.Join(t2, "Atoll", "trash", "2026-12-10", "8"), filepath.Join(t2, "Atoll", "trash", "2026-12-10", "7")); err != nil {
		t.Fatal(err)
	}
	step("the same mount, its names as they were read", "t1 false, t2 false", 3)
	b.machine.remount(t2)
	step("mounted again, naming nothing past the catalog", "t1 true, t2 true", 4)
}

// A disk whose names cannot be read says nothing of what it names: the view does not write to it, writes to the
// others, and asks again at each check. So with a catalog that cannot be read, which says nothing of what it gave.
func TestTheViewDoesNotWriteToADiskWhoseNamesItCannotRead(t *testing.T) {
	t.Run("the trash unread", func(t *testing.T) {
		b := newOlderBench(t)
		b.names(1, "trash/2026-12-10/7/")
		b.m.setUnread("t2 Atoll/trash", true)
		for i := 1; i <= 3; i++ {
			b.ch.check(t.Context())
			if got := b.has(); got != "t1 true, t2 false" || b.m.reads("t2") != i {
				t.Fatalf("check %d: the view may write to: %s; the trash of t2 read %d times", i, got, b.m.reads("t2"))
			}
		}
		if !strings.Contains(b.said(), "what a disk's trash and links name is not read now") || strings.Contains(b.said(), "the catalog is older") {
			t.Errorf("the log:\n%s", b.said())
		}
		// Once it can be read, it is written to.
		b.m.setUnread("t2 Atoll/trash", false)
		b.ch.check(t.Context())
		if got := b.has(); got != "t1 true, t2 true" {
			t.Errorf("once read: the view may write to: %s", got)
		}
	})
	// What was read on a mount is forgotten once the disk is found on another, a read that fails there included: a mount
	// the kernel then gives the first one's id is read, never taken for the first.
	t.Run("the trash unread on another mount, then a mount of the first id", func(t *testing.T) {
		b := newOlderBench(t)
		t2 := b.config.Disks[1].Mount
		b.ch.check(t.Context())
		b.machine.remount(t2)
		b.m.setUnread("t2 Atoll/trash", true)
		b.ch.check(t.Context())
		if got := b.has(); got != "t1 true, t2 false" {
			t.Fatalf("the trash unread: the view may write to: %s", got)
		}
		b.m.setUnread("t2 Atoll/trash", false)
		b.names(1, "trash/2026-12-10/8/")
		b.machine.mu.Lock()
		b.machine.mountID[t2] = 0
		b.machine.mu.Unlock()
		b.ch.check(t.Context())
		if got := b.has(); got != "t1 false, t2 false" || b.m.reads("t2") != 3 {
			t.Errorf("the view may write to: %s; the trash of t2 read %d times, want 3", got, b.m.reads("t2"))
		}
	})
	t.Run("the links unread", func(t *testing.T) {
		b := newOlderBench(t)
		b.names(1, "links/1")
		b.m.setUnread("t2 Atoll/links", true)
		b.ch.check(t.Context())
		if got := b.has(); got != "t1 true, t2 false" {
			t.Errorf("the view may write to: %s", got)
		}
	})
	// A file where the trash or the links should be is no folder of Atoll's: nothing is named there.
	t.Run("no trash and no links", func(t *testing.T) {
		b := newOlderBench(t)
		b.names(1, "trash", "links")
		b.ch.check(t.Context())
		if got := b.has(); got != "t1 true, t2 true" {
			t.Errorf("the view may write to: %s", got)
		}
	})
	t.Run("the catalog unread", func(t *testing.T) {
		b := newOlderBench(t)
		b.names(1, "trash/2026-12-10/8/")
		if err := b.db.Close(); err != nil {
			t.Fatal(err)
		}
		b.ch.check(t.Context())
		if got := b.has(); got != "t1 true, t2 false" {
			t.Errorf("the view may write to: %s", got)
		}
		if strings.Contains(b.said(), "the catalog is older") {
			t.Errorf("the log:\n%s", b.said())
		}
	})
}

// A disk the view does not open to write is not read for it: one failed, one whose root cannot be opened, and any
// disk of a view read only, which gives no operation an id.
func TestTheViewReadsNoNamesOfADiskItDoesNotWriteTo(t *testing.T) {
	t.Run("a failed disk", func(t *testing.T) {
		b := newOlderBench(t)
		b.names(1, "trash/2026-12-10/8/")
		b.config.Disks[1].State = "failed"
		b.ch.check(t.Context())
		if got := b.has(); got != "t1 true, t2 false" || b.m.reads("t2") != 0 || b.m.reads("t1") != 1 {
			t.Errorf("the view may write to: %s; the trash of t2 read %d times, of t1 %d times", got, b.m.reads("t2"), b.m.reads("t1"))
		}
	})
	t.Run("a disk whose root cannot be opened", func(t *testing.T) {
		b := newOlderBench(t)
		b.names(1, "trash/2026-12-10/8/")
		b.m.setUnread("t2 "+b.config.Disks[1].Root, true)
		b.ch.check(t.Context())
		if got := b.has(); got != "t1 true, t2 false" || b.m.reads("t2") != 0 || b.ch.readable["t2"] {
			t.Errorf("the view may write to: %s; the trash of t2 read %d times; t2 read: %v", got, b.m.reads("t2"), b.ch.readable["t2"])
		}
	})
	t.Run("a view read only", func(t *testing.T) {
		b := newOlderBench(t)
		b.names(1, "trash/2026-12-10/8/")
		b.ch.handles = nil
		b.ch.check(t.Context())
		if b.m.reads("t1") != 0 || b.m.reads("t2") != 0 || !b.ch.readable["t1"] || !b.ch.readable["t2"] {
			t.Errorf("the trash of t1 read %d times, of t2 %d times; the disks read: %v", b.m.reads("t1"), b.m.reads("t2"), b.ch.readable)
		}
		if strings.Contains(b.said(), "the catalog is older") {
			t.Errorf("the log:\n%s", b.said())
		}
	})
}

// Through the view that runs: with a disk that tells an older catalog there at its start, each write is refused as on
// a disk the view may not write to, which the FUSE layer answers EROFS, nothing is journaled, no operation is given an
// id, and the file is read on.
func TestTheViewThatRunsRefusesEachWriteWithAnOlderCatalog(t *testing.T) {
	b := newOlderBench(t)
	b.names(1, "trash/2026-12-10/8/")
	b.o.Writes = true
	ctx, stop := context.WithCancel(t.Context())
	ended := b.start(ctx)
	root := writer.Caller{Creds: &view.Credentials{Caps: ^view.Caps(0)}}
	if err := b.w.Unlink(ctx, "Films/a.mkv", root); !errors.Is(err, writer.ErrNoHandle) {
		t.Errorf("a deletion: %v, want ErrNoHandle", err)
	}
	if _, err := b.w.Mkdir(ctx, "Films/new", 0o755, root); !errors.Is(err, writer.ErrNoHandle) {
		t.Errorf("a folder made: %v, want ErrNoHandle", err)
	}
	if err := b.w.Rename(ctx, "Films/a.mkv", "Films/b.mkv", false, root); !errors.Is(err, writer.ErrNoHandle) {
		t.Errorf("a rename: %v, want ErrNoHandle", err)
	}
	if _, _, err := b.w.Create(ctx, "Films/n.mkv", 0o644, root); !errors.Is(err, writer.ErrNoHandle) {
		t.Errorf("a file made: %v, want ErrNoHandle", err)
	}
	var journaled, given int
	if err := b.o.DB.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM view_ops), (SELECT count(*) FROM ops)").Scan(&journaled, &given); err != nil || journaled != 0 || given != 0 {
		t.Errorf("%d operations of the view journaled, %d operations given an id, %v", journaled, given, err)
	}
	for _, id := range []string{"t1", "t2"} {
		if data, err := os.ReadFile(filepath.Join(b.top, id, "media", "Films", "a.mkv")); err != nil || string(data) != "from "+id {
			t.Errorf("%s holds %q at Films/a.mkv, %v", id, data, err)
		}
	}
	if n, err := b.tree.Lookup(ctx, "Films/a.mkv"); err != nil || n == nil {
		t.Errorf("the view presents nothing at Films/a.mkv, %v", err)
	}
	stop()
	if err := <-ended; err != nil {
		t.Errorf("the view ended with %v", err)
	}
}
