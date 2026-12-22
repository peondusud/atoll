package jobs

import (
	"fmt"
	"testing"
)

// A film renamed through the view away from its name, then a folder renamed through the view and a film below it renamed
// onto that freed name, all on the disk the view presents them from, which fails before a pass takes the last two in.
// The first rename moved the first film, by the inode its journal names, which that film's row holds: it takes the film
// that came to its old name since nowhere, and that film is presented, and settles, at the name it came to (as for
// flaw 159, the maintainer's remedy of 2026-12-22, "by the inode"). Before, the view presented the second film where
// the first went, and the passes decided it path-taken there, for good (the random test of the passes, seed 144564,
// reduced; a regression of this branch, never released). In both forms, the disk failed or retired.
func TestAViewRenameAwayFromANameTakesNoFileRenamedThereSince(t *testing.T) {
	const fh, sag, sah, sbh = "Films/h.mkv", "Shows/A/g.mkv", "Shows/A/h.mkv", "Shows/B/h.mkv"
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			rules := "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"propagate\"\n"
			b := newBenchWith(t, rules, "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				for _, n := range []string{fh, sag, sah, sbh} {
					b.write(id, n, "film "+n)
				}
			}
			b.scan(true)
			b.passesLater(2)
			saveThroughView(t, b, "t3", sah, "saved "+sah)
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), fh, sah+".save", false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.passesLater(1)
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), "Shows/B", "Shows/C", false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), "Shows/C/h.mkv", fh, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.passesLater(1)
			b.gone = map[string]bool{b.dirs["t1"]: true}
			b.passesLater(1)
			b.takeOut("t1", how)
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.asTheDaemon(t)
			if out := b.passesLater(1); len(out.Decisions) != 0 {
				t.Errorf("a whole pass after the daemon's still decides %+v", out.Decisions)
			}
			for _, id := range []string{"t2", "t3"} {
				if got, want := b.readMedia(id, fh), "film "+sbh; got != want {
					t.Errorf("%s: %s = %q, want %q", id, fh, got, want)
				}
				if got, want := b.readMedia(id, sah+".save"), "film "+fh; got != want {
					t.Errorf("%s: %s = %q, want %q", id, sah+".save", got, want)
				}
			}
		})
	}
}
