package jobs

import (
	"fmt"
	"testing"
)

// A file moved directly on one disk onto the name of another file, whose only copy is on a disk that fails before a pass
// takes the move in, and which the view renamed away from that name there, or did not: the file whose copies all went with
// their disk goes, and the file moved takes its name, as the other disks follow (specs.md §15.12). Before, where the
// view had renamed the other file away, the one page of decisions that held both failed on the uniqueness of a path,
// and with it every pass, for good (found by the random test of the passes, seed 83283; a regression of this branch,
// never released: v0.1.1 left the file moved waiting, its name held, as flaw 134's remedy had not come).
func TestAFileMovedOntoTheNameOfOneGoneWithItsDiskTakesIt(t *testing.T) {
	for _, form := range []string{"view rename, a pass between", "view rename", "no view"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
			}
			b.write("t3", "Films/g.mkv", "film Films/g")
			b.write("t1", "Shows/B/g.mkv", "film Shows/B/g")
			b.write("t2", "Shows/B/g.mkv", "film Shows/B/g")
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.rename("t1", "Shows/B/g.mkv", "Films/g.mkv")
			if form != "no view" {
				w := b.gatedView()
				pastTick()
				b.realClock()
				if err := w.Rename(t.Context(), "Films/g.mkv", "Shows/B/h.mkv", false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
			}
			if form == "view rename, a pass between" {
				b.pass()
			}
			b.neverReadAgain("failed", "t3")
			restsAsTheDaemon(t, b, "t3")
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "Films/g.mkv"); got != "film Shows/B/g" {
					t.Errorf("%s holds %q at Films/g.mkv: %s", id, got, b.filesLine())
				}
			}
			if n := b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = 'Shows/B/g.mkv'"); n != 0 {
				t.Errorf("the file moved keeps its first name: %s", b.filesLine())
			}
		})
	}
}
