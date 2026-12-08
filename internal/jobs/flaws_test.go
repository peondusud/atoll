//go:build flaws

package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 59 of conformance/models/README.md, the model Attribution's trace (FlawAttrResaveTrashed) in the code: through
// mergerfs, an atomic save of the same content on t1, the original's disk, and t2's copy removed. t2's name is looked
// at first, t1 spared; t1 is away when the clock of t2's copy comes due, so that the pass decides a deletion, t1's
// copy unknown, whose trash job waits for t1. Once t1 is back, its walk finds its copy replaced, the read of it the
// same content: a change of metadata, which gives the row the new inode and leaves the trash job queued
// (catalog.applyMetadata); the job then finds at the name the inode the row records, and sends the user's file to the
// trash: the file leaves the library, a replacement turned into a deletion (invariant 10).
func TestFlaw59ASaveOfTheSameContentIsNeverSentToTheTrashByADeletionDecidedBeforeItWasRead(t *testing.T) {
	b := pool(t)
	b.passLater()
	b.write("t1", "a.tmp", "x")
	b.rename("t1", "a.tmp", "a")
	b.remove("t2", "a")
	b.passNames("t2", watch.Named{Path: "a", Deleted: true})
	if b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND gone_kind = 'gone'") != 1 {
		t.Fatal("no clock for t2's copy")
	}
	b.gone[b.dirs["t1"]] = true
	b.now += 30_000_000_000
	b.passOn()
	if b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND dst_disk = 't1'") != 1 {
		t.Fatalf("no deletion's trash job waits for t1: %s", b.text("SELECT group_concat(kind || ' ' || dst_disk) FROM jobs"))
	}
	delete(b.gone, b.dirs["t1"])
	b.now = b.ctimeOf("t1", "a") + settleNS
	out := b.pass()
	if !b.exists("t1", "media/a") || !b.hasRow("a") {
		t.Errorf("the user's file at t1: on the disk %v, in the catalog %v; %+v", b.exists("t1", "media/a"), b.hasRow("a"), out.Operations)
	}
}

// Flaw 60 of conformance/models/README.md, the model Attribution's trace (FlawAttrSplitDeletion) in the code: through
// mergerfs, an atomic save on t1 replaces the file there, and mergerfs removes t2's copy. t2's group ripens first: its
// copy found gone, its clock comes due while t1's group has not ripened, and the pass, which spares t1, reads t1's
// copy as its row says, there, and a peer (solver.isDeletion): a deletion is decided, a replacement read as a deletion
// (invariant 10), which the guard counts, and whose trash job only its identity check drops.
func TestFlaw60AReplacementSplitAcrossPassesIsNeverDecidedADeletion(t *testing.T) {
	b := pool(t)
	b.passLater()
	b.write("t1", "a.tmp", "y")
	b.rename("t1", "a.tmp", "a")
	b.remove("t2", "a")
	b.passNames("t2", watch.Named{Path: "a", Deleted: true})
	b.now += 30_000_000_000
	out := b.passOn()
	if slices.Contains(out.Decisions, Decision{Path: "a", Kind: "deleted"}) {
		t.Errorf("a replacement decided a deletion: %+v, %+v", out.Decisions, out.Operations)
	}
}

// Flaw 61 of conformance/models/README.md, the model Attribution's trace (FlawAttrStaleLeftLive) in the code: a user
// edits Atoll's replica on t2 directly, which the read takes in as a modification, the original on t1 stale, its trash
// job to make it again from t2 queued, t1 away. The user then deletes t2's copy, the version that came after: the copy left
// on t1, stale, made by its user and verified no more, is no peer (solver.isDeletion), and the file is kept, t2's row
// dropped. Back, t1's trash job has nothing to make the copy again from, and goes (jobs.jobStands): the copy stays
// stale for good, never presented by Atoll's own view, never made again, never deleted, while mergerfs presents the
// version the user had replaced.
func TestFlaw61AStaleCopyLeftAloneIsNotStaleForGood(t *testing.T) {
	b := replicatePool(t)
	b.now += settleNS
	b.pass()
	if b.read("t2", "a") != "content" || b.text("SELECT created_by FROM copies WHERE disk_id = 't2'") != "atoll" {
		t.Fatal("no replica of Atoll's on t2")
	}
	b.gone[b.dirs["t1"]] = true
	b.write("t2", "a", "edited")
	b.now = b.ctimeOf("t2", "a") + settleNS
	out := b.passNames("t2", watch.Named{Path: "a"})
	if len(out.ToRead) == 1 {
		b.readChanged(out.ToRead, b.now+60_000_000_000)
	}
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't1'"); got != "stale" {
		t.Fatalf("t1's copy %q, not stale: decisions %+v, rows %s", got, out.Decisions, b.text("SELECT group_concat(disk_id || ' ' || state || ' ' || created_by) FROM copies"))
	}
	b.remove("t2", "a")
	b.passNames("t2", watch.Named{Path: "a", Deleted: true})
	b.now += 30_000_000_000
	b.passOn()
	delete(b.gone, b.dirs["t1"])
	for range 3 {
		b.now += 60_000_000_000
		b.pass()
	}
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't1'"); got == "stale" {
		t.Errorf("t1's copy stale for good, its file presented nowhere: rows %s, jobs %d", b.text("SELECT group_concat(disk_id || ' ' || state || ' ' || created_by) FROM copies"), b.count("SELECT count(*) FROM jobs"))
	}
}
