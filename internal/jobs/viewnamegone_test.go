package jobs

import "testing"

func TestASaveKeepsItsLastNameOnceTheDiskOfTheFilmReplacedIsBack(t *testing.T) {
	b := benchOnTheKernelsClock(t, "propagate", 1, map[string][]string{"A/g.mkv": {"t1", "t2"}, "A/h.mkv": {"t1", "t3"}, "A/k.mkv": {"t1", "t2", "t3"}})
	renamedThroughView(t, b, "A", "B", "")
	renamedThroughView(t, b, "B/h.mkv", "B/g.mkv", "")
	renamedThroughView(t, b, "B/g.mkv", "B/h.mkv", "")
	saveThroughView(t, b, "t3", "B/h.mkv", "saved through the view")
	renamedThroughView(t, b, "B/h.mkv", "B/g.mkv", "")
	b.gone[b.dirs["t2"]] = true
	b.passesLater(2)
	delete(b.gone, b.dirs["t2"])
	b.passesLater(6)
	b.wantOnEach([]string{"t1", "t3"}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent", "B/g.mkv": "saved through the view", "B/h.mkv": "absent"})
	b.settledView()
}

func TestANewFileKeepsItsNameOnceTheFilmReplacedThereIsBack(t *testing.T) {
	b := benchOnTheKernelsClock(t, "propagate", 1, map[string][]string{"A/g.mkv": {"t2"}, "A/h.mkv": {"t1", "t3"}, "A/k.mkv": {"t1", "t2", "t3"}})
	renamedThroughView(t, b, "A", "B", "")
	renamedThroughView(t, b, "B/h.mkv", "B/g.mkv", "")
	renamedThroughView(t, b, "B/g.mkv", "B/h.mkv", "")
	unlinkedInView(t, b, "B/h.mkv")
	saveThroughView(t, b, "t3", "B/g.mkv", "saved through the view")
	b.gone[b.dirs["t2"]] = true
	b.passesLater(2)
	delete(b.gone, b.dirs["t2"])
	b.passesLater(6)
	b.wantOnEach([]string{"t1", "t3"}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent", "B/g.mkv": "saved through the view", "B/h.mkv": "absent"})
	b.settledView()
}

func TestAFilmGetsTheNameItWasRenamedOverOnceItsDiskIsLost(t *testing.T) {
	for _, state := range []string{"failed", "retired"} {
		t.Run(state, func(t *testing.T) {
			every := []string{"t1", "t2", "t3"}
			b := benchOnTheKernelsClock(t, "restore", 2, map[string][]string{"A/g.mkv": every, "A/h.mkv": every, "F/k.mkv": every})
			renamedThroughView(t, b, "A", "C", "")
			renamedThroughView(t, b, "C/h.mkv", "F/k.mkv", "")
			saveThroughView(t, b, "t1", "C/h.mkv", "saved through the view")
			renamedThroughView(t, b, "C/g.mkv", "C/h.mkv", "")
			b.neverReadAgain(state, "t1")
			b.passesLater(7)
			b.wantOnEach([]string{"t2", "t3"}, map[string]string{"C/g.mkv": "absent", "C/h.mkv": "film A/g.mkv", "F/k.mkv": "film A/h.mkv"})
			b.settledView()
		})
	}
}

func TestAFilmReplacedStaysGoneOnceTheFolderRenamedBeforeIsTakenIn(t *testing.T) {
	for _, state := range []string{"failed", "retired"} {
		t.Run(state, func(t *testing.T) {
			every := []string{"t1", "t2", "t3"}
			b := benchOnTheKernelsClock(t, "propagate", 2, map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/h.mkv": every, "F/k.mkv": every})
			renamedThroughView(t, b, "A", "C", "")
			saveThroughView(t, b, "t3", "C/g.mkv", "saved through the view")
			renamedThroughView(t, b, "C/g.mkv", "F/k.mkv", "")
			renamedThroughView(t, b, "C/h.mkv", "F/k.mkv", "")
			renamedThroughView(t, b, "F/k.mkv", "F/g.mkv", "")
			b.gone[b.dirs["t1"]] = true
			b.passesLater(2)
			b.neverReadAgain(state, "t1")
			b.passesLater(6)
			b.wantOnEach([]string{"t2", "t3"}, map[string]string{"C/g.mkv": "absent", "C/h.mkv": "absent", "F/k.mkv": "absent", "F/g.mkv": "film A/h.mkv"})
			b.settledView()
		})
	}
}

func (b *bench) wantOnEach(disks []string, want map[string]string) {
	b.t.Helper()
	for _, id := range disks {
		for file, text := range want {
			if got := b.readMedia(id, file); got != text {
				b.t.Errorf("%s holds %q at %s, want %q", id, got, file, text)
			}
		}
	}
}
