package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
)

// catalogChildEnv makes TestCatalogChild the other process of the tests below: "<what it does>:<its configuration>".
// catalogChildArgs holds the command it runs, one argument a line, and catalogChildBench the bench whose disks it runs
// it on: "<the number of its disks>:<its folder>".
const (
	catalogChildEnv   = "ATOLL_TEST_CATALOG_CHILD"
	catalogChildArgs  = "ATOLL_TEST_CATALOG_ARGS"
	catalogChildBench = "ATOLL_TEST_CATALOG_BENCH"
)

// TestCatalogChild is another process on a catalog, for the tests of the catalog's lock: the locks are a process's,
// SQLite's own and the catalog's, which one process alone cannot show. It opens the catalog and keeps it open until
// its input ends ("idle"), after a try for the catalog's lock that another holds ("tries"), or after tries for it on a
// descriptor it keeps, as the daemon's, then, at a line of its input, the lock taken and let go of ("kept"); or opens
// it and closes it, as a command that reads does ("passes"); or runs a command on a bench's disks ("runs").
func TestCatalogChild(t *testing.T) {
	mode, path, ok := strings.Cut(os.Getenv(catalogChildEnv), ":")
	if !ok {
		return
	}
	if mode == "runs" {
		n, dir, _ := strings.Cut(os.Getenv(catalogChildBench), ":")
		count, err := strconv.Atoi(n)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(exitError)
		}
		m := benchMachine(dir, count)
		newMachine = func() (disks.Machine, error) { return m, nil }
		args := append([]string{"--config", path}, strings.Split(os.Getenv(catalogChildArgs), "\n")...)
		os.Exit(run(args, os.Stdout, os.Stderr))
	}
	c, err := load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitError)
	}
	db, err := catalog.OpenPool(context.Background(), catalogPath(c), c.PoolID)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitError)
	}
	switch mode {
	case "passes":
		if err := db.Close(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(exitError)
		}
		os.Exit(exitOK)
	case "tries":
		if _, err := fsx.LockFile(catalogPath(c)); !errors.Is(err, fsx.ErrBusy) {
			fmt.Fprintln(os.Stderr, "the try for the lock:", err)
			os.Exit(exitError)
		}
	case "kept":
		kept := fsx.NewKeptLock(catalogPath(c))
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, err := kept.Wait(ctx, nil)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			fmt.Fprintln(os.Stderr, "the tries for the lock:", err)
			os.Exit(exitError)
		}
		fmt.Println("ready")
		in := bufio.NewReader(os.Stdin)
		if _, err := in.ReadString('\n'); err != nil {
			fmt.Fprintln(os.Stderr, "the line to take the lock at:", err)
			os.Exit(exitError)
		}
		release, err := kept.Wait(context.Background(), nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, "the lock:", err)
			os.Exit(exitError)
		}
		release()
		fmt.Println("let go")
		_, _ = io.Copy(io.Discard, in)
		_ = db.Close()
		os.Exit(exitOK)
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = db.Close()
	os.Exit(exitOK)
}

// benchMachine is the machine of a bench another process made, from its folder and the number of its disks, an hour
// later by its clock.
func benchMachine(dir string, n int) *poolMachine {
	m := &poolMachine{uuid: map[string]string{}, away: map[string]bool{}, now: 1_700_000_000_000_000_000 + int64(time.Hour)}
	for i := range n {
		m.uuid[filepath.Join(dir, "disks", fmt.Sprintf("t%d", i+1))] = poolUUIDs[i]
	}
	return m
}

