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

// failedDiskDeletion gives a pool of t1 and t2, t2 failed (specs.md §18), and a file a whose copies were on both, that
// the user deleted on t1: the pass decided the deletion, and t2's copy waits for a trash job that never runs on a
// failed disk.
func failedDiskDeletion(t *testing.T) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.config.Disks[1].State = config.DiskFailed
	b.pass()
	if got := b.presented("a"); got != "t1" {
		t.Fatalf("the view presents a from %q, want t1", got)
	}
	b.remove("t1", "a")
	b.settle()
	b.settle()
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND dst_disk = 't2' AND reason = 'deleted' AND state = 'queued'"); got != 1 {
		t.Fatalf("%d trash jobs queued for t2's copy, want the deletion's", got)
	}
	return b
}

// Flaw 67 of conformance/models/README.md, found reading the code: t2's copy of a, whose deletion is decided, keeps
// its row ok. Atoll's own view presents it, the first copy on a failed disk, as none is eligible (specs.md §21.2): the
// file the user deleted is presented for good, until disk remove, though mergerfs takes the failed disk's branch away
// once every file there has another copy or was deleted meanwhile (failed-branch-alone, §18).
func TestFlaw67AFileDeletedIsPresentedFromAFailedDisksCopy(t *testing.T) {
	b := failedDiskDeletion(t)
	if got := b.presented("a"); got != "" {
		t.Errorf("Atoll's own view presents a, which the user deleted, from %s's copy", got)
	}
}

// Flaw 67, through Atoll's own view: the user deletes a there; the view sends the copy it presents, t1's, to the trash,
// and the pass the deletion to t2's copy, whose trash job never runs on a failed disk. The view presents nothing at a,
// but the catalog presents t2's copy there: the view's operation is never taken in.
func TestFlaw67AViewsDeletionWithACopyOnAFailedDiskIsNeverTakenIn(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.config.Disks[1].State = config.DiskFailed
	b.pass()
	w := b.viewOf()
	if err := w.Unlink(t.Context(), "a", viewer); err != nil {
		t.Fatal(err)
	}
	b.settle()
	b.settle()
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND dst_disk = 't2' AND reason = 'deleted' AND state = 'queued'"); got != 1 {
		t.Fatalf("%d trash jobs queued for t2's copy, want the deletion's", got)
	}
	if got := b.presented("a"); got != "" {
		t.Errorf("Atoll's own view presents a, which the user deleted through it, from %s's copy", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's deletion is never taken in: %+v", open)
	}
}

// Flaw 68 of conformance/models/README.md, found reading the code: t2 away, the user deletes a on t1, and the pass
// decides the deletion, t2's copy waiting for its trash job; the user makes a again on t1, another version. The walk
// finds a copy where t1 has no row, of another size than the file: a conflict (specs.md §15.10), with the version the
// user deleted, which drops the trash job; t2 back keeps that version, and the new file has no replica until the user
// resolves a conflict with what they deleted (§15.7).
func TestFlaw68AFileMadeAgainWhileItsDeletionWaitsForADiskAwayIsInConflict(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.gone[b.dirs["t2"]] = true
	b.pass()
	b.remove("t1", "a")
	b.settle()
	b.settle()
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND dst_disk = 't2' AND reason = 'deleted' AND state = 'queued'"); got != 1 {
		t.Fatalf("%d trash jobs queued for t2's copy, want the deletion's", got)
	}
	b.write("t1", "a", "a new version")
	b.settle()
	delete(b.gone, b.dirs["t2"])
	for range 3 {
		b.settle()
	}
	if got := b.text("SELECT state FROM files"); got == "conflict" {
		t.Errorf("a made again is in conflict with the version the user deleted: copies %s", b.text("SELECT group_concat(disk_id || ':' || state || ':' || size, ' ') FROM copies"))
	}
}

// Flaw 68 with a new version of the deleted one's size: the walk records the copy found where t1 has no row ok and
// unverified (specs.md §15.10), a copy of the file, whose deletion waits on; t2 back, that copy drops the deletion's
// trash job, and Atoll's own view presents t2's copy, the version the user deleted, its creation the older, while t1
// holds the file the user made again.
func TestFlaw68AFileMadeAgainOfItsSizeIsPresentedFromTheVersionDeleted(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.gone[b.dirs["t2"]] = true
	b.pass()
	b.remove("t1", "a")
	b.settle()
	b.settle()
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND dst_disk = 't2' AND reason = 'deleted' AND state = 'queued'"); got != 1 {
		t.Fatalf("%d trash jobs queued for t2's copy, want the deletion's", got)
	}
	b.write("t1", "a", "y")
	b.settle()
	delete(b.gone, b.dirs["t2"])
	for range 3 {
		b.settle()
	}
	if got := b.presented("a"); got != "t1" {
		t.Errorf("Atoll's own view presents a from %q, not from t1's copy, the file the user made again: copies %s", got,
			b.text("SELECT group_concat(disk_id || ':' || state || ':' || coalesce(verified_ns, 0), ' ') FROM copies"))
	}
}

// Flaw 68 with t2 failed: the new file is in conflict with t2's copy, the version the user deleted, for good.
func TestFlaw68AFileMadeAgainIsInConflictWithAFailedDisksCopyDeleted(t *testing.T) {
	b := failedDiskDeletion(t)
	b.write("t1", "a", "a new version")
	for range 3 {
		b.settle()
	}
	if got := b.text("SELECT state FROM files"); got == "conflict" {
		t.Errorf("a made again is in conflict with t2's copy, deleted: copies %s", b.text("SELECT group_concat(disk_id || ':' || state || ':' || size, ' ') FROM copies"))
	}
}
