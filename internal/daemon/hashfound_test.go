package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/watch"
)

// badReadDisks is a machine whose disks are folders, where the files named in bad answer EIO to a read, as a sector
// that cannot be read does, on a disk that passes every check.
type badReadDisks struct {
	refusingDisks
	bad map[string]bool
}

func (m *badReadDisks) OpenRoot(mount, root string) (fsx.Dir, error) {
	dir, err := fsx.OpenDir(filepath.Join(mount, root))
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return fsx.Fault(dir, func(call, name string) error {
		if call == "read" && m.bad[name] {
			return syscall.EIO
		}
		return nil
	}), nil
}

// A slice of the hashes that finds a copy it cannot read, on a disk that confirms, records it corrupt and brings a
// pass, whose alerts tell of it and whose plan no longer counts on that copy (specs.md §15.13, §16, §23). The slices
// after that pass read nothing of it, and bring none.
func TestTheHashesBringAPassForACopyTheyFoundCorrupt(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	mount := filepath.Join(dir, "t1")
	if err := os.MkdirAll(filepath.Join(mount, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(mount, "media", name), []byte("x"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := config.Parse([]byte("pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) + "\n" +
		"[[disk]]\nid = \"t1\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3b\"\nmount = " + strconv.Quote(mount) + "\nfs = \"ext4\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	m := &badReadDisks{refusingDisks: refusingDisks{folderDisks: folderDisks{list: c.Disks}}, bad: map[string]bool{"b": true}}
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
	l := &loop{
		opt: &Options{Machine: m, Config: c, Apply: true}, log: slog.New(slog.DiscardHandler),
		set:   &settings{catalog: file, disksByID: map[string]*config.Disk{"t1": &c.Disks[0]}},
		disks: map[string]*diskState{"t1": {state: disks.Online, walked: true}},
	}
	l.hash(t.Context(), false)
	if l.passDue == nil {
		t.Error("no pass is brought to tell of the copy found corrupt")
	}
	states := func() string {
		t.Helper()
		db, err := catalog.OpenPool(t.Context(), file, "p")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		var got string
		err = db.QueryRowContext(t.Context(), `SELECT group_concat(x, ',') FROM (SELECT CAST(f.lpath AS TEXT) || ' ' || c.state || ' ' || (f.blake3 IS NOT NULL) AS x
			FROM copies c JOIN files f ON f.id = c.file_id ORDER BY f.lpath)`).Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := states(); got != "a ok 1,b corrupt 0" {
		t.Errorf("the copies: %s", got)
	}
	// The slices after that pass find nothing new.
	l.passDue = nil
	l.hash(t.Context(), false)
	if l.passDue != nil || states() != "a ok 1,b corrupt 0" {
		t.Errorf("the same copy brings a pass again: %v, %s", l.passDue, states())
	}
}
