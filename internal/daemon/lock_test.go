package daemon

import (
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/jobs"
)

// descriptorsOf counts the descriptors this process has of a file.
func descriptorsOf(t *testing.T, file string) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("no /proc/self/fd: %v", err)
	}
	n := 0
	for _, e := range entries {
		if at, err := os.Readlink(filepath.Join("/proc/self/fd", e.Name())); err == nil && at == file {
			n++
		}
	}
	return n
}

// The daemon takes the catalog's lock on a descriptor it keeps, and lets go of it without closing it (specs.md
// §15.13, §25): what runs under it finds the lock held, a command finds it free after, and once the catalog is closed
// the process has one descriptor of the catalog's file, the lock's, the same after each pass. One lock for each path
// the configuration named.
func TestTheLoopLocksTheCatalogOnADescriptorItKeeps(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	c, err := config.Parse([]byte("pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = \"/srv/pool\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	l := &loop{opt: &Options{Config: c}, set: &settings{catalog: file}, log: slog.New(slog.DiscardHandler)}
	if n := descriptorsOf(t, file); n != 0 {
		t.Fatalf("%d descriptors of the catalog before any pass", n)
	}
	for pass := range 3 {
		ran := false
		_, err := l.locked(t.Context(), func(db *sql.DB) (*jobs.Outcome, error) {
			ran = true
			var pool string
			if err := db.QueryRowContext(t.Context(), "SELECT value FROM meta WHERE key = 'pool_id'").Scan(&pool); err != nil || pool != "p" {
				t.Errorf("the catalog under the lock: %q, %v", pool, err)
			}
			if _, err := fsx.LockFile(file); !errors.Is(err, fsx.ErrBusy) {
				t.Errorf("pass %d runs without the catalog's lock: %v", pass, err)
			}
			return nil, nil
		})
		if err != nil || !ran {
			t.Fatalf("pass %d: ran %v, %v", pass, ran, err)
		}
		release, err := fsx.LockFile(file)
		if err != nil {
			t.Fatalf("after pass %d, a command finds the lock: %v", pass, err)
		}
		release()
		if n := descriptorsOf(t, file); n != 1 {
			t.Errorf("after pass %d, %d descriptors of the catalog's file, want the lock's alone", pass, n)
		}
	}
	other := filepath.Join(dir, "other.db")
	first, again, another := l.lockOf(file), l.lockOf(file), l.lockOf(other)
	if first != again || first == another || another == nil || len(l.locks) != 2 {
		t.Errorf("the locks kept: %d", len(l.locks))
	}
	// What runs under the lock and fails gives its error, and the lock is let go of.
	mine := errors.New("what the pass returned")
	if _, err := l.locked(t.Context(), func(*sql.DB) (*jobs.Outcome, error) { return nil, mine }); !errors.Is(err, mine) {
		t.Errorf("a pass that fails: %v", err)
	}
	release, err := fsx.LockFile(file)
	if err != nil {
		t.Fatalf("after a pass that failed, a command finds the lock: %v", err)
	}
	release()
	// A catalog that is not there has no lock to take: an error, and nothing waited for.
	l.set = &settings{catalog: filepath.Join(dir, "none.db")}
	if _, err := l.locked(t.Context(), func(*sql.DB) (*jobs.Outcome, error) { t.Error("ran with no catalog"); return nil, nil }); err == nil {
		t.Error("a catalog that is not there was locked")
	}
}
