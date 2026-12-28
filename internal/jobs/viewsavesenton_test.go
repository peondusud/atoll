package jobs

import (
	"strconv"
	"testing"
)

func TestTheVersionASaveReplacedGoesOnceAnotherDiskHoldsTheSaveWhereItWasRenamed(t *testing.T) {
	const film, renamed = "F/g.mkv", "S/i.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, end := range []string{"back", "retired", "failed"} {
			for _, waits := range []int{0, 2} {
				t.Run(direct+" "+end+" "+strconv.Itoa(waits), func(t *testing.T) {
					b := threeFlawsBench(t, direct, 1, map[string][]string{film: {"t1", "t2"}, "S/k.mkv": {"t1", "t2"}})
					saveThroughView(t, b, "t3", film, "saved")
					b.realClock()
					if err := b.gatedView().Rename(t.Context(), film, renamed, false, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
					b.passesLater(1)
					b.gone = map[string]bool{b.dirs["t3"]: true}
					if got := b.readMedia("t1", renamed) + b.readMedia("t2", renamed); got != "savedabsent" && got != "absentsaved" {
						t.Fatalf("the save has no copy beside t3: %q, %s", got, b.filesLine())
					}
					b.passesLater(waits)
					if end == "back" {
						b.gone = map[string]bool{}
					} else {
						b.neverReadAgain(end, "t3")
					}
					b.passesLater(5)
					for _, id := range b.ids() {
						if got := b.readMedia(id, film); got != "absent" {
							t.Errorf("%s holds %q at %s, which the view renamed: %s", id, got, film, b.filesLine())
						}
						if got := b.readMedia(id, renamed); got != "saved" && got != "absent" {
							t.Errorf("%s holds %q at %s: %s", id, got, renamed, b.filesLine())
						}
					}
					b.allTakenIn()
				})
			}
		}
	}
}

func TestTheVersionALostSaveReplacedFollowsWhatReplacedItSince(t *testing.T) {
	const film, renamed = "F/g.mkv", "S/i.mkv"
	for _, c := range []struct {
		name  string
		saves []string
		moves bool
		want  string
	}{
		{"the last on a disk still there, then renamed", []string{"t3", "t1"}, true, "saved 2"},
		{"the last on a disk still there", []string{"t3", "t1"}, false, "saved 2"},
		{"the last on the disk lost", []string{"t3", "t1", "t3"}, false, "film " + film},
	} {
		for _, end := range []string{"retired", "failed"} {
			for _, passes := range []int{0, 1} {
				t.Run(c.name+" "+end+" "+strconv.Itoa(passes), func(t *testing.T) {
					b := threeFlawsBench(t, "propagate", 1, map[string][]string{film: {"t1", "t2"}, "S/k.mkv": {"t1", "t2"}})
					for i, id := range c.saves {
						saveThroughView(t, b, id, film, "saved "+strconv.Itoa(i+1))
						pastTick()
					}
					at := film
					if c.moves {
						b.realClock()
						if err := b.gatedView().Rename(t.Context(), film, renamed, false, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
						at = renamed
					}
					b.passesLater(passes)
					b.neverReadAgain(end, "t3")
					b.gone = map[string]bool{b.dirs["t3"]: true}
					b.passesLater(5)
					for _, id := range []string{"t1", "t2"} {
						for _, name := range []string{film, renamed} {
							want := "absent"
							if name == at {
								want = c.want
							}
							if got := b.readMedia(id, name); got != want {
								t.Errorf("%s holds %q at %s, want %q: %s", id, got, name, want, b.filesLine())
							}
						}
					}
				})
			}
		}
	}
}

func TestAVersionReplacedOnADiskLostSinceConcernsItsOwnFileAlone(t *testing.T) {
	const one, two, three = "A/z.mkv", "F/h.mkv", "A/h.mkv"
	rename := func(b *bench, from, to string) {
		t.Helper()
		b.realClock()
		if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
			t.Fatal(err)
		}
		pastTick()
	}
	save := func(b *bench, disk, name, content string) {
		t.Helper()
		saveThroughView(t, b, disk, name, content)
		pastTick()
	}
	want := func(b *bench, id, name, content string) {
		t.Helper()
		if got := b.readMedia(id, name); got != content {
			t.Errorf("%s holds %q at %s, want %q: %s", id, got, name, content, b.filesLine())
		}
	}
	for _, end := range []string{"retired", "failed"} {
		t.Run("another film took its name "+end, func(t *testing.T) {
			b := threeFlawsBench(t, "restore", 2, map[string][]string{two: {"t2", "t3"}, one: {"t1", "t2", "t3"}, "A/k.mkv": {"t1", "t2", "t3"}, "F/k.mkv": {"t1", "t2", "t3"}})
			save(b, "t2", one, "saved 1")
			save(b, "t2", two, "saved 2")
			rename(b, one, three)
			rename(b, two, one)
			b.passesLater(1)
			b.neverReadAgain(end, "t2")
			b.gone = map[string]bool{b.dirs["t2"]: true}
			b.passesLater(5)
			for _, id := range []string{"t1", "t3"} {
				want(b, id, one, "film "+two)
				want(b, id, three, "saved 1")
			}
			b.allTakenIn()
		})
		t.Run("a disk away first "+end, func(t *testing.T) {
			b := threeFlawsBench(t, "propagate", 1, map[string][]string{two: {"t2", "t3"}, one: {"t1", "t3"}, "A/k.mkv": {"t1", "t2", "t3"}, "F/k.mkv": {"t1", "t2", "t3"}})
			save(b, "t1", one, "saved 1")
			rename(b, one, two)
			b.passesLater(1)
			save(b, "t1", one, "saved 2")
			save(b, "t2", two, "saved 3")
			b.gone = map[string]bool{b.dirs["t1"]: true}
			b.passesLater(2)
			b.neverReadAgain(end, "t1")
			b.passesLater(5)
			for _, id := range []string{"t2", "t3"} {
				want(b, id, two, "saved 3")
				want(b, id, one, "absent")
			}
			b.allTakenIn()
		})
	}
}
