package watch

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// An overflow ends a watch folder by folder, by inotify or by fanotify, and so does a record that cannot be read,
// which is lost as an overflow's are: a folder made meanwhile has no mark, and nothing tells the watch of it, so what
// is written into it later would be heard by nothing while its disk counts as watched. The read gives what it read,
// the overflow among it, for the disk to be looked at whole, and then what ends the watch (specs.md §15.1; the
// maintainer, 2026-12-10). Before, the watch went on, and such a folder waited for the next whole walk.
func TestAnOverflowEndsAWatchFolderByFolder(t *testing.T) {
	t.Run("inotify", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "a"), 0o755); err != nil {
			t.Fatal(err)
		}
		s, sc := scriptedInotify(t, root)
		a := nodeAt(s.tree, "a")
		if a == nil {
			t.Fatal("the folder is not watched")
		}
		buf := make([]byte, 4096)
		sc.steps = []readStep{{data: events(inotifyEvent(a.key, unix.IN_CLOSE_WRITE, 0, "f"), inotifyEvent(0, unix.IN_Q_OVERFLOW, 0, ""))}}
		out, _, err := s.drain(buf)
		if want := []change{{path: "a/f", kind: KindWritten}, {kind: KindOverflow}}; !slices.Equal(out, want) {
			t.Errorf("an overflow: the read gave %+v, want %+v", out, want)
		}
		if !errors.Is(err, errOverflowed) {
			t.Errorf("an overflow: the read ended with %v, want the watch ended by its overflow", err)
		}
	})
	t.Run("inotify, a record cut short", func(t *testing.T) {
		s, sc := scriptedInotify(t, t.TempDir())
		sc.steps = []readStep{{data: inotifyEvent(s.tree.root.key, unix.IN_CREATE, 0, "g")[:20]}}
		out, _, err := s.drain(make([]byte, 4096))
		if want := []change{{kind: KindOverflow}}; !slices.Equal(out, want) {
			t.Errorf("the read gave %+v, want %+v", out, want)
		}
		if !errors.Is(err, errOverflowed) {
			t.Errorf("the read ended with %v, want the watch ended as by an overflow", err)
		}
	})
	t.Run("inotify, no overflow", func(t *testing.T) {
		s, sc := scriptedInotify(t, t.TempDir())
		sc.steps = []readStep{{data: inotifyEvent(s.tree.root.key, unix.IN_CLOSE_WRITE, 0, "f")}}
		out, _, err := s.drain(make([]byte, 4096))
		if want := []change{{path: "f", kind: KindWritten}}; !slices.Equal(out, want) || err != nil {
			t.Errorf("the read gave %+v and ended with %v, want %+v and a watch that goes on", out, err, want)
		}
	})
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"fanotify", fanEvent(fanQOverflow, 0)},
		{"fanotify, a record cut short", fanEvent(fanCreate, 7, fanHandle(infoDFIDName, "root", "b"))[:fanMetadataSize+4]},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPipe(t)
			defer func() { _ = unix.Close(p[1]) }()
			s := &foldersSource{group: p[0], root: t.TempDir()}
			defer func() { _ = s.close() }()
			writeAll(t, p[1], c.data)
			out, pids, err := s.drain(make([]byte, 4096))
			if want := []change{{kind: KindOverflow}}; !slices.Equal(out, want) || !slices.Equal(pids, []int32{0}) {
				t.Errorf("the read gave %+v from %v, want %+v", out, pids, want)
			}
			if !errors.Is(err, errOverflowed) {
				t.Errorf("the read ended with %v, want the watch ended by its overflow", err)
			}
		})
	}
	// A filesystem mark has no folder to mark: its overflow has the disk looked at whole, and its watch goes on.
	t.Run("a filesystem mark goes on", func(t *testing.T) {
		p := newPipe(t)
		defer func() { _ = unix.Close(p[1]) }()
		s := &filesystemSource{group: p[0], root: t.TempDir()}
		defer func() { _ = s.close() }()
		writeAll(t, p[1], fanEvent(fanQOverflow, 0))
		out, _, err := s.drain(make([]byte, 4096))
		if want := []change{{kind: KindOverflow}}; !slices.Equal(out, want) || err != nil {
			t.Errorf("the read gave %+v and ended with %v, want %+v and a watch that goes on", out, err, want)
		}
	})
}

