package jobs

import (
	"fmt"
	"testing"
)

// A film renamed through the view onto another's name, that other renamed onto the film's, a save through the view
// replacing what the film's old copy became on a third disk, which then fails for good: a pass decides the film
// modified, its copy on t1 replaced by the other file's, whose row a walk had marked gone before. The modification takes
// in that copy's look, so the copy is there, its mark of a copy gone with it; the replica of the film's new version
// comes in that pass (specs.md §15.4). Before, the mark stayed: the copy job refused that source, ended `changed`, and
// the passes came to rest with the film in one copy until the rescan (the random test of the passes, seed 84336).
func TestAModificationTakesInACopyItsWalkMarkedGoneAsThere(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		b.write(id, "Films/h.mkv", "film Films/h")
		b.write(id, "Shows/A/g.mkv", "film Shows/A/g")
		b.write(id, "Shows/B/g.mkv", "film Shows/B/g")
	}
	b.passesLater(2)
	pastTick()
	saveWithout(t, b, "", "t1", "Shows/B/g.mkv", "saved 1 Shows/B/g")
	b.passesLater(2)
	w := b.gatedView()
	pastTick()
	if err := w.Rename(t.Context(), "Films/h.mkv", "Shows/B/g.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	if err := w.Rename(t.Context(), "Shows/A/g.mkv", "Films/h.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	saveWithout(t, b, "", "t3", "Shows/B/g.mkv", "saved 2 Shows/B/g")
	b.passesLater(1)
	b.neverReadAgain("failed", "t3")
	if err := b.gatedView().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	restsAsTheDaemon(t, b, "t3")
	for _, id := range []string{"t1", "t2"} {
		if got := b.readMedia(id, "Films/h.mkv"); got != "film Shows/A/g" {
			t.Errorf("%s holds %q at Films/h.mkv: %s", id, got, b.filesLine())
		}
	}
}
