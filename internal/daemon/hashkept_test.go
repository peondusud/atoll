package daemon

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ups"
	"github.com/peondusud/atoll/internal/watch"
)

// slicedDisks is a machine whose disks are folders and whose clock jumps a minute ahead at the read numbered endAt of
// the file named big, counted since the machine was made: the slice of the hashes that reads it ends there, and
// onEnd, if any, is called.
type slicedDisks struct {
	refusingDisks
	mu    sync.Mutex
	ahead int64
	reads int
	endAt int
	onEnd func()
}

func (m *slicedDisks) Now() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Now().UnixNano() + m.ahead
}

func (m *slicedDisks) OpenRoot(mount, root string) (fsx.Dir, error) {
	dir, err := fsx.OpenDir(filepath.Join(mount, root))
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return fsx.Fault(dir, func(call, name string) error {
		if call != "read" || name != "big" {
			return nil
		}
		m.mu.Lock()
		m.reads++
		end := m.reads == m.endAt
		if end {
			m.ahead += time.Minute.Nanoseconds()
		}
		onEnd := m.onEnd
		m.mu.Unlock()
		if end && onEnd != nil {
			onEnd()
		}
		return nil
	}), nil
}

// endAfter has the slice that gives big its read of that number end there.
func (m *slicedDisks) endAfter(reads int, onEnd func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.endAt, m.onEnd = reads, onEnd
}

func (m *slicedDisks) readsOfBig() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reads
}

