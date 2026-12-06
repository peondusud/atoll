package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// Flaw 41 of conformance/models/README.md, observation 9 found on 2026-12-04 by ViewNames.tla's ViewJournalTrue and
// confirmed in the code the same day, fixed with the maintainer's remedy of that night, "later-reached": a folder's
// rename through the view left planned of a disk lost, reversed through the view and made again, is resolved done once
// that disk is back, as it was done on both disks. Shows/D on t1 and t2. The view renames Shows/D to Shows/E on both,
// and atoll mount stops before it calls that done; it starts again with t1 lost, holding no handle there, and the
// rename stays planned of t1. t1 back, the view renames Shows/E back to Shows/D, on t2 alone, and a pass takes that to
// t1; then Shows/D to Shows/E again, on t2 alone. The view's check finds t1 back: t1 holds its folder at Shows/D, but
// the rename back, done, took a folder from Shows/E on t2, a holder the first rename journaled, which only that rename
// put there: it reached one, and is done (specs.md §21.2, "done once it reached one"). Before, it was resolved undone.
// What it leaves is the same, the folder ending at Shows/E on both disks.
func TestAFolderRenameLeftPlannedReversedAndMadeAgainIsResolvedDone(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.realClock()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, _ := b.viewAndHandles()
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "syncentry" && b.exists("t2", "media/Shows/E") {
			panic(errStopped) //nolint:forbidigo // what stands for kill -9
		}
		return nil
	}
	b.stopped(func() { _ = w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer) })
	b.fail[b.dirs["t2"]] = nil
	w, handles := b.viewAndHandles()
	handles.Drop("t1")
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if open := b.openViewOps(); len(open) != 1 || open[0].Disk != "t1" || open[0].State != catalog.OpPlanned {
		t.Fatalf("the first rename is not left planned of t1: %+v", open)
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(1)
	if !b.exists("t1", "media/Shows/D/x.mkv") {
		t.Fatalf("no pass took the rename back to t1: %s", b.tree("t1", "media", 1))
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	h, err := ops.Open(b, &b.config.Disks[0], 0)
	if err != nil {
		t.Fatal(err)
	}
	handles.Set("t1", h)
	if err := w.Recheck(t.Context(), func(disk string) (int64, bool) { return b.now + 1, disk == "t1" }); err != nil {
		t.Fatal(err)
	}
	if got := b.viewStateOf(1); got != catalog.OpDone {
		t.Errorf("the first rename, made on both disks, is resolved %s", got)
	}
	b.passes(6)
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/x.mkv") || b.exists(id, "media/Shows/D") {
			t.Errorf("%s does not hold the folder at Shows/E alone: %s", id, b.tree(id, "media", 1))
		}
	}
	if got := b.filesOf(); got != "Shows/E/x.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}
