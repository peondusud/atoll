package jobs

import (
	"strconv"
	"testing"
)

func TestAFilmDeletedMadeAgainThenDeletedThroughTheViewStaysDeletedWithItsDiskAway(t *testing.T) {
	const film, renamed = "S/g.mkv", "S/i.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, last := range []string{film, renamed} {
			for _, end := range []string{"back", "retired", "failed"} {
				t.Run(direct+" "+last+" "+end, func(t *testing.T) {
					b := threeFlawsBench(t, direct, 1, map[string][]string{film: {"t1", "t2"}})
					b.realClock()
					if err := b.gatedView().Unlink(t.Context(), film, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
					saveThroughView(t, b, "t3", film, "saved")
					b.pass()
					pastTick()
					b.realClock()
					if last != film {
						if err := b.gatedView().Rename(t.Context(), film, last, false, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
					}
					if err := b.gatedView().Unlink(t.Context(), last, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
					b.gone = map[string]bool{b.dirs["t3"]: true}
					b.passesLater(3)
					if got := b.readMedia("t1", film); got != "absent" {
						t.Errorf("t1 holds %q at %s again with the disk of the save away: %s", got, film, b.filesLine())
					}
					if end == "back" {
						b.gone = map[string]bool{}
					} else {
						b.neverReadAgain(end, "t3")
					}
					b.passesLater(4)
					for _, id := range b.ids() {
						for _, name := range []string{film, renamed} {
							if got := b.readMedia(id, name); got != "absent" {
								t.Errorf("%s holds %q at %s, which the view deleted: %s", id, got, name, b.filesLine())
							}
						}
					}
				})
			}
		}
	}
}

func TestAFilmWhoseNameAnotherTookThroughTheViewGoesWithThatDiskAway(t *testing.T) {
	const film, other, last = "S/A/g.mkv", "S/B/h.mkv", "F/g.mkv"
	const taken = "S/C/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := threeFlawsBench(t, direct, 2, map[string][]string{film: {"t1", "t2"}, other: {"t1", "t2", "t3"}, last: {"t2", "t3"}})
			for _, move := range [][2]string{{"S/A", "S/C"}, {other, taken}, {last, taken}} {
				b.realClock()
				if err := b.gatedView().Rename(t.Context(), move[0], move[1], false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
			}
			b.passesLater(1)
			b.gone = map[string]bool{b.dirs["t2"]: true}
			b.passesLater(3)
			b.gone = map[string]bool{}
			b.passesLater(5)
			for _, id := range b.ids() {
				if got := b.readMedia(id, taken); got != "film "+last {
					t.Errorf("%s holds %q at %s: %s", id, got, taken, b.filesLine())
				}
				for _, name := range []string{film, other, last} {
					if got := b.readMedia(id, name); got != "absent" {
						t.Errorf("%s holds %q at %s still: %s", id, got, name, b.filesLine())
					}
				}
			}
			b.allTakenIn()
		})
	}
}

func TestAFilmDeletedThenSavedOverAnotherWaitsForTheDiskOfTheSave(t *testing.T) {
	const film, other = "S/g.mkv", "T/h.mkv"
	for _, deletes := range []bool{false, true} {
		t.Run(strconv.FormatBool(deletes), func(t *testing.T) {
			b := threeFlawsBench(t, "propagate", 1, map[string][]string{film: {"t1", "t2"}, other: {"t1", "t2"}})
			b.realClock()
			if err := b.gatedView().Unlink(t.Context(), film, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), other, film, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			saveThroughView(t, b, "t3", film, "saved")
			b.passesLater(1)
			b.realClock()
			want := "saved"
			if deletes {
				if err := b.gatedView().Unlink(t.Context(), film, viewer); err != nil {
					t.Fatal(err)
				}
				want = "absent"
			}
			pastTick()
			b.gone = map[string]bool{b.dirs["t3"]: true}
			b.passesLater(3)
			if got := b.readMedia("t1", film); got != "absent" {
				t.Errorf("t1 holds %q at %s again with the disk of the save away: %s", got, film, b.filesLine())
			}
			b.gone = map[string]bool{}
			b.passesLater(5)
			held := 0
			for _, id := range b.ids() {
				if got := b.readMedia(id, film); got != "absent" {
					held++
					if got != want {
						t.Errorf("%s holds %q at %s: %s", id, got, film, b.filesLine())
					}
				}
				if got := b.readMedia(id, other); got != "absent" {
					t.Errorf("%s holds %q at %s still: %s", id, got, other, b.filesLine())
				}
			}
			if !deletes && held != 2 {
				t.Errorf("%d copies of the save: %s", held, b.filesLine())
			}
			b.allTakenIn()
		})
	}
}
