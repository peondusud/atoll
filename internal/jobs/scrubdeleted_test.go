package jobs

import "testing"

func TestAScrubLeavesOutACopyWhoseDeletionWaits(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", "a film")
	}
	b.write("t1", "b.mkv", "another film")
	b.scan(true)
	b.realClock()
	pastTick()
	b.gone[b.dirs["t2"]] = true
	b.remove("t1", "a.mkv")
	b.passesLater(3)
	b.rot("t2", "a.mkv", "A FILM")
	delete(b.gone, b.dirs["t2"])
	b.now += int64(month)
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	if t2 := diskOf(out, "t2"); t2.Read != 0 || len(t2.Corrupt)+len(t2.Kept) > 0 {
		t.Errorf("a scrub of t2 finds %+v, want nothing of a film its user deleted", *t2)
	}
	b.passesLater(2)
	if b.exists("t2", "media/a.mkv") {
		t.Errorf("t2 still holds the film deleted: %s", b.filesLine())
	}
	if n := b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = 'a.mkv'"); n != 0 {
		t.Errorf("the catalog still has the film deleted: %s", b.filesLine())
	}
}
