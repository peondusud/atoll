package jobs

import (
	"fmt"
	"testing"
)

// A film saved through the view on t1, which held no copy of it, its old copy on t3 then moved directly onto another
// file's name: the passes follow the move, the film's rows going to that name, and leave the save at the film's name, a
// file of its own whose change, the file made again, is left to the next pass. That pass comes at once, decides the
// save and makes its replica (specs.md §15.12, "next pass at once", flaw 120). Before, the modification of the film found
// no changed copy of its own left and counted the film's change decided: the passes came to rest, and the save waited
// for the rescan, in one copy (the random test of the passes, seed 80349).
func TestAChangeAFileLeftAtItsNameAsItWasRenamedGoesOnAtOnce(t *testing.T) {
	for _, form := range []string{"t2 kept", "t2 retired"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Shows/B/h.mkv", "film Shows/B/h")
			}
			b.write("t2", "Films/h.mkv", "film Films/h")
			b.write("t3", "Films/h.mkv", "film Films/h")
			b.passesLater(2)
			pastTick()
			saveWithout(t, b, "", "t1", "Films/h.mkv", "saved 1 Films/h")
			pastTick()
			b.rename("t3", "Films/h.mkv", "Shows/B/h.mkv")
			b.passesLater(1)
			var lost []string
			if form == "t2 retired" {
				b.neverReadAgain("retired", "t2")
				lost = []string{"t2"}
			}
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			restsAsTheDaemon(t, b, lost...)
			held := 0
			for _, id := range []string{"t1", "t2", "t3"} {
				if b.readMedia(id, "Films/h.mkv") == "saved 1 Films/h" {
					held++
				}
			}
			if held == 0 {
				t.Errorf("the save is on no disk: %s", b.filesLine())
			}
		})
	}
}
