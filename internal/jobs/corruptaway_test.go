package jobs

import "testing"

func TestTheDeletionOfAHealthyCopyIsThatOfACorruptFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		away    bool
		removed []string
		stays   bool
	}{
		{"a healthy copy, the corrupt one away", true, []string{"t1"}, false},
		{"both healthy copies, the corrupt one away", true, []string{"t1", "t2"}, false},
		{"a healthy copy, every disk there", false, []string{"t1"}, false},
		{"the corrupt copy alone", false, []string{"t3"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 2, map[string][]string{"a.mkv": {"t1", "t2", "t3"}})
			b.now += month.Nanoseconds()
			b.gone[b.dirs["t1"]], b.gone[b.dirs["t2"]] = true, true
			b.rot("t3", "a.mkv", "FILM a.mkv")
			pastTick()
			b.scrub(ScrubOptions{Apply: true, Quarantine: true})
			delete(b.gone, b.dirs["t1"])
			delete(b.gone, b.dirs["t2"])
			if state := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = 'a.mkv'"); state != "corrupt" {
				t.Fatalf("the file is %s", state)
			}
			if tc.away {
				b.gone[b.dirs["t3"]] = true
			}
			b.passesLater(1)
			pastTick()
			for _, id := range tc.removed {
				b.remove(id, "a.mkv")
			}
			pastTick()
			b.passesLater(3)
			delete(b.gone, b.dirs["t3"])
			b.passesLater(3)
			want := "absent"
			if tc.stays {
				want = "film a.mkv"
			}
			for _, id := range []string{"t1", "t2", "t3"} {
				if got := b.readMedia(id, "a.mkv"); got != want {
					t.Errorf("%s: %q, want %q", id, got, want)
				}
			}
		})
	}
}
