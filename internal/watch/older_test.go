package watch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
)

// put makes a file below a disk's work folder, and the folders above it.
func (b *bench) put(disk, place string) {
	b.t.Helper()
	full := filepath.Join(b.dirs[disk], "Atoll", filepath.FromSlash(place))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

// gaveOps makes the catalog one that gave its operations ids up to id.
func (b *bench) gaveOps(id int64) {
	b.t.Helper()
	if err := catalog.StartOpsAfter(b.t.Context(), b.db, id); err != nil {
		b.t.Fatal(err)
	}
}

// A catalog older than what a disk holds says which disk tells it, and what that disk names and the catalog gave, with
// no path in it, apart from what the error says to do: the daemon looks at that disk at each pass, and its alert gives
// the names (specs.md §15.13, §23). The error reads as it did.
func TestAnOlderCatalogSaysWhatTheDiskNames(t *testing.T) {
	for _, tc := range []struct {
		place      string
		ops, files int64
		names      string
	}{
		{"trash/2026-01-01/9/a", 7, 0, "disk t1: its trash names the operation 9, and the catalog gave none past 7"},
		{"links/6", 0, 5, "disk t1: its links name the file 6, and the catalog gave none past 5"},
	} {
		b := newBench(t, "t1")
		b.put("t1", tc.place)
		if tc.ops > 0 {
			b.gaveOps(tc.ops)
		}
		if tc.files > 0 {
			b.gave(tc.files)
		}
		err := CatalogOlder(t.Context(), b.db, b, &b.config.Disks[0], nil)
		var older *OlderError
		if !errors.As(fmt.Errorf("pass: %w", err), &older) || older.Disk != "t1" || older.Names != tc.names || !errors.Is(err, ErrCatalogOlder) ||
			err.Error() != tc.names+": "+ErrCatalogOlder.Error() {
			t.Errorf("%s: %v", tc.place, err)
		}
	}
}

// A disk whose trash or links name an id past the highest the catalog ever gave tells a catalog older than what it
// holds, as a backup put back is: the names are read as atoll init reads them, an operation's against the counter as
// it is, a file's against the one of before the run, and tmp/ is no sign (specs.md §9).
func TestCatalogOlder(t *testing.T) {
	for _, tc := range []struct {
		name       string
		places     []string
		ops, files int64
		began      *catalog.Given
		older      bool
	}{
		{name: "a disk with no work folder"},
		{name: "a trash folder of an operation the catalog gave", places: []string{"trash/2026-01-01/7/a"}, ops: 7},
		{name: "a trash folder past the operations", places: []string{"trash/2026-01-01/8/a"}, ops: 7, older: true},
		{name: "the highest of several dates", places: []string{"trash/2026-01-01/3/a", "trash/2026-01-02/9/a", "trash/2026-01-03/4/a"}, ops: 8, older: true},
		{name: "a repair's chunks past the operations", places: []string{"trash/2026-01-01/8.chunks/a/00000000"}, ops: 7, older: true},
		{name: "a part of tmp/ is no sign", places: []string{"tmp/9.part", "tmp/9.0.part"}, ops: 7},
		{name: "a name Atoll does not write", places: []string{"trash/2026-01-01/08/a", "trash/2026-01-01/+9/a", "trash/2026-01-01/x/a", "links/09", "links/x"}, ops: 7, files: 7},
		{name: "a trash name at the last that moves a counter", places: []string{"trash/2026-01-01/9007194959773695/a"}, ops: 7, older: true},
		{name: "a link at the last that moves a counter", places: []string{"links/9007194959773695"}, files: 5, older: true},
		{name: "a name past those that move a counter", places: []string{"trash/2026-01-01/9007194959773696/a", "links/9007194959773696"}},
		{name: "a date that is a file", places: []string{"trash/2026-01-01"}},
		{name: "a link of a file the catalog gave", places: []string{"links/5"}, files: 5},
		{name: "a link past the files", places: []string{"links/6"}, files: 5, older: true},
		{name: "the highest of several links", places: []string{"links/9", "links/10", "links/2"}, files: 9, older: true},
		{name: "links and a trash the catalog gave", places: []string{"links/9", "links/10", "links/2", "trash/2026-01-01/3/a"}, ops: 3, files: 10},
		{name: "a link past the files of before the run", places: []string{"links/6"}, files: 9, began: &catalog.Given{File: 5}, older: true},
		{name: "a link the files of before the run are past", places: []string{"links/5"}, files: 9, began: &catalog.Given{File: 5}},
		{name: "an operation the counter of now is past", places: []string{"trash/2026-01-01/8/a"}, ops: 8, began: &catalog.Given{Op: 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1")
			for _, place := range tc.places {
				b.put("t1", place)
			}
			if tc.ops > 0 {
				b.gaveOps(tc.ops)
			}
			if tc.files > 0 {
				b.gave(tc.files)
			}
			err := CatalogOlder(t.Context(), b.db, b, &b.config.Disks[0], tc.began)
			if errors.Is(err, ErrCatalogOlder) != tc.older || (err != nil && !tc.older) {
				t.Fatalf("%v", err)
			}
		})
	}
	if catalog.MaxNamedID+1 != 9007194959773696 {
		t.Fatalf("the first id no name moves a counter to is %d", catalog.MaxNamedID+1)
	}
}

// A look that records, a scan's as a pass's, reads those names before it records anything of the disk: a catalog
// older than what the disk holds takes nothing in, and gives no file an id; a look that records nothing reads none
// (specs.md §9). A scan gave the new files of such a disk their ids, which went past its old links before any command
// opened the disk to write, and nothing then told the old link of a file from the link of another.
func TestALookRecordsNothingOfADiskTheCatalogIsOlderThan(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "b", "y")
	b.put("t2", "trash/2026-01-01/7/old")
	if _, err := Scan(t.Context(), b.db, b.config, b, Options{}); !errors.Is(err, ErrCatalogOlder) {
		t.Fatalf("a scan: %v", err)
	}
	// What the scan took in of the disk before is the catalog's, and nothing of that one.
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2'"); got != 0 {
		t.Errorf("%d copies recorded of the disk", got)
	}
	verdicts, err := CheckDisks(t.Context(), b.db, b.config, b, b.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[1], verdicts[1], b.now, &Look{}); err != nil {
		t.Errorf("a look that records nothing: %v", err)
	}
	// A link past the files the catalog had given as the scan began, which the files of the first disk go past.
	b = newBench(t, "t1", "t2")
	for _, name := range []string{"a", "b", "c"} {
		b.write("t1", name, name)
	}
	b.write("t2", "d", "d")
	b.put("t2", "links/2")
	if _, err := Scan(t.Context(), b.db, b.config, b, Options{}); !errors.Is(err, ErrCatalogOlder) {
		t.Fatalf("a scan whose files pass the link: %v", err)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 3 {
		t.Errorf("%d files, want those of the first disk", got)
	}
}

