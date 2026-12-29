package jobs

import "testing"

func TestAFilmWaitsForANameItsFileKeepsOnceADiskIsLost(t *testing.T) {
	for _, state := range []string{"failed", "retired"} {
		t.Run(state, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 1, map[string][]string{"A/h.mkv": {"t2", "t3"}, "B/h.mkv": {"t1", "t2", "t3"}})
			renamedThroughView(t, b, "B", "C", "t3")
			saveThroughView(t, b, "t3", "C/h.mkv", "saved through the view")
			b.mkdir("t2", "B")
			b.rename("t2", "A/h.mkv", "B/h.mkv")
			b.passesLater(1)
			b.neverReadAgain(state, "t1")
			b.passesLater(6)
			for _, id := range []string{"t2", "t3"} {
				for file, text := range map[string]string{"A/h.mkv": "absent", "B/h.mkv": "film A/h.mkv", "C/h.mkv": "saved through the view"} {
					if got := b.readMedia(id, file); got != text {
						t.Errorf("%s holds %q at %s, want %q", id, got, file, text)
					}
				}
			}
			b.settledView()
		})
	}
}
