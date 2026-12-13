package jobs

import (
	"strings"
	"testing"
)

// madeAgainAway gives a pool whose file a the user deleted on t1 while t2 was away, the deletion decided and waiting
// for t2's trash job, then made again on t1 with text: the pass that finds it, then one once its change is due.
func madeAgainAway(t *testing.T, text string) *bench {
	t.Helper()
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
	b.write("t1", "a", text)
	b.pass()
	b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
	b.pass()
	if got := b.text("SELECT state FROM files"); got == "conflict" {
		t.Fatalf("a made again is in conflict with the version the user deleted: copies %s", copiesOf(b))
	}
	return b
}

func copiesOf(b *bench) string {
	return b.text("SELECT COALESCE(group_concat(c, ' '), '') FROM (SELECT disk_id || ':' || state || ':' || (file_key IS NOT NULL) AS c FROM copies ORDER BY disk_id)")
}

func jobsOf(b *bench) string {
	return b.text("SELECT COALESCE(group_concat(j, ' '), '') FROM (SELECT kind || ':' || dst_disk || ':' || COALESCE(reason, '') || ':' || state AS j FROM jobs ORDER BY id)")
}

// A file made again at the path of one whose deletion waits for a disk away is a change of that file, never a conflict
// with the version the user deleted (made-again-replaces, the maintainer's remedy of 2026-12-08 for flaw 68 of
// conformance/models/README.md; specs.md §15.10). Of another size, the file is modified: t2's copy goes stale, sent to
// the trash, overwritten, in place of the deletion's job, and back, t2 gets the new version.
func TestAFileMadeAgainWhileItsDeletionWaitsIsModified(t *testing.T) {
	b := madeAgainAway(t, "a new version")
	if got := copiesOf(b); got != "t1:ok:1 t2:stale:1" {
		t.Fatalf("copies %s, want t1's ok with its look, t2's stale", got)
	}
	if got := jobsOf(b); got != "trash:t2:overwritten:queued" {
		t.Fatalf("jobs %s, want t2's copy sent to the trash, overwritten, and the deletion's gone", got)
	}
	delete(b.gone, b.dirs["t2"])
	for range 3 {
		b.settle()
	}
	if got := b.readMedia("t2", "a"); got != "a new version" {
		t.Errorf("t2 holds %q, want the new version", got)
	}
	if got := b.text("SELECT state FROM files"); got != "ok" {
		t.Errorf("a is %s, want ok: copies %s", got, copiesOf(b))
	}
	if got := b.text("SELECT COALESCE(group_concat(disk_id || ':' || reason), '') FROM trash"); got != "t2:overwritten" {
		t.Errorf("trash %s, want t2's version, overwritten", got)
	}
}

// The same content made again: only the file's metadata changed, and the deletion's trash job goes, as metadata-drops
// has it for a copy replaced; t2's copy stays the file's, in sync.
func TestAFileMadeAgainWithTheSameContentDropsItsDeletion(t *testing.T) {
	b := madeAgainAway(t, "x")
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash'"); got != 0 {
		t.Fatalf("jobs %s, want no trash job: the deletion's goes", jobsOf(b))
	}
	if got := copiesOf(b); got != "t1:ok:1 t2:ok:1" {
		t.Fatalf("copies %s, want both ok", got)
	}
	delete(b.gone, b.dirs["t2"])
	for range 3 {
		b.settle()
	}
	if got := b.readMedia("t2", "a"); got != "x" {
		t.Errorf("t2 holds %q, want x", got)
	}
	if got := b.count("SELECT count(*) FROM trash"); got != 0 {
		t.Errorf("trash %s, want nothing sent there", b.text("SELECT group_concat(disk_id || ':' || reason) FROM trash"))
	}
	if got := b.text("SELECT state FROM files"); got != "ok" {
		t.Errorf("a is %s, want ok: copies %s", got, copiesOf(b))
	}
}

// Of its size, another content: the file is modified once its read tells the versions apart, and Atoll's own view
// presents the new version, never t2's, the version the user deleted, though its creation is the older.
func TestAFileMadeAgainOfItsSizeIsPresentedFromItsNewVersion(t *testing.T) {
	b := madeAgainAway(t, "y")
	if got := copiesOf(b); got != "t1:ok:1 t2:stale:1" {
		t.Fatalf("copies %s, want t1's ok with its look, t2's stale", got)
	}
	delete(b.gone, b.dirs["t2"])
	for range 3 {
		b.settle()
	}
	if got := b.presented("a"); got != "t1" {
		t.Errorf("Atoll's own view presents a from %q, want t1, the new version: copies %s", got, copiesOf(b))
	}
	if got := b.readMedia("t2", "a"); got != "y" {
		t.Errorf("t2 holds %q, want the new version", got)
	}
}

// With t2 failed, its copy's deletion decided drops that copy with its file (flaw 82, "gone with its disk, deletions
// too"; before, it waited for good, and the file made again was modified, t2's copy stale): the file made again is a
// new file, with its copy on t1 alone, and Atoll's own view presents t1's.
func TestAFileMadeAgainAfterItsDeletionDroppedAFailedDisksCopyIsNew(t *testing.T) {
	b := failedDiskDeletion(t)
	b.write("t1", "a", "a new version")
	b.pass()
	b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
	b.pass()
	if got := b.text("SELECT state FROM files"); got == "conflict" {
		t.Fatalf("a made again is in conflict with t2's copy, deleted: copies %s", copiesOf(b))
	}
	if got := copiesOf(b); !strings.HasPrefix(got, "t1:ok") || strings.Contains(got, "t2") {
		t.Fatalf("copies %s, want t1's ok alone", got)
	}
	if got := b.presented("a"); got != "t1" {
		t.Errorf("Atoll's own view presents a from %q, want t1", got)
	}
}
