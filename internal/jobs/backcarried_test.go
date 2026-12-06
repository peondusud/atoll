package jobs

import (
	"slices"
	"testing"
)

// carriedBack checks that every disk holds the episode at Shows/D, the name a user renamed the folder back to directly,
// and nothing at Shows/E, the view's name for it, with nothing of the view left to take in and no folder's job left.
func (b *bench) carriedBack(ids ...string) {
	b.t.Helper()
	for _, id := range ids {
		if b.exists(id, "media/Shows/E") {
			b.t.Errorf("%s holds a folder at Shows/E", id)
		}
		if !b.exists(id, "media/Shows/D/e1.mkv") {
			b.t.Errorf("%s holds no Shows/D/e1.mkv", id)
			continue
		}
		if got := b.read(id, "Shows/D/e1.mkv"); got != "the episode" {
			b.t.Errorf("%s holds %q at Shows/D/e1.mkv", id, got)
		}
	}
	if got := b.filesOf(); got != "Shows/D/e1.mkv" {
		b.t.Errorf("the catalog holds %q", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		b.t.Errorf("operations of the view not taken in: %+v", open)
	}
	if n := b.count("SELECT count(*) FROM jobs WHERE kind = 'rename' AND state = 'queued'"); n != 0 {
		b.t.Errorf("%d folder's jobs left", n)
	}
}

// renamedThenAway renames Shows/D, which holds a file on each disk, to Shows/E through the view, on every disk, then
// loses the disks named before a pass decides the first disk's move: each gets its folder's job, Shows/D to Shows/E.
func renamedThenAway(t *testing.T, ids []string, away ...string) *bench {
	t.Helper()
	b := newBench(t, ids...)
	for _, id := range ids {
		b.write(id, "Shows/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	for _, id := range away {
		b.gone[b.dirs[id]] = true
	}
	b.passes(2)
	if got := b.filesOf(); got != "Shows/E/e1.mkv" {
		t.Fatalf("the view's rename is not decided: %q", got)
	}
	for _, id := range away {
		if n := b.count("SELECT count(*) FROM jobs WHERE kind = 'rename' AND dst_disk = ?", id); n != 1 {
			t.Fatalf("%s has %d folder's jobs", id, n)
		}
	}
	return b
}

// Flaw 50 of conformance/models/README.md in the code's form, fixed with the maintainer's remedy of 2026-12-06,
// "back-carried": Shows/D holds a file on t1 and t2; the view renames it to Shows/E on both, then t2 is lost before a
// pass decides t1's move, which queues t2's folder's job, Shows/D to Shows/E; a user renames t1's folder back to Shows/D
// directly, which a pass decides, t2 still away. That rename back is carried to t2, whose folder the view took to
// Shows/E: its job goes from there back to Shows/D, and the view's rename is then taken in as undone. Before, that
// decision dropped t2's job, its two names then equal; t2 back, its folder at Shows/E read as moved there by the view,
// and t1's folder's job took t1's folder to Shows/E again, undoing the user's rename back. Nothing was lost.
func TestAUserRenameBackIsCarriedToAHolderAwayWithItsJob(t *testing.T) {
	b := renamedThenAway(t, []string{"t1", "t2"}, "t2")
	b.rename("t1", "Shows/E", "Shows/D")
	// A dry run lists t2's job carried back, from its plan.
	dry, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(dry.Operations, func(o Operation) bool {
		return o.Disk == "t2" && o.Kind == KindFolder && o.Path == "Shows/E" && o.To == "Shows/D"
	}) {
		t.Errorf("the dry run carries no rename back to t2: %+v", dry.Operations)
	}
	b.passes(2)
	if got := b.filesOf(); got != "Shows/D/e1.mkv" {
		t.Fatalf("the user's rename back is not decided: %q", got)
	}
	if n := b.count("SELECT count(*) FROM jobs WHERE kind = 'rename' AND dst_disk = 't2' AND payload = ?",
		`{"from_b64":"U2hvd3MvRQ==","to_b64":"U2hvd3MvRA=="}`); n != 1 {
		t.Errorf("t2 has %d folder's jobs from Shows/E to Shows/D", n)
	}
	delete(b.gone, b.dirs["t2"])
	b.passes(6)
	b.carriedBack("t1", "t2")
}

// Flaw 50 of conformance/models/README.md as TLC gave it, fixed with the maintainer's remedy of 2026-12-06,
// "back-carried": Shows/D holds a file on t1, t2 and t3; the view renames it to Shows/E on all three, then t3 is lost,
// and the passes decide t1's and t2's moves, t3's folder's job queued, the view's rename not taken in while t3 is away;
// t2 is lost, and a user renames t1's folder back to Shows/D directly, which a pass decides: t2 gets its folder's job,
// Shows/E to Shows/D, and t3's, Shows/D to Shows/E, is carried back from Shows/E to Shows/D. Nothing of the view's
// rename holds either job, which is then taken in as undone. Before, that rename held t2's job, which went, and the
// decision dropped t3's; t2 and t3 back, their folders at Shows/E read as moved there by the view, and t1's folder's
// job took t1's folder to Shows/E again, undoing the user's rename back. Nothing was lost.
func TestAUserRenameBackIsCarriedToHoldersAwayWhileTheViewsRenameStands(t *testing.T) {
	b := renamedThenAway(t, []string{"t1", "t2", "t3"}, "t3")
	if open := b.openViewOps(); len(open) != 1 {
		t.Fatalf("the view's rename is taken in with t3 away: %+v", open)
	}
	b.gone[b.dirs["t2"]] = true
	b.rename("t1", "Shows/E", "Shows/D")
	b.passes(2)
	if got := b.filesOf(); got != "Shows/D/e1.mkv" {
		t.Fatalf("the user's rename back is not decided: %q", got)
	}
	for _, id := range []string{"t2", "t3"} {
		if n := b.count("SELECT count(*) FROM jobs WHERE kind = 'rename' AND dst_disk = ? AND payload = ?", id,
			`{"from_b64":"U2hvd3MvRQ==","to_b64":"U2hvd3MvRA=="}`); n != 1 {
			t.Errorf("%s has %d folder's jobs from Shows/E to Shows/D", id, n)
		}
	}
	delete(b.gone, b.dirs["t2"])
	delete(b.gone, b.dirs["t3"])
	b.passes(6)
	b.carriedBack("t1", "t2", "t3")
}

// The view's rename is none on the disk its journal names while a folder's job of that disk takes it back: Shows/D
// holds a file on t1, t2 and t3; the view renames it to Shows/E on all three, t1 the disk its journal names, then t3
// is lost and the passes decide t1's and t2's moves, t3's folder's job queued; t1 is lost, and a user renames t2's
// folder back to Shows/D directly, which a pass decides: t1 gets its folder's job, Shows/E to Shows/D, and t3's is
// carried back. t1 back, a pass finds no rename of its own there, its folder at Shows/E where its entries record it,
// and the view's rename, which t3 missed by the catalog's entries, would read as made on t1 and missed by the others
// (viewFolderMoves): it waits for t1's job, which takes the folder back to Shows/D (takesBack, "back-carried"; ViewBack
// in ViewNames.tla). Before, the pass decided the view's rename again on t1, undoing the user's rename back.
func TestAViewsRenameIsNoneOnItsOwnDiskWhileAJobThereTakesItBack(t *testing.T) {
	b := renamedThenAway(t, []string{"t1", "t2", "t3"}, "t3")
	if open := b.openViewOps(); len(open) != 1 || open[0].Disk != "t1" {
		t.Fatalf("the view's rename is not the one open, journaled on t1: %+v", open)
	}
	b.gone[b.dirs["t1"]] = true
	b.rename("t2", "Shows/E", "Shows/D")
	b.passes(2)
	if got := b.filesOf(); got != "Shows/D/e1.mkv" {
		t.Fatalf("the user's rename back is not decided: %q", got)
	}
	for _, id := range []string{"t1", "t3"} {
		if n := b.count("SELECT count(*) FROM jobs WHERE kind = 'rename' AND dst_disk = ? AND payload = ?", id,
			`{"from_b64":"U2hvd3MvRQ==","to_b64":"U2hvd3MvRA=="}`); n != 1 {
			t.Fatalf("%s has %d folder's jobs from Shows/E to Shows/D", id, n)
		}
	}
	delete(b.gone, b.dirs["t1"])
	b.passes(1)
	if got := b.filesOf(); got != "Shows/D/e1.mkv" {
		t.Errorf("the pass with t1 back took the view's rename again: %q", got)
	}
	delete(b.gone, b.dirs["t3"])
	b.passes(6)
	b.carriedBack("t1", "t2", "t3")
}
