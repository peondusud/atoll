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

func TestAFilmRenamedThenCopiedOverWithItsDatesWhoseDiskIsUnpluggedIsAModification(t *testing.T) {
	const old = "the old film"
	for _, c := range []struct{ name, text string }{{"another size", "a newer film, longer"}, {"the same size", "the new film"}} {
		t.Run(c.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
			b.write("t2", "B/h.mkv", old)
			b.write("t3", "B/h.mkv", old)
			b.write("t1", "A/h.mkv", "another film")
			b.write("t3", "A/h.mkv", "another film")
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.remove("t1", "A/h.mkv")
			b.rename("t2", "B/h.mkv", "A/h.mkv")
			b.remove("t3", "A/h.mkv")
			b.rename("t3", "B/h.mkv", "A/h.mkv")
			b.copyWithItsDates("A/h.mkv", c.text, "t2", "t3")
			b.passesLater(3)
			if got := b.holders("A/h.mkv"); got != "t2:user:ok t3:user:ok" {
				t.Fatalf("the film once its rename is followed: %s", got)
			}
			b.gone[b.dirs["t2"]] = true
			b.passesLater(1)
			delete(b.gone, b.dirs["t2"])
			b.passesLater(3)
			b.inNoConflict()
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "A/h.mkv"); got != c.text {
					t.Errorf("%s holds %q, the film on %s", id, got, b.holders("A/h.mkv"))
				}
			}
		})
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
