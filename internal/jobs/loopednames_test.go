package jobs

import "testing"

func TestFilmsMovedOntoOneAnothersNamesWaitForNoLoop(t *testing.T) {
	const g, h, k, x = "A/g.mkv", "A/h.mkv", "A/k.mkv", "B/x.mkv"
	for _, c := range []struct {
		name           string
		saved, away    bool
		chain          bool
		onT1, onT2, t3 map[string]string
	}{
		{
			name: "the third changed directly",
			onT1: map[string]string{h: "film g", x: "film h"}, onT2: map[string]string{h: "film g", x: "the new x"}, t3: map[string]string{h: "film g", x: "film g"},
		},
		{
			name: "the third saved through the view", saved: true,
			onT1: map[string]string{h: "film g", x: "film h"}, onT2: map[string]string{h: "film g", x: "the new x"}, t3: map[string]string{h: "film g", x: "film g"},
		},
		{
			name: "the third with no other copy left", away: true,
			onT1: map[string]string{h: "film g", x: "film h"}, onT2: map[string]string{h: "film g", x: "the new x"}, t3: map[string]string{h: "film g", x: "film g"},
		},
		{
			name: "one more between them", chain: true,
			onT1: map[string]string{h: "film g", k: "film h", x: "film k"}, onT2: map[string]string{h: "film g", k: "film h", x: "the new x"}, t3: map[string]string{h: "film g", k: "film h", x: "film g"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			besideTheRest(b)
			for _, id := range b.ids() {
				b.write(id, g, "film g")
				b.write(id, h, "film h")
				b.write(id, x, "film x")
				if c.chain {
					b.write(id, k, "film k")
				}
			}
			b.scan(true)
			b.passesLater(2)
			b.realClock()
			if c.saved {
				saveThroughView(t, b, "t2", x, "the new x")
			} else {
				b.write("t2", x, "the new x")
			}
			if c.chain {
				b.rename("t1", k, x)
				b.rename("t1", h, k)
			} else {
				b.rename("t1", h, x)
			}
			b.rename("t1", g, h)
			b.rename("t3", g, x)
			pastTick()
			b.realClock()
			if c.away {
				b.gone = map[string]bool{b.dirs["t2"]: true}
				b.passesLater(4)
				b.gone = map[string]bool{}
				b.realClock()
			}
			b.passesLater(8)
			if last := b.passesLater(2); len(last.Decisions)+len(last.Operations) > 0 {
				t.Errorf("a pass still decides %+v and does %+v", last.Decisions, last.Operations)
			}
			for id, want := range map[string]map[string]string{"t1": c.onT1, "t2": c.onT2, "t3": c.t3} {
				for _, name := range []string{g, h, k, x} {
					text, held := want[name]
					if !held {
						text = "absent"
					}
					if got := b.readMedia(id, name); got != text {
						t.Errorf("%s: %s = %q, want %q: %s", id, name, got, text, b.filesLine())
					}
				}
			}
			for name, want := range map[string]string{h: "ok", x: "conflict"} {
				if got := b.text("SELECT state FROM files WHERE lpath = CAST('" + name + "' AS BLOB)"); got != want {
					t.Errorf("%s is %s, want %s: %s", name, got, want, b.filesLine())
				}
			}
			if got := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('" + x + "' AS BLOB) AND c.old_lpath IS NULL"); got != 3 {
				t.Errorf("%d copies at %s, want 3: %s", got, x, b.filesLine())
			}
		})
	}
}