// A disk whose trash cannot be read says nothing of what it names: its look is one that could not read the disk
// through, the disk missing, nothing concluded, never a disk that names nothing (invariant 4; specs.md §9).
func TestALookOfADiskWhoseNamesCannotBeRead(t *testing.T) {
	for _, folder := range []string{"trash", "links"} {
		t.Run(folder, func(t *testing.T) {
			b := newBench(t, "t1")
			b.write("t1", "a", "x")
			b.scan(Options{})
			b.put("t1", folder+"/1")
			// The first folder a look that records opens is the one whose names it reads before anything else.
			first := true
			b.wrap = func(_ string, d fsx.Dir) fsx.Dir {
				if !first {
					return d
				}
				first = false
				return fsx.Fault(d, func(call, _ string) error {
					if call == "names" {
						return syscall.EIO
					}
					return nil
				})
			}
			out, err := Scan(t.Context(), b.db, b.config, b, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if r := out.Disks[0]; r.Walked || r.Verdict.State != disks.Missing || r.Verdict.Reason != disks.IOError {
				t.Fatalf("%+v", r)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE state = 'ok' OR state = 'pending'"); got != 1 {
				t.Errorf("%d copies kept", got)
			}
		})
	}
}

// What cannot be read of a disk's trash or of its links is the disk's error, never a disk that names nothing; a date
// of the trash gone since it was listed holds no operation's (invariant 4; specs.md §9).
func TestCatalogOlderWhenTheDiskDoesNotAnswer(t *testing.T) {
	for _, tc := range []struct {
		name string
		// root counts the folders opened, the trash the first and the links the second
		root        int
		call, about string
		err         error
		fails       bool
	}{
		{name: "the trash's names", root: 1, call: "names", err: syscall.EIO, fails: true},
		{name: "a date opened", root: 1, call: "opendir", about: "2026-01-01", err: syscall.EIO, fails: true},
		{name: "a date's names", root: 1, call: "names", about: "2026-01-01", err: syscall.EIO, fails: true},
		{name: "a date gone since it was listed", root: 1, call: "opendir", about: "2026-01-01", err: syscall.ENOENT},
		{name: "the links' names", root: 2, call: "names", err: syscall.EIO, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1")
			b.put("t1", "trash/2026-01-01/8/a")
			b.put("t1", "links/1")
			b.gave(1)
			opened := 0
			b.wrap = func(_ string, d fsx.Dir) fsx.Dir {
				opened++
				if opened != tc.root {
					return d
				}
				return fsx.Fault(d, func(call, about string) error {
					if call == tc.call && about == tc.about {
						return tc.err
					}
					return nil
				})
			}
			err := CatalogOlder(t.Context(), b.db, b, &b.config.Disks[0], nil)
			switch {
			case errors.Is(err, ErrCatalogOlder):
				t.Fatalf("a disk that could not be read tells an older catalog: %v", err)
			case tc.fails && !errors.Is(err, tc.err):
				t.Fatalf("%v", err)
			case !tc.fails && err != nil:
				t.Fatalf("%v", err)
			}
			// The links are not asked once the trash did not answer.
			if want := map[bool]int{true: 1, false: 2}[tc.fails && tc.root == 1]; opened != want {
				t.Errorf("%d folders opened, want %d", opened, want)
			}
		})
	}
}

