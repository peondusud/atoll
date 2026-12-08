package jobs

import (
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
)

// withoutDisk gives the bench its configuration without a disk, as before disk add brought it (specs.md §18);
// reconfigure gives it back.
func (b *bench) withoutDisk(id string) {
	b.t.Helper()
	block := "[[disk]]\nid = \"" + id + "\"\n"
	start := strings.Index(b.base, block)
	if start < 0 {
		b.t.Fatalf("no disk %s in the configuration", id)
	}
	end := start + len(block) + strings.Index(b.base[start+len(block):], "[")
	c, err := config.Parse([]byte(b.base[:start] + b.base[end:]))
	if err != nil {
		b.t.Fatal(err)
	}
	b.config = c
}

// presented gives the disk whose copy of a path Atoll's own view presents, "" for none.
func (b *bench) presented(path string) string {
	b.t.Helper()
	n, err := b.treeOf().Lookup(b.t.Context(), path)
	if err != nil {
		b.t.Fatal(err)
	}
	if n == nil {
		return ""
	}
	return n.Disk
}

// An older version of a file, of its size, on a disk added, born before the pool's copy: the walk records its copy ok
// and unverified, as one of the file's size is (specs.md §15.10), and it is set aside, out of the original's choice,
// until a read verifies it (adopted-pending, the maintainer's remedy of 2026-12-08 for flaw 65 of
// conformance/models/README.md, the model Adoption's trace FlawAdoptionOlder; specs.md §7). The view presents the pool's
// copy, as §7 says: "adding a disk with an older version of different content does not change what is presented".
func TestAnOlderVersionOfItsSizeOnADiskAddedIsNotPresented(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "a", "version 1")
	// The kernel dates a creation to its clock's tick, 1 to 4 ms.
	time.Sleep(20 * time.Millisecond)
	b.write("t1", "a", "version 2")
	b.withoutDisk("t2")
	b.scan(true)
	b.reconfigure("")
	b.scan(false)
	if b.count("SELECT count(*) FROM copies WHERE btime_ns IS NULL") > 0 {
		t.Skip("this filesystem gives no creation time")
	}
	if got := b.presented("a"); got != "t1" {
		t.Errorf("the view presents a from %q, the older version a disk added brought, which nothing read: the file %s, its original %s",
			got, b.text("SELECT state FROM files"), b.text("SELECT original_disk FROM files"))
	}
}

// An older version of another size on a disk added (FlawAdoptionAway): the walk makes the file a conflict, which keeps
// its original, t1's copy (specs.md §7). t1 is then away for a scan: t2's copy, set aside, is the original while it is
// the only copy eligible, and t1's copy is the original again once t1 is back, as a copy that stands for the file goes
// before one set aside, whatever the original a conflict keeps (adopted-pending, flaw 65).
func TestAnOlderVersionInConflictIsNotPresentedOnceThePoolsDiskIsBack(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "version two")
	b.write("t2", "a", "version 1")
	b.withoutDisk("t2")
	b.scan(true)
	b.reconfigure("")
	b.scan(false)
	if state, got := b.text("SELECT state FROM files"), b.presented("a"); state != "conflict" || got != "t1" {
		t.Fatalf("the file %s, presented from %q", state, got)
	}
	b.gone[b.dirs["t1"]] = true
	b.scan(false)
	delete(b.gone, b.dirs["t1"])
	b.scan(false)
	if got := b.presented("a"); got != "t1" {
		t.Errorf("the view presents a from %q, the older version a disk added brought, once t1 was away for a scan: its original %s",
			got, b.text("SELECT original_disk FROM files"))
	}
}
