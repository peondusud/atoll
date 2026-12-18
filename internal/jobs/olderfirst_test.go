package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/watch"
)

// The disks that told a catalog older than them at a pass that failed are looked at first, their names alone, before
// any other disk is walked: while the catalog is older, the pass fails there, having walked no disk and woken none but
// that one (specs.md §9; the maintainer, 2026-12-12). Once that disk names nothing past the catalog, it is walked in its
// turn, as any other.
func TestAPassLooksFirstAtTheDiskThatToldACatalogOlder(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	b.write("t1", "a", "a")
	b.write("t2", "b", "b")
	named := filepath.Join(b.dirs["t2"], "Atoll", "trash", "2026-12-10", "999999")
	if err := os.MkdirAll(named, 0o755); err != nil {
		t.Fatal(err)
	}
	var older *watch.OlderError
	_, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, []string{"t2"})
	if !errors.As(err, &older) || older.Disk != "t2" {
		t.Fatalf("the pass: %v", err)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 0 {
		t.Errorf("%d files recorded: a disk was walked before the one that told it", got)
	}
	// Told of none, the pass walks the disks in their order, and records the first one's files before it fails.
	if _, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, nil); !errors.As(err, &older) {
		t.Fatalf("the pass: %v", err)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 1 {
		t.Errorf("%d files recorded, want t1's", got)
	}
	// A dry run reads none of those names, as it writes nothing.
	if _, err := RunLaterOn(t.Context(), b.db, b.config, b, false, nil, nil, nil, nil, []string{"t2"}); err != nil {
		t.Errorf("a dry run: %v", err)
	}
	// The name gone, the disk told of is walked in its turn.
	if err := os.RemoveAll(named); err != nil {
		t.Fatal(err)
	}
	if _, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, []string{"t2"}); err != nil {
		t.Fatalf("the pass: %v", err)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 2 {
		t.Errorf("%d files recorded, want both", got)
	}
}

// A disk told of that is failed, never read, or no longer in the pool, is not looked at first: the pass goes on as
// with none (specs.md §18).
func TestAPassLooksFirstAtNoDiskFailedOrGone(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	b.write("t1", "a", "a")
	named := filepath.Join(b.dirs["t2"], "Atoll", "trash", "2026-12-10", "999999")
	if err := os.MkdirAll(named, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range b.config.Disks {
		if b.config.Disks[i].ID == "t2" {
			b.config.Disks[i].State = config.DiskFailed
		}
	}
	if _, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, []string{"t2", "t9"}); err != nil {
		t.Fatalf("the pass: %v", err)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 1 {
		t.Errorf("%d files recorded, want t1's", got)
	}
}

// Nor is a disk told of that is missing now: what it names is not read, and the pass goes on with the others, which
// ends the alert (specs.md §9, §23).
func TestAPassLooksFirstAtNoDiskMissing(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	b.write("t1", "a", "a")
	if err := os.MkdirAll(filepath.Join(b.dirs["t2"], "Atoll", "trash", "2026-12-10", "999999"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.gone[b.dirs["t2"]] = true
	if _, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, []string{"t2"}); err != nil {
		t.Fatalf("the pass: %v", err)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 1 {
		t.Errorf("%d files recorded, want t1's", got)
	}
}

// Only the disks told of are looked at first: another disk that names past the catalog too is not read before the one
// told of, whose name the error gives (specs.md §9).
func TestAPassLooksFirstAtTheDiskToldOfAlone(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		if err := os.MkdirAll(filepath.Join(b.dirs[id], "Atoll", "trash", "2026-12-10", "999999"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var older *watch.OlderError
	if _, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, []string{"t2"}); !errors.As(err, &older) || older.Disk != "t2" {
		t.Errorf("the pass: %v, want t2 named first", err)
	}
}
