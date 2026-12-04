//go:build flaws

package jobs

import "testing"

// Flaw 38 of conformance/models/README.md, observation 6 found on 2026-12-04 by ViewNames.tla's ViewNamesKept and
// confirmed in the code the same day, open: a folder's rename back through the view, refused by a disk a user took
// its name on. Shows/D on t1 with a file, and on t2 with another, t2's own. The view renames Shows/D to Shows/E on both
// disks, then back: t1 renames it back, and atoll mount stops before t2's turn, where a user made Shows/D again
// meanwhile, with a file; t1 is lost. t2's walk finds its folder moved from Shows/D to Shows/E and decides that move
// while the rename back is planned on t1, giving t1 the rename's job. In the code, unlike the model, t1's folder stays
// at Shows/D, where the rename back put it, and every file opens at its name; but an empty Shows/E is left on t2, its
// copy gone back to Shows/D, and neither rename is ever taken in. Nothing is lost. It fails until the maintainer's
// remedy is in. The remedy chosen on 2026-12-04, "holders-wait" with "follow-copy", built that day, hid t2's file from
// the view for good and left the user's unrecorded (conformance/models/README.md, flaw 38): the view is checked too.
func TestFlawAFolderRenameBackThroughTheViewRefusedByADiskAUserTookItsNameOn(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.write("t2", "Shows/D/f.mkv", "t2's own")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.write("t2", "Shows/D/g.mkv", "made again")
	b.fail[b.dirs["t2"]] = func(string, string) error {
		if b.exists("t1", "media/Shows/D") {
			panic(errStopped) //nolint:forbidigo // what stands for kill -9
		}
		return nil
	}
	b.stopped(func() { _ = w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer) })
	b.fail[b.dirs["t2"]] = nil
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/E/f.mkv") || len(b.openViewOps()) != 2 {
		t.Fatalf("the rename back is not made on t1 alone and left planned: %+v", b.openViewOps())
	}
	b.gone[b.dirs["t1"]] = true
	b.passes(3)
	b.gone[b.dirs["t1"]] = false
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(8)
	if !b.exists("t1", "media/Shows/D/x.mkv") || b.exists("t1", "media/Shows/E") {
		t.Errorf("t1's folder is not at Shows/D, where the rename back put it: %s", b.filesOf())
	}
	if got, want := b.filesOf(), "Other/k.mkv, Shows/D/f.mkv, Shows/D/g.mkv, Shows/D/x.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	for _, path := range []string{"Shows/D/f.mkv", "Shows/D/g.mkv", "Shows/D/x.mkv"} {
		if n, err := b.viewOf().Tree().Lookup(t.Context(), path); err != nil || n == nil {
			t.Errorf("the view presents nothing at %s (%v)", path, err)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}
