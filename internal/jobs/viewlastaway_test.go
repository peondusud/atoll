package jobs

import (
	"fmt"
	"testing"
)

func TestTheVersionBeforeWaitsWhileTheDiskOfTheLastIsUnplugged(t *testing.T) {
	const g, h = "Shows/A/g.mkv", "Films/h.mkv"
	for _, form := range []struct {
		which         string
		film, only    bool
		act           func(t *testing.T, b *bench)
		last          string
		names, atBack []string
	}{
		{"saved twice", false, false, func(t *testing.T, b *bench) {
			saveThroughView(t, b, "t1", h, "a first save")
			pastTick()
			saveThroughView(t, b, "t2", h, "a save")
		}, "t2", []string{h}, []string{h}},
		{"renamed, then saved", false, false, func(t *testing.T, b *bench) {
			if err := b.gatedView().Rename(t.Context(), h, g, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			saveThroughView(t, b, "t2", g, "a save")
		}, "t2", []string{h}, []string{g}},
		{"renamed onto a film, then saved", true, false, func(t *testing.T, b *bench) {
			if err := b.gatedView().Rename(t.Context(), h, g, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			saveThroughView(t, b, "t2", g, "a save")
		}, "t2", []string{g, h}, []string{g}},
		{"a film of one disk renamed onto it", false, true, func(t *testing.T, b *bench) {
			if err := b.gatedView().Rename(t.Context(), g, h, false, viewer); err != nil {
				t.Fatal(err)
			}
		}, "t3", []string{h}, []string{h}},
	} {
		for _, passes := range []int{0, 1} {
			for _, direct := range []string{"propagate", "restore"} {
				for _, then := range []string{"failed", "retired", "back"} {
					t.Run(fmt.Sprintf("%s, %d passes before, %s, %s", form.which, passes, direct, then), func(t *testing.T) {
						replicas := 2
						if form.only {
							replicas = 0
						}
						b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", replicas, direct), "t1", "t2", "t3")
						besideTheRest(b)
						for _, id := range b.ids() {
							b.mkdir(id, "Shows/A")
							if form.film || form.only && id == "t3" {
								b.write(id, g, "film g")
							}
							if !form.only || id != "t3" {
								b.write(id, h, "film h")
							}
						}
						b.scan(true)
						b.passesLater(2)
						pastTick()
						b.realClock()
						form.act(t, b)
						pastTick()
						for range passes {
							b.now += 60_000_000_000
							b.pass()
						}
						b.gone = map[string]bool{b.dirs[form.last]: true}
						b.passesLater(4)
						left := func(names []string) map[string]map[string]bool {
							held := map[string]map[string]bool{}
							for _, name := range names {
								held[name] = map[string]bool{}
								for _, id := range []string{"t1", "t2", "t3"} {
									if got := b.readMedia(id, name); id != form.last && got != "absent" {
										held[name][got] = true
									}
								}
							}
							return held
						}
						if then == "back" {
							b.gone = map[string]bool{}
							restsAsTheDaemon(t, b)
							b.passesLater(2)
							for _, name := range form.atBack {
								want := b.readMedia(form.last, name)
								if held := left([]string{name})[name]; want == "absent" || len(held) > 1 || len(held) == 1 && !held[want] || replicas > 0 && len(held) == 0 {
									t.Errorf("%s holds %q at %s, the others %v: %s", form.last, want, name, held, b.filesLine())
								}
							}
							return
						}
						b.neverReadAgain(then, form.last)
						if then == "retired" {
							b.withoutDisk(form.last)
						}
						restsAsTheDaemon(t, b, form.last)
						b.passesLater(2)
						var held []string
						for _, name := range []string{g, h} {
							if found := left([]string{name})[name]; len(found) == 1 {
								held = append(held, name)
							} else if len(found) > 1 {
								t.Errorf("the disks left hold %v at %s", found, name)
							}
						}
						if passes == 0 && form.film {
							if len(held) == 0 {
								t.Errorf("the disks left hold nothing: %s", b.filesLine())
							}
							return
						}
						for _, name := range form.names {
							if len(left([]string{name})[name]) == 0 && (passes > 0 || len(held) == 0) {
								t.Errorf("the disks left hold nothing at %s: %s", name, b.filesLine())
							}
						}
					})
				}
			}
		}
	}
}
