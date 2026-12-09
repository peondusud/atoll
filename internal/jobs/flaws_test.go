//go:build flaws

package jobs

import (
	"testing"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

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
