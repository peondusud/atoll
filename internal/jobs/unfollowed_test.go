package jobs

import (
	"testing"
	"time"
)

func TestAFilmAtollCarriesWithAFolderItDoesNotFollow(t *testing.T) {
	carried := func(t *testing.T, elsewhere bool) *bench {
		t.Helper()
		b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
		b.write("t1", "A/h.mkv", "h")
		b.write("t2", "A/h.mkv", "h")
		b.scan(true)
		b.passesLater(2)
		pastTick()
		b.gone[b.dirs["t2"]] = true
		b.rename("t1", "A", "D")
		b.passesLater(2)
		pastTick()
		b.write("t2", "A/g.mkv", "a new film")
		if elsewhere {
			b.write("t3", "A/g.mkv", "a new film")
			b.passesLater(1)
		}
		delete(b.gone, b.dirs["t2"])
		b.scan(true)
		return b
	}
	t.Run("alone there, it goes with the folder", func(t *testing.T) {
		b := carried(t, false)
		out := b.passNames("t2")
		if outcomeOf(out, KindFolder, "A") != OutcomeRenamed {
			t.Fatalf("the folder: %+v", out.Operations)
		}
		for range 4 {
			names := out.Again["t2"]
			if len(names) == 0 {
				break
			}
			b.now += int64(time.Minute)
			out = b.passNames("t2", names...)
		}
		b.passNames("t1")
		if got := b.readMedia("t2", "D/g.mkv"); got != "a new film" || b.holders("D/g.mkv") == "" {
			t.Errorf("t2 holds %q, the film on %q, at its old name on %q", got, b.holders("D/g.mkv"), b.holders("A/g.mkv"))
		}
	})
	t.Run("its other copies at their name, it comes back to it", func(t *testing.T) {
		b := carried(t, true)
		for range 4 {
			b.pass()
		}
		for _, id := range []string{"t1", "t2", "t3"} {
			if got := b.readMedia(id, "D/g.mkv"); got != "absent" {
				t.Errorf("%s holds %q at a name nobody gave", id, got)
			}
		}
		if b.readMedia("t3", "A/g.mkv") != "a new film" || b.readMedia("t2", "D/h.mkv") != "h" {
			t.Errorf("the films are on %s and %s", b.holders("A/g.mkv"), b.holders("D/h.mkv"))
		}
	})
}
