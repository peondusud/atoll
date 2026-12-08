//go:build flaws

package jobs

import (
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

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

// Flaw 65 of conformance/models/README.md, the model Adoption's trace (FlawAdoptionOlder) in the code: a pool of t1,
// whose copy of a the scan read. A disk added, t2, holds an older version of a, of its size, born before t1's copy. The
// walk records t2's copy ok and unverified, as one of the file's size is (specs.md §15.10), and it becomes the file's
// original, the oldest by its creation time (§7, solver.SelectOriginal): the view presents the older version, which
// nothing read, though R-08 adopts "files with the same content" alone and §7 says that "adding a disk with an older
// version of different content does not change what is presented".
func TestFlaw65AnOlderVersionOfItsSizeOnADiskAddedIsPresented(t *testing.T) {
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

// Flaw 65 when the walk finds the conflict (FlawAdoptionAway): t2, added, holds an older version of a of another size,
// born after t1's copy, and the walk makes the file a conflict, which keeps its original, t1's copy (specs.md §7). t1 is
// then away for a scan: its copy no longer eligible, the original becomes t2's, which the conflict keeps once t1 is
// back. The view presents the older version for good, whatever the creation times.
func TestFlaw65AnOlderVersionInConflictIsPresentedOnceThePoolsDiskWasAway(t *testing.T) {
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
