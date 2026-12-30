package jobs

import (
	"fmt"
	"testing"
)

func TestAReleaseReplacedOnAnAlmostEmptyCacheAsksNothing(t *testing.T) {
	for _, c := range []struct {
		name     string
		replaced int
		held     bool
	}{{"one film", 1, false}, {"two films", 2, false}, {"a library rewritten", 12, true}} {
		t.Run(c.name, func(t *testing.T) {
			b := cacheBench(t, "replicas = 1\n[cache]\nenabled = true\nmin_age = \"168h\"\n[modifies.mass_guard]\nfiles = 100\npercent = \"5%\"\nwindow = \"10m\"\n[modifies.day_guard]\nfiles = 1000\npercent = \"10%\"\nwindow = \"24h\"\n")
			for i := range 60 {
				b.write("t1", fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
			}
			b.scan(true)
			b.pass()
			pastTick()
			for i := range c.replaced {
				saveThroughView(t, b, "c", fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("a better release %d", i))
			}
			held := false
			for range 3 {
				b.now += 700_000_000_000
				out := b.pass()
				held = held || out.Held
			}
			if held != c.held {
				t.Errorf("held %v, want %v", held, c.held)
			}
			if n := b.count("SELECT count(*) FROM files WHERE state NOT IN ('ok', 'pending')"); n != 0 && !c.held {
				t.Errorf("%d files are not right: %s", n, b.text("SELECT group_concat(CAST(lpath AS TEXT)||' '||state) FROM files WHERE state <> 'ok'"))
			}
		})
	}
}
