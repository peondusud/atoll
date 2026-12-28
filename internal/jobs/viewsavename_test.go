package jobs

import "testing"

func TestAFilmRenamedToTheNameItsSaveCameFromHasItsSaveReplicated(t *testing.T) {
	const film, name = "Shows/A/h.mkv", "Shows/A/h.mkv.save"
	for _, how := range []string{"deleted", "failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := threeFlawsBench(t, "propagate", 1, map[string][]string{film: {"t1", "t2", "t3"}})
			saveThroughView(t, b, "t3", film, "saved")
			b.rename("t2", film, name)
			pastTick()
			b.passesLater(2)
			b.realClock()
			b.remove("t1", name)
			if how == "deleted" {
				b.remove("t2", name)
			} else {
				b.neverReadAgain(how, "t2")
			}
			pastTick()
			theDaemonThenNothing(t, b)
			for _, id := range []string{"t1", "t3"} {
				if got := b.readMedia(id, name); got != "saved" {
					t.Errorf("%s holds %q at %s: %s", id, got, name, b.filesLine())
				}
			}
		})
	}
}
