package jobs

import "testing"

func TestAFilmMovedThenEditedInAFolderRenamedElsewhereGoesOnAtOnce(t *testing.T) {
	const g, k, h, to = "Shows/B/g.mkv", "Shows/B/k.mkv", "Shows/B/h.mkv", "Shows/A/h.mkv"
	directly := func(_ *testing.T, b *bench) {
		b.rename("t1", "Shows/B", "Shows/A")
		b.rename("t2", g, h)
	}
	for _, tc := range []struct {
		name, replicas string
		films          []string
		act            func(t *testing.T, b *bench)
		copies         int
	}{
		{"its folder renamed directly", "1", []string{g, k}, directly, 2},
		{"its folder renamed through the view", "1", []string{g}, func(t *testing.T, b *bench) {
			b.rename("t2", g, to)
			pastTick()
			actThroughView(t, b, viewAct{"Shows/B", "Shows/A"})
			pastTick()
			b.rename("t2", to, h)
		}, 2},
		{"no replica to make", "0", []string{g, k}, directly, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			everywhere := map[string][]string{g: {"t1", "t2", "t3"}, k: {"t1", "t2", "t3"}}
			b := filmsBench(t, "settle = \"0s\"\nreplicas = "+tc.replicas, "propagate", everywhere, tc.films...)
			tc.act(t, b)
			pastTick()
			b.write("t2", h, "g, moved and edited")
			pastTick()
			restsAsTheDaemon(t, b)
			held := 0
			for _, id := range b.ids() {
				if b.readMedia(id, to) == "g, moved and edited" {
					held++
				}
			}
			if held != tc.copies {
				t.Errorf("%d disks hold the edited film, want %d: %s", held, tc.copies, b.filesLine())
			}
		})
	}
}

func TestAFilmMovedToTheNameAnotherLeftThenEditedGoesOnAtOnce(t *testing.T) {
	const g, h, to = "Films/g.mkv", "Shows/A/h.mkv", "Shows/B/h.mkv"
	for _, tc := range []struct {
		name string
		act  func(b *bench)
		at   string
	}{
		{"the other renamed to its old name", func(b *bench) {
			b.rename("t1", g, to)
			b.rename("t2", g, h)
			b.rename("t1", h, g)
		}, h},
		{"the other renamed to a third name", func(b *bench) {
			b.rename("t1", g, to)
			b.rename("t2", g, h)
			b.rename("t1", h, "Films/h.mkv")
		}, h},
		{"the other renamed, then the folder of the name it left", func(b *bench) {
			b.rename("t1", g, to)
			b.rename("t2", g, h)
			b.rename("t1", h, "Films/h.mkv")
			b.rename("t3", "Shows/A", "Shows/C")
		}, h},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := filmsBench(t, "settle = \"0s\"\nreplicas = 2", "propagate", map[string][]string{g: {"t1", "t2", "t3"}, h: {"t1", "t2"}}, g, h)
			tc.act(b)
			pastTick()
			b.write("t2", h, "g, moved and edited")
			pastTick()
			restsAsTheDaemon(t, b)
			for _, id := range b.ids() {
				if got := b.readMedia(id, tc.at); got != "g, moved and edited" {
					t.Errorf("%s holds %q at %s: %s", id, got, tc.at, b.filesLine())
				}
			}
		})
	}
}

func TestAnEditIsDecidedThoughItsCopyOnADiskLostWentFromItsOldName(t *testing.T) {
	const g, h, f = "Shows/g.mkv", "Shows/h.mkv", "Films/h.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, form := range []string{"g renamed on t1 too", "g renamed on t2 alone"} {
			t.Run(how+", "+form, func(t *testing.T) {
				const rules = "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n"
				b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "restore", map[string][]string{f: {"t1", "t2", "t3"}, g: {"t2"}, h: {"t1", "t2", "t3"}}, f, g, h)
				actThroughView(t, b, viewAct{g, h})
				pastTick()
				b.passesLater(1)
				if form == "g renamed on t1 too" {
					b.rename("t1", g, h)
					pastTick()
				}
				b.rename("t3", h, f)
				pastTick()
				b.write("t3", f, "h, moved and edited")
				pastTick()
				b.passesLater(2)
				b.gone = map[string]bool{b.dirs["t2"]: true}
				b.passesLater(1)
				b.base += rules
				b.neverReadAgain(how, "t2")
				restsAsTheDaemon(t, b, "t2")
				for _, id := range []string{"t1", "t3"} {
					if got := b.readMedia(id, f); got != "h, moved and edited" {
						t.Errorf("%s holds %q at %s: %s", id, got, f, b.filesLine())
					}
				}
			})
		}
	}
}