// keptBench is a pool of one disk that holds big, a file of three reads and a fourth, short, and z, a small one, both
// scanned and neither hashed, with more in its configuration; the machine its checks pass on; and where big is.
func keptBench(t *testing.T, more string) (*config.Config, *slicedDisks, string) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	mount := filepath.Join(dir, "t1")
	if err := os.MkdirAll(filepath.Join(mount, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(mount, "media", "big")
	for path, text := range map[string]string{big: strings.Repeat("0123456789abcdef", 3<<16) + "tail", filepath.Join(mount, "media", "z"): "z"} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := config.Parse([]byte("pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) + "\n" +
		"[[disk]]\nid = \"t1\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3b\"\nmount = " + strconv.Quote(mount) + "\nfs = \"ext4\"\n" + more))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	real, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	m := &slicedDisks{refusingDisks: refusingDisks{folderDisks: folderDisks{Machine: real, list: c.Disks}}}
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := watch.Scan(t.Context(), db, c, m, watch.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return c, m, big
}

// hashedIn gives the files of a catalog that have their hash.
func hashedIn(t *testing.T, c *config.Config) string {
	t.Helper()
	file, _ := c.Effective()["catalog"].(string)
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var got string
	err = db.QueryRowContext(t.Context(), `SELECT COALESCE(group_concat(x, ','), '') FROM (SELECT CAST(lpath AS TEXT) AS x FROM files
		WHERE blake3 IS NOT NULL ORDER BY lpath)`).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// keptLoop is the daemon's loop on a bench, the read of big left by a slice that ended at its second read: nothing
// but the hashes is due on it.
func keptLoop(t *testing.T, more string) (*loop, *config.Config, *slicedDisks, string) {
	t.Helper()
	c, m, big := keptBench(t, more)
	l := branchLoop(t, c, m, nil)
	l.first = false
	l.checkDue = m.Now() + time.Hour.Nanoseconds()
	m.endAfter(2, nil)
	l.hash(t.Context(), false)
	if !l.hashPending || !l.hashKeeper.Kept() || descriptorsOf(t, big) != 1 || hashedIn(t, c) != "" || m.readsOfBig() != 2 {
		t.Fatalf("a slice that ends inside big: pending %v, kept %v, big open %d times, hashed %q, %d reads", l.hashPending, l.hashKeeper.Kept(),
			descriptorsOf(t, big), hashedIn(t, c), m.readsOfBig())
	}
	m.endAfter(0, nil)
	return l, c, m, big
}

// soon is a context that ends in ten seconds: a step that has a slice to read is over long before, and one that finds
// none due, and would sleep to the window, says that it was stopped.
func soon(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// stopped is a context that is done, for a step that would sleep.
func stopped(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

// A slice of the hashes that ends inside a file leaves its read to the daemon, the copy open, and the next slice goes
// on with it: the file is read once, and no command waits for the read of a whole file (specs.md §15.13; the
// maintainer, 2026-12-10).
func TestTheDaemonGoesOnWithTheReadASliceLeft(t *testing.T) {
	l, c, m, big := keptLoop(t, windowAt(-time.Hour))
	stop, err := l.step(soon(t), t.Context())
	if err != nil || stop {
		t.Fatalf("the step: %v, %v", stop, err)
	}
	if l.hashKeeper.Kept() || descriptorsOf(t, big) != 0 || m.readsOfBig() != 4 {
		t.Errorf("after the slice that goes on: kept %v, big open %d times, %d reads of it, want 4", l.hashKeeper.Kept(), descriptorsOf(t, big), m.readsOfBig())
	}
	if got := hashedIn(t, c); got != "big,z" {
		t.Errorf("hashed %q, want big and z", got)
	}
	if l.hashPending {
		t.Error("files are still said to wait for their hash")
	}
}

// Outside maintenance.window, the read a slice left goes on to its file's end, as a read begun inside the window
// always did, and no file is started: the others wait for the window (specs.md §15.13).
func TestOutsideTheWindowTheDaemonGoesOnWithTheReadKeptAlone(t *testing.T) {
	l, c, m, big := keptLoop(t, windowAt(2*time.Hour))
	stop, err := l.step(soon(t), t.Context())
	if err != nil || stop {
		t.Fatalf("the step: %v, %v", stop, err)
	}
	if l.hashKeeper.Kept() || descriptorsOf(t, big) != 0 || m.readsOfBig() != 4 {
		t.Errorf("after the slice that goes on: kept %v, big open %d times, %d reads of it, want 4", l.hashKeeper.Kept(), descriptorsOf(t, big), m.readsOfBig())
	}
	if got := hashedIn(t, c); got != "big" {
		t.Errorf("hashed %q, want big alone outside the window", got)
	}
	if !l.hashPending {
		t.Error("no file is said to wait for its hash, though none was looked for")
	}
	// Nothing is kept any more: no slice is due before the window, and the step sleeps.
	if stop, err := l.step(stopped(t), t.Context()); err != nil || !stop {
		t.Fatalf("the step after: %v, %v", stop, err)
	}
	if got := hashedIn(t, c); got != "big" {
		t.Errorf("hashed %q outside the window", got)
	}
}

// The read a slice left is let go, its copy closed, whenever it is not to go on: on battery, where nothing reads in
// bulk; when the configuration is read again; before a disk is mounted again; and when a slice fails (specs.md §15.13,
// §20). Its file is read from its start by the slice that comes to it next.
func TestTheDaemonLetsGoOfTheReadASliceLeft(t *testing.T) {
	letGo := func(t *testing.T, l *loop, big string) {
		t.Helper()
		if l.hashKeeper.Kept() || descriptorsOf(t, big) != 0 {
			t.Errorf("kept %v, big open %d times", l.hashKeeper.Kept(), descriptorsOf(t, big))
		}
	}
	t.Run("on battery", func(t *testing.T) {
		l, c, m, big := keptLoop(t, windowAt(-time.Hour))
		l.power = &power{reading: ups.Reading{Power: ups.Battery}, changed: make(chan struct{}, 1)}
		if stop, err := l.step(stopped(t), t.Context()); err != nil || !stop {
			t.Fatalf("the step: %v, %v", stop, err)
		}
		letGo(t, l, big)
		if got := hashedIn(t, c); got != "" || m.readsOfBig() != 2 {
			t.Errorf("on battery: hashed %q, %d reads of big", got, m.readsOfBig())
		}
		// Back on line power, the file is read from its start.
		l.power = nil
		if stop, err := l.step(t.Context(), t.Context()); err != nil || stop {
			t.Fatalf("the step on line power: %v, %v", stop, err)
		}
		if got := hashedIn(t, c); got != "big,z" || m.readsOfBig() != 6 {
			t.Errorf("on line power: hashed %q, %d reads of big, want 6", got, m.readsOfBig())
		}
	})
	t.Run("the configuration read again", func(t *testing.T) {
		l, c, _, big := keptLoop(t, windowAt(-time.Hour))
		l.opt.Load = func() (*config.Config, error) { return c, nil }
		l.reload()
		letGo(t, l, big)
	})
	t.Run("a disk mounted again", func(t *testing.T) {
		l, c, _, big := keptLoop(t, windowAt(-time.Hour))
		bin := t.TempDir()
		for _, name := range []string{"umount", "mount"} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		fstab := filepath.Join(t.TempDir(), "fstab")
		if err := os.WriteFile(fstab, []byte("UUID=x "+c.Disks[0].Mount+" ext4 defaults 0 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		l.set.remount, l.set.fstab, l.set.remountWait = true, fstab, 5*time.Second
		l.remount(t.Context(), &c.Disks[0])
		letGo(t, l, big)
	})
	t.Run("a slice that fails", func(t *testing.T) {
		l, _, _, big := keptLoop(t, windowAt(-time.Hour))
		l.set.catalog = filepath.Join(t.TempDir(), "none", "catalog.db")
		l.hash(t.Context(), false)
		letGo(t, l, big)
		if l.hashPending {
			t.Error("files are still said to wait for their hash after a slice that failed")
		}
	})
}

// A daemon that stops lets go of the read a slice left: nothing of it is persisted, and no copy stays open (specs.md
// §15.13). The slice here ends at the read that asks the daemon to stop.
func TestADaemonThatStopsLetsGoOfTheReadASliceLeft(t *testing.T) {
	c, m, big := keptBench(t, windowAt(-time.Hour))
	fstab := filepath.Join(t.TempDir(), "fstab")
	if err := os.WriteFile(fstab, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.endAfter(2, cancel)
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Config: c, Machine: m, Apply: true, Log: slog.New(slog.DiscardHandler), CheckEvery: 100 * time.Millisecond, Inotify: true, Fstab: fstab})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the daemon stopped: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the daemon read no slice of the hashes")
	}
	if n := descriptorsOf(t, big); n != 0 || m.readsOfBig() != 2 || hashedIn(t, c) != "" {
		t.Errorf("after the daemon stopped: big open %d times, %d reads of it, hashed %q", n, m.readsOfBig(), hashedIn(t, c))
	}
}
