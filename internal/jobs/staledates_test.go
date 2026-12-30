package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAFilmCopiedOverWithItsDatesWhoseDiskIsUnpluggedBeforeAPassIsAModification(t *testing.T) {
	const old = "the old film"
	for _, c := range []struct{ name, text string }{{"another size", "a newer film, longer"}, {"the same size", "the new film"}} {
		for _, passes := range []int{1, 3} {
			t.Run(c.name, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
				b.write("t1", "A/g.mkv", old)
				b.scan(true)
				b.passesLater(2)
				b.wantOnEach(b.ids(), map[string]string{"A/g.mkv": old})
				pastTick()
				b.copyWithItsDates("A/g.mkv", c.text, "t2", "t1", "t3")
				b.gone[b.dirs["t2"]] = true
				b.passesLater(passes)
				delete(b.gone, b.dirs["t2"])
				b.passesLater(3)
				b.inNoConflict()
				b.wantOnEach(b.ids(), map[string]string{"A/g.mkv": c.text})
			})
		}
	}
}

func TestACopyThatMissedATouchStillHoldsItsFilm(t *testing.T) {
	const old = "the old film"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	b.write("t1", "A/g.mkv", old)
	b.scan(true)
	b.passesLater(2)
	b.gone[b.dirs["t2"]] = true
	pastTick()
	at := time.Unix(1_650_000_000, 0)
	for _, id := range []string{"t1", "t3"} {
		if err := os.Chtimes(filepath.Join(b.dirs[id], "media", "A", "g.mkv"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	b.passesLater(1)
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "stale" {
		t.Fatalf("the copy that missed the touch is %s", got)
	}
	pastTick()
	b.write("t1", "A/g.mkv", "a version its user writes meanwhile")
	b.passesLater(1)
	pastTick()
	b.write("t2", "A/g.mkv", "another, on the disk away")
	delete(b.gone, b.dirs["t2"])
	b.passesLater(2)
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Fatalf("two versions written each on its disk: the film is %s", got)
	}
}
