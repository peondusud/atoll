package jobs

import (
	"fmt"
	"testing"
)

func TestASaveThroughTheViewLeftWithNoRowIsTakenInAtOnce(t *testing.T) {
	const ag, ah, bg, fg = "Shows/A/g.mkv", "Shows/A/h.mkv", "Shows/B/g.mkv", "Films/g.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	besideTheRest(b)
	for _, id := range b.ids() {
		for _, name := range []string{ag, ah, bg, fg} {
			b.write(id, name, "film "+name)
		}
	}
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.realClock()

	b.rename("t3", bg, fg)
	pastTick()
	b.passesLater(2)
	pastTick()
	saveThroughView(t, b, "t3", bg, "a save")
	pastTick()
	b.rename("t2", ah, bg)
	pastTick()
	b.rename("t3", ah, ag)
	pastTick()

	restsAsTheDaemon(t, b)
	holds(t, b, bg, everywhere(b, "a save"), 0)
	holds(t, b, ag, everywhere(b, "film "+ah), 0)
}

func TestASaveAtANameAFileTookAndLeftIsTakenInAtOnce(t *testing.T) {
	const g, h, moved = "Films/g.mkv", "Films/h.mkv", "Shows/A/g.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	besideTheRest(b)
	for _, id := range b.ids() {
		b.write(id, g, "film g")
		b.mkdir(id, "Shows/A")
	}
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.realClock()

	b.rename("t1", g, moved)
	pastTick()
	saveThroughView(t, b, "t1", h, "a save")
	pastTick()
	b.rename("t2", g, h)
	pastTick()
	b.gone = map[string]bool{b.dirs["t1"]: true}
	b.passesLater(3)
	b.gone = map[string]bool{}

	restsAsTheDaemon(t, b)
	holds(t, b, h, everywhere(b, "a save"), 0)
	holds(t, b, moved, everywhere(b, "film g"), 0)
}

func TestACopyMadeGivesAFileThatWaitsItsNameAtOnce(t *testing.T) {
	const f, h, g = "Films/g.mkv", "Shows/A/h.mkv", "Shows/B/g.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	besideTheRest(b)
	for _, at := range []struct {
		id    string
		names []string
	}{{"t1", []string{f, h, g}}, {"t2", []string{f, h}}, {"t3", []string{h, g}}} {
		for _, name := range at.names {
			b.write(at.id, name, "film "+name)
		}
	}
	b.mkdir("t2", "Shows/B")
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.realClock()

	b.rename("t3", g, h)
	pastTick()
	b.passesLater(1)
	b.rename("t2", h, g)
	pastTick()
	b.rename("t1", f, g)
	pastTick()
	b.passesLater(2)
	b.neverReadAgain("failed", "t2")
	restsAsTheDaemon(t, b, "t2")
	holds(t, b, h, everywhere(b, "film "+g), 1)
	holds(t, b, g, map[string]string{"t1": "film " + f, "t2": "film " + h, "t3": "film " + h}, 1)
}

func TestASaveAtTheNameAnotherSaveWasMadeUnderIsTakenIn(t *testing.T) {
	const name = "Shows/A/h.mkv"
	for _, other := range []string{name + ".save", "Shows/A/k.mkv"} {
		for _, replicas := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s, %d replicas", other, replicas), func(t *testing.T) {
				b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n", replicas), "t1", "t2", "t3")
				besideTheRest(b)
				for _, id := range b.ids() {
					b.write(id, name, "film h")
				}
				b.scan(true)
				b.passesLater(2)
				pastTick()
				b.realClock()
				saveThroughView(t, b, "t1", name, "made on t1")
				pastTick()
				saveThroughView(t, b, "t3", other, "made through the view")
				pastTick()
				b.rename("t1", name, other)
				pastTick()
				restsAsTheDaemon(t, b)
				b.passesLater(2)
				if got := b.text("SELECT state FROM files WHERE lpath = CAST('" + other + "' AS BLOB)"); got != "conflict" {
					t.Errorf("%s is %q, not in conflict: %s", other, got, b.filesLine())
				}
				if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.disk_id IN ('t1', 't3')", other); n != 2 {
					t.Errorf("%d of the two versions have a row: %s", n, b.filesLine())
				}
				if t1, t3 := b.readMedia("t1", other), b.readMedia("t3", other); t1 != "made on t1" || t3 != "made through the view" {
					t.Errorf("t1 holds %q and t3 %q", t1, t3)
				}
			})
		}
	}
}
