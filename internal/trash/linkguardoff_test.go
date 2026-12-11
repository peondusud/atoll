package trash

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// linkedBefore leaves on t3 what a catalog before this one left there with its guard on: a link to the copy of a,
// under an id this catalog never gave. As a catalog rebuilt, this one names no link in its journal, and its files
// start past the names of the links folder (specs.md §9).
func (b *bench) linkedBefore(name string) string {
	b.t.Helper()
	b.exec("UPDATE sqlite_sequence SET seq = 1000 WHERE name = 'files'")
	if n := b.count("SELECT seq FROM sqlite_sequence WHERE name = 'files'"); n != 1000 {
		b.t.Fatalf("the files start past %d", n)
	}
	links := filepath.Join(b.dirs["t3"], "Atoll", "links")
	if err := os.MkdirAll(links, 0o755); err != nil {
		b.t.Fatal(err)
	}
	link := filepath.Join(links, name)
	if err := os.Link(filepath.Join(b.dirs["t3"], "media", "a"), link); err != nil {
		b.t.Fatal(err)
	}
	if n := b.count("SELECT count(*) FROM ops WHERE link IS NOT NULL"); n != 0 {
		b.t.Fatalf("the journal names %d links", n)
	}
	return link
}

// Turned off, the guard asks the links folder itself, and not its journal, which a catalog rebuilt no longer has: a
// link the catalog before made, which leads to a copy, goes, journaled, and the folder with it (specs.md §17; the
// maintainer, 2026-12-10).
func TestTheGuardOffAsksTheFolderNotTheJournal(t *testing.T) {
	b := newBench(t)
	link := b.linkedBefore("900")
	b.confirm = map[string]int{}
	if items, lost := b.guarded("t3", false); lost || len(items) != 0 {
		t.Fatalf("%+v, lost %v", items, lost)
	}
	if inodeOf(t, link) != 0 {
		t.Error("the link of the catalog before stays, and would keep the data of its file once deleted")
	}
	if _, err := os.Lstat(filepath.Dir(link)); !os.IsNotExist(err) {
		t.Errorf("the links folder stays: %v", err)
	}
	if got := b.text("SELECT group_concat(kind || ' ' || link || ' ' || state, ',') FROM ops"); got != "unlink 900 done" {
		t.Errorf("journaled %q, want the one unlink", got)
	}
	if inodeOf(t, filepath.Join(b.dirs["t3"], "media", "a")) == 0 {
		t.Error("the copy went with its link")
	}
	if b.confirm[b.dirs["t3"]] != 1 {
		t.Errorf("the disk was confirmed %d times before it was written to, want once", b.confirm[b.dirs["t3"]])
	}
}

// What such a link holds alone, its file deleted since, nothing names in a catalog rebuilt: it stays, counted, for
// the user to look at, and the folder with it (specs.md §17).
func TestTheGuardOffKeepsWhatACatalogBeforeLinkedAlone(t *testing.T) {
	b := newBench(t)
	link := b.linkedBefore("900")
	alone := filepath.Join(filepath.Dir(link), "901")
	if err := os.WriteFile(alone, []byte("gone since"), 0o644); err != nil {
		t.Fatal(err)
	}
	if items, lost := b.guarded("t3", false); lost || len(items) != 0 {
		t.Fatalf("%+v, lost %v", items, lost)
	}
	if inodeOf(t, link) != 0 || inodeOf(t, alone) == 0 {
		t.Errorf("the link to a copy is there: %v; the data nothing names is there: %v", inodeOf(t, link) != 0, inodeOf(t, alone) != 0)
	}
	if got := b.count("SELECT links_unnamed FROM disks WHERE id = 't3'"); got != 1 {
		t.Errorf("%d links unnamed, want the one", got)
	}
	if b.count("SELECT count(*) FROM trash") != 0 {
		t.Error("something went to the trash")
	}
	// Once its user took it away, the next pass counts none, and the folder goes.
	if err := os.Remove(alone); err != nil {
		t.Fatal(err)
	}
	if items, lost := b.guarded("t3", false); lost || len(items) != 0 {
		t.Fatalf("%+v, lost %v", items, lost)
	}
	if got := b.count("SELECT links_unnamed FROM disks WHERE id = 't3'"); got != 0 {
		t.Errorf("%d links unnamed once the last went", got)
	}
	if _, err := os.Lstat(filepath.Dir(link)); !os.IsNotExist(err) {
		t.Errorf("the links folder stays, empty: %v", err)
	}
}