// A catalog that cannot be read is the run's failure, never the disk's: the look fails, and the disk is not taken
// for one that could not be read through, missing (specs.md §9).
func TestALookWhoseCatalogCannotBeRead(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "a", "x")
	b.scan(Options{})
	// The operations' table gone: the ids the catalog gave cannot be read, and the disks' states still can be written.
	if _, err := b.db.ExecContext(t.Context(), "ALTER TABLE ops RENAME TO ops_gone"); err != nil {
		t.Fatal(err)
	}
	// A disk that names nothing asks the catalog nothing.
	if err := os.RemoveAll(filepath.Join(b.dirs["t1"], "Atoll", "trash")); err != nil {
		t.Fatal(err)
	}
	if err := CatalogOlder(t.Context(), b.db, b, &b.config.Disks[0], nil); err != nil {
		t.Fatalf("a disk that names nothing: %v", err)
	}
	b.put("t1", "trash/2026-01-01/1/a")
	err := CatalogOlder(t.Context(), b.db, b, &b.config.Disks[0], nil)
	if err == nil || errors.Is(err, ErrCatalogOlder) || errors.Is(err, ErrNamesUnread) {
		t.Fatalf("the check: %v", err)
	}
	verdicts, err := CheckDisks(t.Context(), b.db, b.config, b, b.now)
	if err != nil {
		t.Fatal(err)
	}
	r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, &Look{Write: true})
	if err == nil || errors.Is(err, ErrCatalogOlder) || errors.Is(err, ErrNamesUnread) || r != nil {
		t.Fatalf("the look: %+v, %v", r, err)
	}
	if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "online" {
		t.Errorf("the disk is %s", got)
	}
}
