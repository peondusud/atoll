package jobs

import "testing"

func TestAViewSaveNeverWaitsForAFileMovedElsewhere(t *testing.T) {
	const saved, edited = "saved through the view", "edited on t3"
	for _, tc := range []struct {
		name, to string
		again    bool
	}{
		{"to another name", "Films/z.mkv", false},
		{"to the name the save came from", "Films/h.mkv.save", false},
		{"to the name both saves came from", "Films/h.mkv.save", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, "rest.mkv", "the rest")
				b.write(id, "Films/k.mkv", "kept")
				b.write(id, "Shows/k.mkv", "kept too")
				b.write(id, "Films/g.mkv", "film g")
				b.write(id, "Films/h.mkv", "the film h")
				b.write(id, "Shows/g.mkv", "a show")
			}
			b.scan(true)
			settlesThroughView(t, b)
			pastTick()
			b.rename("t3", "Films/g.mkv", "Shows/g.mkv")
			pastTick()
			b.pass()
			pastTick()
			if err := b.gatedView().Rename(t.Context(), "Shows/g.mkv", "Films/h.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			if tc.again {
				saveThroughView(t, b, "t2", "Films/h.mkv", "saved a first time")
				pastTick()
			}
			saveThroughView(t, b, "t2", "Films/h.mkv", saved)
			pastTick()
			b.write("t3", "Films/h.mkv", edited)
			b.rename("t2", "Shows/g.mkv", tc.to)
			pastTick()
			restsAsTheDaemon(t, b)

			if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('Films/h.mkv' AS BLOB) AND f.state = 'conflict' AND c.state = 'ok'"); n != 2 {
				t.Errorf("%d versions in conflict at Films/h.mkv, want the save and the edit: %s", n, b.filesLine())
			}
			for id, want := range map[string]string{"t2": saved, "t3": edited} {
				if got := b.readMedia(id, "Films/h.mkv"); got != want {
					t.Errorf("%s holds %q at Films/h.mkv, want %q", id, got, want)
				}
			}
			if got := b.readMedia("t2", tc.to); got != "a show" {
				t.Errorf("t2 holds %q at %s", got, tc.to)
			}
		})
	}
}