// With no links folder, the guard turned off looks once, the disk confirmed as before any write, writes nothing and
// journals nothing (specs.md §17).
func TestTheGuardOffWithNoLinksFolder(t *testing.T) {
	b := newBench(t)
	b.confirm = map[string]int{}
	atoll := filepath.Join(b.dirs["t3"], "Atoll")
	before, _ := os.ReadDir(atoll)
	if items, lost := b.guarded("t3", false); lost || len(items) != 0 {
		t.Fatalf("%+v, lost %v", items, lost)
	}
	after, _ := os.ReadDir(atoll)
	if len(after) != len(before) || b.count("SELECT count(*) FROM ops") != 0 {
		t.Errorf("Atoll's folder held %d entries, holds %d; %d operations", len(before), len(after), b.count("SELECT count(*) FROM ops"))
	}
	if got := b.count("SELECT links_unnamed FROM disks WHERE id = 't3'"); got != 0 {
		t.Errorf("%d links unnamed", got)
	}
	if b.confirm[b.dirs["t3"]] != 1 {
		t.Errorf("the disk was confirmed %d times, want once", b.confirm[b.dirs["t3"]])
	}
}

// Off, a links folder that cannot be read is never taken for one with no link: it waits for the next pass, the disk
// kept, and on a disk that fails there the disk is lost (specs.md §17, invariant 4). Nothing is journaled, and the
// link goes at the pass that reads the folder.
func TestTheGuardOffWaitsForAFolderItCannotRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  syscall.Errno
		lost bool
	}{
		{"a links folder that cannot be read", syscall.EACCES, false},
		{"a links folder on a disk that fails", syscall.EIO, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t)
			link := b.linkedBefore("900")
			b.fail[b.dirs["t3"]] = func(call, name string) error {
				if call == "opendir" && name == "links" {
					return tc.err
				}
				return nil
			}
			items, lost := b.guarded("t3", false)
			if lost != tc.lost || len(items) != 0 {
				t.Errorf("%+v, lost %v", items, lost)
			}
			if lost != (b.diskState("t3") == "missing") {
				t.Errorf("t3 is %s", b.diskState("t3"))
			}
			if inodeOf(t, link) == 0 || b.count("SELECT count(*) FROM ops") != 0 {
				t.Errorf("the link is there: %v; %d operations", inodeOf(t, link) != 0, b.count("SELECT count(*) FROM ops"))
			}
			delete(b.fail, b.dirs["t3"])
			if _, lost := b.guarded("t3", false); lost {
				t.Fatal("lost again")
			}
			if inodeOf(t, link) != 0 || b.count("SELECT count(*) FROM ops WHERE state = 'planned'") != 0 {
				t.Errorf("the link stays: %v; %d operations planned", inodeOf(t, link) != 0, b.count("SELECT count(*) FROM ops WHERE state = 'planned'"))
			}
		})
	}
}

// A disk that cannot be written to is not opened for its links, the guard on or off: nothing of them would change
// there (specs.md §17).
func TestTheGuardOpensNoDiskItCannotWriteTo(t *testing.T) {
	for _, on := range []bool{false, true} {
		b := newBench(t)
		link := b.linkedBefore("900")
		b.ro[b.dirs["t3"]] = true
		b.confirm = map[string]int{}
		if items, lost := b.guarded("t3", on); lost || len(items) != 0 {
			t.Fatalf("on %v: %+v, lost %v", on, items, lost)
		}
		if b.confirm[b.dirs["t3"]] != 0 || inodeOf(t, link) == 0 || b.count("SELECT count(*) FROM ops") != 0 {
			t.Errorf("on %v: confirmed %d times, the link there: %v, %d operations", on, b.confirm[b.dirs["t3"]], inodeOf(t, link) != 0, b.count("SELECT count(*) FROM ops"))
		}
	}
}