// Through the watcher: the overflow is told, then the watch ends with one more, is alive no more and says why, which
// the daemon's next check reads to watch the disk again, every folder marked from the root (specs.md §15.1).
func TestAWatchFolderByFolderThatOverflowedIsNotAlive(t *testing.T) {
	root := t.TempDir()
	s, err := openInotify(t.Context(), root, Unbounded)
	if err != nil {
		t.Fatal(err)
	}
	// The first read is an overflow; the others are the instance's own, which the file made below wakes.
	kernel, overflowed := s.read, false
	s.read = func(buf []byte) (int, error) {
		if !overflowed {
			overflowed = true
			return copy(buf, inotifyEvent(0, unix.IN_Q_OVERFLOW, 0, "")), nil
		}
		return kernel(buf)
	}
	w := NewWatcher(WatcherOptions{Now: func() int64 { return 7 }})
	defer w.Close()
	if err := w.arm("t1", s); err != nil {
		t.Fatal(err)
	}
	if !w.Alive("t1") || w.Ended("t1") != nil {
		t.Fatalf("before any overflow: alive %v, ended with %v", w.Alive("t1"), w.Ended("t1"))
	}
	if err := os.WriteFile(filepath.Join(root, "f"), []byte("f"), 0o644); err != nil {
		t.Fatal(err)
	}
	overflows := 0
	for deadline := time.After(10 * time.Second); overflows < 2; {
		select {
		case e := <-w.Events():
			if e.Kind == KindOverflow {
				if e != (Event{Disk: "t1", Kind: KindOverflow, Origin: OriginUnknown, AtNS: 7}) {
					t.Errorf("%+v", e)
				}
				overflows++
			}
		case <-deadline:
			t.Fatalf("%d overflows told, want the queue's and the one of a watch that ends", overflows)
		}
	}
	for deadline := time.Now().Add(5 * time.Second); w.Alive("t1") && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	if w.Alive("t1") {
		t.Error("the watch is still alive after its queue overflowed")
	}
	if err := w.Ended("t1"); !errors.Is(err, errOverflowed) {
		t.Errorf("the watch ended with %v, want its overflow", err)
	}
}

// What ends the watch is said once, however many records a read lost, and with what kept a folder from being marked
// before it: the daemon's log says both.
func TestWhatAnOverflowEndsAWatchWith(t *testing.T) {
	if err := overflowed(nil); !errors.Is(err, errOverflowed) {
		t.Errorf("%v", err)
	}
	unmarked := unwatched("Film", unix.ENOSPC)
	both := overflowed(overflowed(unmarked))
	if !errors.Is(both, errOverflowed) || !errors.Is(both, unix.ENOSPC) {
		t.Errorf("%v", both)
	}
	if n := strings.Count(both.Error(), errOverflowed.Error()); n != 1 {
		t.Errorf("the overflow is said %d times in %q", n, both)
	}
}

// With the kernel's own queue: an inotify instance that nobody reads overflows once it holds
// fs.inotify.max_queued_events events, and a folder made from then on has no watch. The watch ends with its overflow,
// and the disk watched again, every folder from the root, hears a file put into that folder (specs.md §15.1).
func TestAnInotifyQueueThatOverflowsEndsItsWatch(t *testing.T) {
	text, err := os.ReadFile("/proc/sys/fs/inotify/max_queued_events")
	if err != nil {
		t.Skipf("the length of an inotify queue is not read: %v", err)
	}
	limit, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err != nil || limit <= 0 || limit > 1<<17 {
		t.Skipf("an inotify queue of %q events is not filled here", strings.TrimSpace(string(text)))
	}
	root := t.TempDir()
	s, err := openInotify(t.Context(), root, Unbounded)
	if err != nil {
		t.Fatal(err)
	}
	// Nobody reads yet. Each file is two events, its making and its close: more than the queue holds.
	for i := 0; i <= limit/2; i++ {
		if err := os.WriteFile(filepath.Join(root, "f"+strconv.Itoa(i)), nil, 0o644); err != nil {
			_ = s.close()
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "late"), 0o755); err != nil {
		_ = s.close()
		t.Fatal(err)
	}
	w := NewWatcher(WatcherOptions{Now: func() int64 { return 7 }})
	defer w.Close()
	if err := w.arm("t1", s); err != nil {
		t.Fatal(err)
	}
	overflows := 0
	for deadline := time.After(60 * time.Second); overflows < 2; {
		select {
		case e := <-w.Events():
			if e.Kind == KindOverflow {
				overflows++
			}
		case <-deadline:
			t.Fatalf("%d overflows told, want the queue's and the one of a watch that ends", overflows)
		}
	}
	for deadline := time.Now().Add(5 * time.Second); w.Ended("t1") == nil && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	if err := w.Ended("t1"); !errors.Is(err, errOverflowed) {
		t.Fatalf("the watch ended with %v, want its overflow", err)
	}
	if w.Alive("t1") {
		t.Error("the watch is still alive after its queue overflowed")
	}
	if nodeAt(s.tree, "late") != nil {
		t.Fatal("the folder made once the queue was full has a watch: the queue did not overflow before it")
	}

	// Watched again, as the daemon's next mount check does.
	w.Stop("t1")
	again, err := openInotify(t.Context(), root, Unbounded)
	if err != nil {
		t.Fatal(err)
	}
	if nodeAt(again.tree, "late") == nil {
		_ = again.close()
		t.Fatal("watched again, the folder made while the queue overflowed has no watch")
	}
	if err := w.arm("t1", again); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "late", "f.mkv"), []byte("f"), 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.After(10 * time.Second); ; {
		select {
		case e := <-w.Events():
			if e.Path == "late/f.mkv" && e.Kind == KindWritten {
				return
			}
		case <-deadline:
			t.Fatal("a file put into the folder made while the queue overflowed is not heard")
		}
	}
}
