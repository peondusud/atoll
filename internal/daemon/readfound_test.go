package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/watch"
)

// badCopyDisks is a machine whose disks are folders, where one file of one disk, named by its mount, answers EIO to
// a read through the handle a pass holds on that disk, as a sector that cannot be read does, on a disk that passes
// every check.
type badCopyDisks struct {
	refusingDisks
	mount, name string
}

func (m *badCopyDisks) OpenTop(mount string) (fsx.Dir, error) {
	dir, err := fsx.OpenDir(mount)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return fsx.Fault(dir, func(call, name string) error {
		if call == "read" && mount == m.mount && name == m.name {
			return syscall.EIO
		}
		return nil
	}), nil
}

// A slice of the reads a pass left that cannot read the copy a changed one is compared with, on a disk that confirms,
// records it corrupt and brings a pass, whose alerts tell of it (specs.md §15.4, §15.13, §23): it decided nothing, and
// nothing else would bring one. The slices after that pass find nothing to read of a corrupt file, and bring none.
func TestTheReadsBringAPassForACopyTheyFoundCorrupt(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	text := "pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) + "\n[defaults]\nsettle = \"0s\"\n"
	for i, id := range []string{"t1", "t2"} {
		mount := filepath.Join(dir, id)
		if err := os.MkdirAll(filepath.Join(mount, "media"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mount, "media", "a"), []byte("a film"), 0o644); err != nil {
			t.Fatal(err)
		}
		text += "[[disk]]\nid = " + strconv.Quote(id) + "\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3" + strconv.Itoa(i) + "\"\nmount = " + strconv.Quote(mount) + "\nfs = \"ext4\"\n"
	}
	c, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	m := &badCopyDisks{refusingDisks: refusingDisks{folderDisks: folderDisks{list: c.Disks}}}
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	// No read hashes the file: a copy touched is then compared with the other.
	if _, err := watch.Scan(t.Context(), db, c, m, watch.Options{}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := db.QueryRowContext(t.Context(), "SELECT id FROM files").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	touched := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(filepath.Join(dir, "t1", "media", "a"), touched, touched); err != nil {
		t.Fatal(err)
	}
	m.mount, m.name = filepath.Join(dir, "t2"), "a"
	l := &loop{
		opt: &Options{Machine: m, Config: c, Apply: true}, log: slog.New(slog.DiscardHandler),
		set:    &settings{catalog: file, disksByID: map[string]*config.Disk{"t1": &c.Disks[0], "t2": &c.Disks[1]}},
		disks:  map[string]*diskState{"t1": {state: disks.Online, walked: true}, "t2": {state: disks.Online, walked: true}},
		toRead: []jobs.PendingRead{{FileID: id}},
	}
	l.readChanged(t.Context())
	if l.passDue == nil || len(l.toRead) != 0 {
		t.Errorf("no pass is brought to tell of the copy found corrupt: due %v, %d left to read", l.passDue, len(l.toRead))
	}
	states := func() string {
		t.Helper()
		db, err := catalog.OpenPool(t.Context(), file, "p")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		var got string
		err = db.QueryRowContext(t.Context(), `SELECT group_concat(x, ',') FROM (SELECT c.disk_id || ' ' || c.state || ' ' || f.state AS x
			FROM copies c JOIN files f ON f.id = c.file_id ORDER BY c.disk_id)`).Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := states(); got != "t1 ok corrupt,t2 corrupt corrupt" {
		t.Errorf("the copies: %s", got)
	}
	// The same file read again: a corrupt file changes nothing, and nothing brings a pass.
	l.passDue, l.toRead = nil, []jobs.PendingRead{{FileID: id}}
	l.readChanged(t.Context())
	if l.passDue != nil || states() != "t1 ok corrupt,t2 corrupt corrupt" {
		t.Errorf("the same copy brings a pass again: %v, %s", l.passDue, states())
	}
}
