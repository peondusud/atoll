package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// Flaw 59 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-08, metadata-drops: the
// model Attribution's trace (FlawAttrResaveTrashed) in the code. Through mergerfs, an atomic save of the same content on
// t1, the original's disk, and t2's copy removed. t2's name is looked at first, t1 spared; t1 is away when the clock of
// t2's copy comes due, so that the pass decides a deletion, t1's copy unknown, whose trash job waits for t1. Once t1 is
// back, its walk finds its copy replaced, the read of it the same content: a change of metadata, which gives the row the
// new inode. Before, it left the trash job queued (catalog.applyMetadata), which then found at the name the inode the
// row records, and sent the user's file to the trash: a replacement turned into a deletion (invariant 10). Now the read
// of a copy replaced drops the file's queued trash jobs (specs.md §15.4).
func TestASaveOfTheSameContentIsNeverSentToTheTrashByADeletionDecidedBeforeItWasRead(t *testing.T) {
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
