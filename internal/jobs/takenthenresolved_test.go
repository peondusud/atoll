package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAFilmWaitingForTheNameOfAFileInConflictGoesOnOnceItIsResolved(t *testing.T) {
	ids := []string{"t1", "t2", "t3"}
	for _, keep := range ids {
		t.Run(keep, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", ids...)
			for _, id := range ids {
				for _, name := range []string{"T/k", "F/g", "S/h", "Rest/0", "Rest/1", "Rest/2"} {
					b.write(id, name, "film "+name)
				}
			}
			b.scan(true)
			passes := func(n int) *Outcome {
				var last *Outcome
				for range n {
					b.realClock()
					b.now += settleNS + 60_000_000_000
					last = b.pass()
				}
				return last
			}
			at := func(name string) []string {
				var held []string
				for _, id := range ids {
					text, err := os.ReadFile(filepath.Join(b.dirs[id], "media", name))
					if err == nil && !slices.Contains(held, string(text)) {
						held = append(held, string(text))
					}
				}
				return held
			}
			passes(1)
			b.rename("t2", "T/k", "F/g")
			b.rename("t1", "S/h", "F/g")
			b.write("t1", "F/g", "edited on t1")
			b.rename("t3", "F/g", "T/z")
			b.write("t3", "S/h", "edited on t3, longer")

			waits := passes(4)
			if len(waits.Decisions) != 1 || waits.Decisions[0].Kind != "path-taken" || waits.Decisions[0].Path != "T/k" {
				t.Fatalf("the film does not wait: %+v", waits.Decisions)
			}
			if got := at("T/k"); !slices.Equal(got, []string{"film T/k"}) {
				t.Errorf("T/k while it waits: %q", got)
			}

			b.resolve("F/g", keep)
			if last := passes(5); len(last.Decisions)+len(last.Operations) != 0 {
				t.Errorf("once resolved, a pass still has %+v %+v", last.Decisions, last.Operations)
			}
			if got := at("F/g"); !slices.Contains(got, "film T/k") || len(got) != 2 {
				t.Errorf("F/g once resolved: %q", got)
			}
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict' AND CAST(lpath AS TEXT) = 'F/g'"); n != 1 {
				t.Errorf("%d files in conflict at F/g", n)
			}

			b.resolve("F/g", "t2")
			if last := passes(5); len(last.Decisions)+len(last.Operations) != 0 {
				t.Errorf("resolved again, a pass still has %+v %+v", last.Decisions, last.Operations)
			}
			if got := at("F/g"); !slices.Equal(got, []string{"film T/k"}) {
				t.Errorf("F/g in the end: %q", got)
			}
			if got := at("T/k"); len(got) != 0 {
				t.Errorf("T/k in the end: %q", got)
			}
			if got := at("T/z"); !slices.Equal(got, []string{"film F/g"}) {
				t.Errorf("T/z in the end: %q", got)
			}
		})
	}
}
