package jobs

import "testing"

func TestASaveOverAFileALostDiskHeldAtAnotherNameIsAFileOfItsOwn(t *testing.T) {
	for _, state := range []string{"retired", "failed"} {
		for _, over := range []bool{false, true} {
			t.Run(map[bool]string{false: "moved aside, ", true: "moved over, "}[over]+state, func(t *testing.T) {
				b := actsBench(t, "propagate")
				b.write("t1", "Films/h.mkv", "film Fh")
				b.write("t2", "Films/h.mkv", "film Fh")
				b.write("t3", "Films/h.mkv", "film Fh")
				b.scan(true)
				b.passesLater(2)
				b.realClock()
				b.rename("t3", "A/g.mkv", "Films/h.mkv")
				b.passLater()
				b.passLater()
				b.realClock()
				if !over {
					b.rename("t1", "A/g.mkv", "B/x.mkv")
				}
				b.rename("t1", "B/g.mkv", "A/g.mkv")
				saveThroughView(t, b, "t3", "A/g.mkv", "saved")
				b.passLater()
				b.neverReadAgain(state, "t1")
				b.passesLater(6)
				if left := b.openViewOps(); len(left) > 0 {
					t.Errorf("standing: %+v", left)
				}
				for _, id := range []string{"t2", "t3"} {
					for name, want := range map[string]string{"A/g.mkv": "saved", "Films/h.mkv": "film A/g", "B/g.mkv": "the film B/g"} {
						if got := b.readMedia(id, name); got != want {
							t.Errorf("%s holds %q at %s, want %q", id, got, name, want)
						}
					}
				}
				if n := b.count("SELECT COUNT(*) FROM files WHERE state = 'conflict'"); n != 0 {
					t.Errorf("%d files in conflict", n)
				}
			})
		}
	}
}