// lockPool makes a configuration with no disk and its catalog.
func lockPool(t *testing.T) (config, file string) {
	t.Helper()
	dir := t.TempDir()
	config = filepath.Join(dir, "atoll.toml")
	file = filepath.Join(dir, "catalog.db")
	text := "pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) + "\n"
	if err := os.WriteFile(config, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	return config, file
}

// catalogChild makes TestCatalogChild as another process, not started yet.
func catalogChild(t *testing.T, mode, config string, args ...string) *exec.Cmd {
	t.Helper()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCatalogChild$") //nolint:gosec // this test's own binary
	child.Env = append(os.Environ(), catalogChildEnv+"="+mode+":"+config, catalogChildArgs+"="+strings.Join(args, "\n"))
	return child
}

// waiter starts a command of a bench in another process, and comes back once it says that it waits for the catalog's
// lock, which the caller holds: what it says after, and the process to wait for.
func (b *poolBench) waiter(args ...string) (said *bufio.Reader, child *exec.Cmd) {
	b.t.Helper()
	child = catalogChild(b.t, "runs", b.configPath, args...)
	child.Env = append(child.Env, catalogChildBench+"="+strconv.Itoa(len(b.mounts))+":"+b.dir)
	pipe, err := child.StderrPipe()
	if err != nil {
		b.t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		b.t.Fatal(err)
	}
	said = bufio.NewReader(pipe)
	for {
		line, err := said.ReadString('\n')
		if err != nil {
			_ = child.Wait()
			b.t.Fatalf("atoll %s ended before it waited for the catalog's lock: %q, %v", strings.Join(args, " "), line, err)
		}
		if strings.Contains(line, "waiting for the catalog") {
			return said, child
		}
	}
}

// A command takes the catalog's lock before it opens the catalog, as the daemon does for a pass (specs.md §15.13,
// §25): while it waits it holds nothing of the catalog, neither its log nor the index of its log, which SQLite keeps
// open for as long as a connection is. One that opened the catalog first waited with the catalog of before in hand
// (the review of 2026-12-09).
func TestACommandOpensTheCatalogOnceItHasItsLock(t *testing.T) {
	b := newPoolBench(t, 1, "")
	b.ok(exitOK, "init")
	c, err := load(b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	file := catalogPath(c)
	for _, args := range [][]string{{"scan"}, {"replicate", "a"}, {"prune"}, {"prune", "--yes"}, {"prune", "--dry-run"},
		{"trash", "restore", "a"}, {"trash", "purge"}, {"daemon", "--until-idle"},
		{"guard", "confirm", "--disk", "t1"}, {"guard", "reject", "--disk", "t1"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			release, err := fsx.LockFile(file)
			if err != nil {
				t.Fatal(err)
			}
			said, child := b.waiter(args...)
			// The catalog's own file is left out: each try for the lock opens it, and closes it at once.
			fds := filepath.Join("/proc", strconv.Itoa(child.Process.Pid), "fd")
			entries, err := os.ReadDir(fds)
			if err != nil {
				t.Error(err)
			}
			for _, e := range entries {
				if target, err := os.Readlink(filepath.Join(fds, e.Name())); err == nil && strings.HasPrefix(target, file+"-") {
					t.Errorf("the command has %s open while it waits for the catalog's lock", target)
				}
			}
			release()
			_, _ = io.Copy(io.Discard, said)
			_ = child.Wait()
		})
	}
}

// A command that waited while a rebuild made the catalog again works on the new catalog, which its lock names: the
// rebuild locks the new one before it gives it the catalog's name, so that who waits goes on waiting (catalogRebuild;
// specs.md §9, §25). One that opened the catalog before it waited held the old one, set aside meanwhile, and worked
// there: what a scan found was recorded in a catalog nothing reads, and so would the journal of an operation on a
// disk have been (CLAUDE.md, invariant 12; the review of 2026-12-09).
func TestACommandThatWaitedThroughARebuildWorksOnTheNewCatalog(t *testing.T) {
	b := newPoolBench(t, 1, "")
	b.write(1, "Films/a.mkv", "a film")
	b.ok(exitOK, "init")
	b.ok(exitOK, "scan")
	c, err := load(b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	file := catalogPath(c)
	// What catalogRebuild does, a step at a time, for the test to act between two: the catalog's lock first.
	release, err := fsx.LockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	said, child := b.waiter("scan")
	fresh := file + ".rebuild"
	if _, err := catalog.Create(t.Context(), fresh, c.PoolID); err != nil {
		t.Fatal(err)
	}
	releaseFresh, err := fsx.LockFile(fresh)
	if err != nil {
		t.Fatal(err)
	}
	out := catalogRebuildOutput{Catalog: file, Disks: []scanDisk{}, Conflicts: []pathItem{}}
	if _, err := rebuildInto(t.Context(), c, b.machine, file, fresh, false, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	// A file that came once the rebuild had read the disk: the scan that waits is the one to find it.
	b.write(1, "Films/b.mkv", "another film")
	old, err := catalog.SetAside(file, fresh, b.machine.Now())
	if err != nil {
		t.Fatal(err)
	}
	releaseFresh()
	release()
	rest, _ := io.ReadAll(said)
	if err := child.Wait(); err != nil {
		t.Fatalf("the scan that waited: %v: %s", err, rest)
	}
	knows := func(catalogFile string) int {
		db, err := catalog.OpenPool(t.Context(), catalogFile, c.PoolID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		var n int
		if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = 'Films/b.mkv'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := knows(file); n != 1 {
		t.Errorf("the catalog holds %d file at Films/b.mkv once the scan that waited is done, want 1", n)
	}
	if n := knows(old); n != 0 {
		t.Errorf("the catalog set aside holds %d file at Films/b.mkv, which came after it: the scan that waited worked there", n)
	}
}

// SQLite keeps the log of a catalog that another process has open, whatever became of that process's locks on the
// catalog's file. It counts who has a database open by the locks each process holds on its file, and the last to
// close it moves the log into it and takes the log away. Closing any descriptor of a file drops every such lock its
// process holds there: a try for the catalog's lock that fails closes one, and so does letting go of the lock. SQLite
// then tells that another process is there by the index of the log, which that process still holds
// (unixIsSharingShmNode, in SQLite 3.54.1 as the driver ships it), and leaves the log alone. Atoll leans on that where
// a process has the catalog open while it lets go of the lock, as the daemon's API has when a pass ends: without it,
// what that process then committed went to a file no name leads to (CLAUDE.md, invariant 12).
func TestSQLiteKeepsTheLogOfACatalogAnotherProcessHasOpen(t *testing.T) {
	// The check can fail: alone on the catalog, the one that closes it is the last, and takes the log away.
	t.Run("alone", func(t *testing.T) {
		_, file := lockPool(t)
		db, err := catalog.OpenPool(t.Context(), file, "p")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(file + "-wal"); err != nil {
			t.Fatalf("no log while the catalog is open: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(file + "-wal"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the last to close the catalog leaves its log: %v", err)
		}
	})
	// Another process has the catalog open, its locks whole ("idle") or dropped by a try for the catalog's lock
	// ("tries"), when this one closes it.
	for _, mode := range []string{"idle", "tries"} {
		t.Run(mode, func(t *testing.T) {
			config, file := lockPool(t)
			release, err := fsx.LockFile(file)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			db, err := catalog.OpenPool(t.Context(), file, "p")
			if err != nil {
				t.Fatal(err)
			}
			child := catalogChild(t, mode, config)
			in, err := child.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			child.Stderr = os.Stderr
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
				t.Fatalf("the other process said %q: %v", line, err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(file + "-wal"); err != nil {
				t.Errorf("closing the catalog takes its log from a process that has it open: %v", err)
			}
			_ = in.Close()
			if err := child.Wait(); err != nil {
				t.Errorf("the other process: %v", err)
			}
		})
	}
	// This process has the catalog open and lets go of the catalog's lock, when another opens the catalog and closes
	// it, as a command that reads does.
	t.Run("let go", func(t *testing.T) {
		config, file := lockPool(t)
		db, err := catalog.OpenPool(t.Context(), file, "p")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		release, err := fsx.LockFile(file)
		if err != nil {
			t.Fatal(err)
		}
		release()
		if out, err := catalogChild(t, "passes", config).CombinedOutput(); err != nil {
			t.Fatalf("the other process: %v: %s", err, out)
		}
		if _, err := os.Stat(file + "-wal"); err != nil {
			t.Errorf("a process that closes the catalog takes its log from one that has it open: %v", err)
		}
	})
}

// posixHolder is a process that holds a POSIX lock on the file, as SQLite holds one on a catalog it has open: 0 when
// no other process does.
func posixHolder(t *testing.T, file string) int {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	lock := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}
	if err := unix.FcntlFlock(f.Fd(), unix.F_GETLK, &lock); err != nil {
		t.Fatal(err)
	}
	if lock.Type == unix.F_UNLCK {
		return 0
	}
	return int(lock.Pid)
}

// The daemon's lock of the catalog, on a descriptor it keeps, leaves SQLite's own locks whole (specs.md §25): a
// process that has the catalog open holds a lock of SQLite's on its file ("idle"); a try for the catalog's lock as a
// command makes it, which closes a descriptor of that file, drops it ("tries"), what the daemon did at each try while
// a command held the lock and each time a pass ended; tries on the kept descriptor, and the lock taken and let go of
// there, leave it ("kept"). Two processes: a process's own locks are not what it can ask of.
func TestTheKeptLockLeavesSQLitesLocksWhole(t *testing.T) {
	for _, mode := range []string{"idle", "tries", "kept"} {
		t.Run(mode, func(t *testing.T) {
			config, file := lockPool(t)
			release, err := fsx.LockFile(file)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			child := catalogChild(t, mode, config)
			in, err := child.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			pipe, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			child.Stderr = os.Stderr
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			out := bufio.NewReader(pipe)
			if line, err := out.ReadString('\n'); err != nil || line != "ready\n" {
				t.Fatalf("the other process said %q: %v", line, err)
			}
			holder, want := posixHolder(t, file), child.Process.Pid
			if mode == "tries" {
				want = 0
			}
			if holder != want {
				t.Errorf("SQLite's lock on the catalog is process %d's, want %d's (the other process is %d)", holder, want, child.Process.Pid)
			}
			if mode == "kept" {
				release()
				if _, err := io.WriteString(in, "take\n"); err != nil {
					t.Fatal(err)
				}
				if line, err := out.ReadString('\n'); err != nil || line != "let go\n" {
					t.Fatalf("the other process said %q: %v", line, err)
				}
				if holder := posixHolder(t, file); holder != child.Process.Pid {
					t.Errorf("once the kept lock was taken and let go of, SQLite's lock on the catalog is process %d's, want %d's", holder, child.Process.Pid)
				}
				// And the lock let go of is free for a command.
				again, err := fsx.LockFile(file)
				if err != nil {
					t.Errorf("the lock the other process let go of: %v", err)
				} else {
					again()
				}
			}
			_ = in.Close()
			if err := child.Wait(); err != nil {
				t.Errorf("the other process: %v", err)
			}
		})
	}
}

// A command that finds no catalog says that it is not there and what makes one, as it did when it opened the catalog
// before it took the lock: a catalog that is not there has no lock to take.
func TestACommandWithNoCatalogSaysWhatMakesOne(t *testing.T) {
	b := newPoolBench(t, 1, "")
	for _, args := range [][]string{{"scan"}, {"replicate", "a"}, {"prune"}, {"prune", "--yes"}, {"trash", "restore", "a"},
		{"trash", "purge"}, {"daemon", "--until-idle"}, {"guard", "confirm", "--disk", "t1"}} {
		code, _, stderr := b.atoll(args...)
		if code != exitError || !strings.Contains(stderr, "it does not exist: run atoll init") || strings.Contains(stderr, "lock") {
			t.Errorf("atoll %s with no catalog: exit %d, %q", strings.Join(args, " "), code, stderr)
		}
	}
}
