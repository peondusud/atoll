package jobs

import (
	"fmt"
	"testing"
)

func TestAReleaseReplacedOnADiskJustAddedAsksNothing(t *testing.T) {
	for _, c := range []struct {
		name     string
		replaced int
		held     bool
	}{{"one film", 1, false}, {"two films", 2, false}, {"every film there", 12, true}} {
		t.Run(c.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"10m\"\nreplicas = 1\n[modifies.mass_guard]\nfiles = 100\npercent = \"5%\"\nwindow = \"10m\"\n", "t1", "t2", "t3")
			for i := range 60 {
				b.write("t1", fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				b.write("t2", fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
			}
			for i := range 12 {
				b.write("t3", fmt.Sprintf("New/%d.mkv", i), fmt.Sprintf("new %d", i))
			}
			b.scan(true)
			b.passesLater(2)
			pastTick()
			for i := range c.replaced {
				b.write("t3", fmt.Sprintf("New/%d.mkv", i), fmt.Sprintf("a better release %d", i))
			}
			held := false
			for range 3 {
				held = b.passesLater(1).Held || held
			}
			if held != c.held {
				t.Errorf("held %v, want %v", held, c.held)
			}
		})
	}
}
