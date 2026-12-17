package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/config"
)

// The view removes an empty folder at Shows/D that t2 alone holds, with no handle on t2, which keeps its folder there
// for a pass (writer.Rmdir: done, t2 skipped), keyed from t2's entry. The removal is not taken in while t2 is away, the
// view presenting nothing at that name; the first pass that looks at t2 takes the folder away there, then the removal
// in. A disk failed or out of the pool, which no pass reads again, holds it back no longer (specs.md §21.2; flaw 97 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-16, "left-waits": before, the removal was taken in
// with t2 away, and once t2 was back no pass took its folder away, the view presenting it again, for good).
func TestAFolderTheViewRemovedOnADiskAwayWaitsForThatDisk(t *testing.T) {
	for _, how := range []string{"back", "failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := newBench(t, "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/E/x.mkv", "the episode")
			}
			b.mkdir("t2", "Shows/D")
			b.scan(true)
			b.now += 60_000_000_000
			w, handles := b.viewAndHandles()
			handles.Drop("t2")
			if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
				t.Fatal(err)
			}
			b.gone[b.dirs["t2"]] = true
			b.passes(2)
			if got := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); got != 1 {
				t.Errorf("%d operations of the view not taken in with t2 away, want the removal", got)
			}
			if got := b.presented("Shows/D"); got != "" {
				t.Errorf("with t2 away, the view presents Shows/D from %s", got)
			}
			switch how {
			case "back":
				delete(b.gone, b.dirs["t2"])
			case "failed":
				b.config.Disks[1].State = config.DiskFailed
			case "retired":
				b.withoutDisk("t2")
			}
			b.passes(3)
			if how == "back" && b.exists("t2", "media/Shows/D") {
				t.Error("t2 still holds the folder the view removed")
			}
			if got := b.presented("Shows/D"); got != "" {
				t.Errorf("the view presents Shows/D again, from %s", got)
			}
			if got := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); got != 0 {
				t.Errorf("%d operations of the view not taken in", got)
			}
		})
	}
}

// A removal's wait for the disks it keyed holds a removal alone, never the operations before it (leftWaits): the view
// makes a folder at Shows/D on t1, with no handle on t2, then removes it, and t1 goes away before a pass. The make is
// taken in at the first pass, the view presenting nothing there as the catalog does, and the removal alone waits for
// t1, which it keyed; once t1 is back, it is taken in too.
func TestAFolderTheViewMadeThenRemovedOnADiskAwayHoldsItsRemovalAlone(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/E/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, handles := b.viewAndHandles()
	handles.Drop("t2")
	if _, err := w.Mkdir(t.Context(), "Shows/D", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
		t.Fatal(err)
	}
	b.gone[b.dirs["t1"]] = true
	b.passes(2)
	if got := b.rows("SELECT kind AS x FROM view_ops WHERE taken_ns IS NULL ORDER BY id"); got != "rmdir" {
		t.Errorf("operations of the view not taken in with t1 away: %q, want the removal alone", got)
	}
	delete(b.gone, b.dirs["t1"])
	b.passes(2)
	if got := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); got != 0 {
		t.Errorf("%d operations of the view not taken in", got)
	}
	if got := b.presented("Shows/D"); got != "" {
		t.Errorf("the view presents Shows/D from %s", got)
	}
	if b.exists("t1", "media/Shows/D") {
		t.Error("t1 holds the folder the view removed")
	}
}
