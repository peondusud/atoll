package jobs

import (
	"fmt"
	"testing"
)

func midPassBench(t *testing.T, rules string) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n"+rules, "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
	}
	return b
}

func TestADeletionThroughTheViewStandsWhileItsDiskIsAway(t *testing.T) {
	const film, before, after = "Films/h.mkv", "Shows/B/g.mkv", "Shows/C/g.mkv"
	for _, form := range []string{"back", "taken out", "nothing takes its name"} {
		t.Run(form, func(t *testing.T) {
			b := midPassBench(t, "replicas = 0\n[deletes]\ndirect = \"propagate\"\n")
			b.write("t2", film, "film h")
			b.write("t1", before, "episode")
			pastTick()
			b.write("t3", before, "episode")
			b.scan(true)
			b.passesLater(2)
			b.realClock()
			actThroughView(t, b, viewAct{"Shows/B", "Shows/C"}, viewAct{after, ""})
			pastTick()
			b.passesLater(1)
			b.realClock()
			want := map[string]string{after: "absent"}
			if form != "nothing takes its name" {
				actThroughView(t, b, viewAct{film, after})
				want[after] = "film h"
			}
			b.gone = map[string]bool{b.dirs["t1"]: true}
			b.passesLater(4)
			if form == "taken out" {
				b.withoutDisk("t1")
				restsAsTheDaemon(t, b, "t1")
			} else {
				b.gone = map[string]bool{}
				restsAsTheDaemon(t, b)
			}
			for _, id := range []string{"t2", "t3"} {
				if got := b.readMedia(id, after); got != "absent" && got != want[after] {
					t.Errorf("%s holds %q at C/g, where the view deleted the episode", id, got)
				}
			}
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
				t.Errorf("%d files in conflict: %s", n, b.filesLine())
			}
		})
	}
}

func TestAFileSavedThenRenamedOntoAnotherThroughTheView(t *testing.T) {
	const film, before, after = "Films/g.mkv", "Shows/A/g.mkv", "Shows/C/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, pass := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%t", direct, pass), func(t *testing.T) {
				b := midPassBench(t, "replicas = 1\n[deletes]\ndirect = \""+direct+"\"\n")
				b.write("t3", before, "episode")
				pastTick()
				b.write("t1", before, "episode")
				b.write("t1", film, "film g")
				pastTick()
				b.write("t3", film, "film g")
				b.scan(true)
				b.passesLater(2)
				b.realClock()
				actThroughView(t, b, viewAct{"Shows/A", "Shows/C"})
				pastTick()
				saveThroughView(t, b, "t2", film, "film g, saved")
				if pass {
					b.pass()
				}
				b.realClock()
				actThroughView(t, b, viewAct{film, after})
				restsAsTheDaemon(t, b)
				held := 0
				for _, id := range b.ids() {
					switch got := b.readMedia(id, after); got {
					case "absent":
					case "film g, saved":
						held++
					default:
						t.Errorf("%s holds %q at C/g, not what the view's user saved", id, got)
					}
				}
				if held != 2 {
					t.Errorf("%d disks hold what the view's user saved, not 2: %s", held, b.filesLine())
				}
				if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
					t.Errorf("%d files in conflict: %s", n, b.filesLine())
				}
			})
		}
	}
}
