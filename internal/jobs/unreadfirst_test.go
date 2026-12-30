package jobs

import "testing"

func TestAVersionNothingReadIsKeptWhenAnotherOfItsSizeIsChanged(t *testing.T) {
	for _, tc := range []struct {
		name  string
		moved bool
	}{
		{"first seen with its file", false},
		{"saved anew on another disk", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 0, map[string][]string{"A/k.mkv": {"t3"}})
			if tc.moved {
				b.write("t3", "A/g.mkv", "film A/g.mkv")
				b.passesLater(1)
				b.remove("t3", "A/g.mkv")
			}
			b.write("t1", "A/g.mkv", "version 3")
			b.passesLater(2)
			look := func() {
				b.looksAt(Scope{"t1": Whole, "t2": lookingAt("A/g.mkv")})
			}
			b.gone[b.dirs["t1"]] = true
			b.write("t2", "A/g.mkv", "version 5")
			look()
			pastTick()
			b.write("t2", "A/g.mkv", "version 6 xxxxxxx")
			look()
			b.passesLater(1)
			delete(b.gone, b.dirs["t1"])
			b.passesLater(3)
			if kept, last := b.readMedia("t1", "A/g.mkv"), b.readMedia("t2", "A/g.mkv"); kept != "version 3" || last != "version 6 xxxxxxx" {
				t.Errorf("t1 %q, t2 %q", kept, last)
			}
			if state := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = 'A/g.mkv'"); state != "conflict" {
				t.Errorf("the file is %s", state)
			}
		})
	}
}
