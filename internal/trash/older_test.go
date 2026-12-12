package trash

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// opsGiven reads the counter of the operations' ids.
func (b *bench) opsGiven() int {
	b.t.Helper()
	return b.count("SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'ops'), 0)")
}

// A session that writes reads the names of a disk's trash/ and links/ as it opens it, before it journals anything
// there and before it reads its tmp/: one past the highest id the catalog ever gave says that the catalog is older
// than what the disk holds, as a backup put back is, and the session writes nothing (specs.md §9). Before, the next
// operation was given an id that trash already named, and shared its folder.
func TestASessionWritesNothingToADiskTheCatalogIsOlderThan(t *testing.T) {
	for _, tc := range []struct{ name, place string }{
		{"the trash", "trash/2026-01-01/999/old"},
		{"a repair's chunks", "trash/2026-01-01/999.chunks/old/00000000"},
		{"the links", "links/999"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := trashed(t, "b")
			b.exec("UPDATE trash SET expires_ns = 1")
			disk := b.text("SELECT DISTINCT disk_id FROM trash")
			full := filepath.Join(b.dirs[disk], "Atoll", filepath.FromSlash(tc.place))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			// A part of tmp/ past both: read first, it would move the operations' counter past the trash's name.
			part := filepath.Join(b.dirs[disk], "Atoll", "tmp", "2000.part")
			if err := os.MkdirAll(filepath.Dir(part), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(part, []byte("half"), 0o644); err != nil {
				t.Fatal(err)
			}
			entries, given := b.count("SELECT count(*) FROM trash"), b.opsGiven()
			// A session that may not write reads none of those names.
			dry, err := Open(t.Context(), b.db, b.config, b, false)
			if err != nil {
				t.Fatal(err)
			}
			if h, err := dry.open(t.Context(), disk); err != nil || h == nil {
				t.Fatalf("a dry run: %v", err)
			}
			dry.Close()
			s, err := Open(t.Context(), b.db, b.config, b, true)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			// The files a look of this run is given take the catalog past the link's: the files of before the run tell it.
			if err := catalog.StartFilesAfter(t.Context(), b.db, 5000); err != nil {
				t.Fatal(err)
			}
			_, err = s.Purge(t.Context(), nil, func(*EntryItem) error { return nil })
			if !errors.Is(err, watch.ErrCatalogOlder) {
				t.Fatalf("the purge: %v", err)
			}
			// Asked again, the disk gives no handle: nothing is written there by another way.
			if h, err := s.open(t.Context(), disk); err != nil || h != nil {
				t.Errorf("the disk opened again: %v, %v", h, err)
			}
			if got := b.count("SELECT count(*) FROM trash"); got != entries {
				t.Errorf("%d entries left of %d", got, entries)
			}
			if got := b.opsGiven(); got != given {
				t.Errorf("the operations' counter went from %d to %d", given, got)
			}
			if _, err := os.Stat(part); err != nil {
				t.Error(err)
			}
			if got := b.diskState(disk); got != "online" {
				t.Errorf("the disk is %s", got)
			}
		})
	}
}

// A disk whose trash or links cannot be read says nothing of what it names: the session loses it, and writes nothing
// there, never taking it for a disk that names nothing (invariant 4; specs.md §9).
func TestASessionLosesADiskWhoseNamesCannotBeRead(t *testing.T) {
	for _, folder := range []string{"trash", "links"} {
		t.Run(folder, func(t *testing.T) {
			b := trashed(t, "b")
			b.exec("UPDATE trash SET expires_ns = 1")
			disk := b.text("SELECT DISTINCT disk_id FROM trash")
			entries := b.count("SELECT count(*) FROM trash")
			b.failRoot = map[string]error{filepath.Join(b.dirs[disk], "Atoll", folder): syscall.EIO}
			s, err := Open(t.Context(), b.db, b.config, b, true)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			summary, err := s.Purge(t.Context(), nil, func(*EntryItem) error { return nil })
			if err != nil || !summary.DiskLost {
				t.Fatalf("%+v, %v", summary, err)
			}
			if got := b.count("SELECT count(*) FROM trash"); got != entries {
				t.Errorf("%d entries left of %d", got, entries)
			}
			if got := b.diskState(disk); got != "missing" {
				t.Errorf("the disk is %s", got)
			}
		})
	}
}

// A catalog that cannot be read as a disk is opened is the run's failure, never the disk's: the session fails, and
// the disk is not lost (specs.md §9).
func TestASessionWhoseCatalogCannotBeReadKeepsItsDisk(t *testing.T) {
	b := trashed(t, "b")
	disk := b.text("SELECT DISTINCT disk_id FROM trash")
	s, err := Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The operations' table gone once the session is open: the ids the catalog gave cannot be read.
	b.exec("ALTER TABLE ops RENAME TO ops_gone")
	h, err := s.open(t.Context(), disk)
	if err == nil || errors.Is(err, watch.ErrCatalogOlder) || errors.Is(err, watch.ErrNamesUnread) || h != nil {
		t.Fatalf("the disk opened: %v, %v", h, err)
	}
	if got := b.diskState(disk); got != "online" {
		t.Errorf("the disk is %s", got)
	}
}
