package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

func lookingAt(names ...string) Looking {
	var at Looking
	for _, name := range names {
		at.Names = append(at.Names, watch.Named{Path: name})
	}
	return at
}

func (b *bench) looksAt(scope Scope) *Outcome {
	b.t.Helper()
	pastTick()
	b.realClock()
	return b.passScoped(scope, false)
}

func (b *bench) inNoConflict() {
	b.t.Helper()
	if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
		b.t.Errorf("%d files in conflict", n)
	}
}

func TestAFilmSavedWhereARenameLeftIsAFilmOfItsOwnWhicheverIsFoundFirst(t *testing.T) {
	const from, to, saved = "g.mkv", "h.mkv", "another film, saved since"
	renamedThenSaved := func(b *bench) {
		pastTick()
		b.rename("t1", from, to)
		pastTick()
		b.write("t3", from, saved)
	}
	for name, play := range map[string]func(b *bench){
		"a look at the save alone": func(b *bench) {
			renamedThenSaved(b)
			b.looksAt(Scope{"t3": lookingAt(from)})
		},
		"both as a pass walks": func(b *bench) {
			done := false
			b.walkFail = map[string]func(call, name string) error{b.dirs["t3"]: func(string, string) error {
				if !done {
					done = true
					renamedThenSaved(b)
				}
				return nil
			}}
			pastTick()
			b.realClock()
			b.pass()
			b.walkFail = nil
			if !done {
				b.t.Fatal("t3 was not walked")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 0, map[string][]string{from: {"t1"}})
			play(b)
			b.passesLater(3)
			b.inNoConflict()
			b.wantOnEach([]string{"t1"}, map[string]string{from: "absent", to: "film " + from})
			b.wantOnEach([]string{"t3"}, map[string]string{from: saved, to: "absent"})
		})
	}
}

func TestACopyPutThereBeforeARenameFollowsItThoughFoundSinceTheLastWalk(t *testing.T) {
	b := benchOnTheKernelsClock(t, "propagate", 0, map[string][]string{"g.mkv": {"t1"}})
	b.write("t3", "g.mkv", "film g.mkv")
	b.looksAt(Scope{"t3": lookingAt("g.mkv")})
	pastTick()
	b.rename("t1", "g.mkv", "h.mkv")
	b.passesLater(3)
	b.inNoConflict()
	b.wantOnEach([]string{"t1", "t3"}, map[string]string{"g.mkv": "absent", "h.mkv": "film g.mkv"})
}

func TestARenameOverAFilmIsOneThoughOnlyTheNewNameIsLookedAt(t *testing.T) {
	films := map[string][]string{"A/g.mkv": {"t1", "t2", "t3"}, "B/g.mkv": {"t1", "t2", "t3"}}
	for name, act := range map[string]func(b *bench, id string){
		"a film": func(b *bench, id string) { b.rename(id, "B/g.mkv", "A/g.mkv") },
		"its folder, the other removed": func(b *bench, id string) {
			b.remove(id, "A/g.mkv")
			b.remove(id, "A")
			b.rename(id, "B", "A")
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 2, films)
			pastTick()
			for _, id := range b.ids() {
				act(b, id)
			}
			b.looksAt(Scope{"t1": lookingAt("A/g.mkv"), "t2": lookingAt("A/g.mkv"), "t3": lookingAt("A/g.mkv")})
			b.passesLater(3)
			b.inNoConflict()
			b.wantOnEach(b.ids(), map[string]string{"A/g.mkv": "film B/g.mkv", "B/g.mkv": "absent"})
		})
	}
}

func TestAFilmReplacedWithADiskAwayIsAModificationThoughOnlyTheNewCopyIsLookedAt(t *testing.T) {
	for _, stays := range []bool{false, true} {
		t.Run(map[bool]string{false: "the other copy removed", true: "the other copy there"}[stays], func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 1, map[string][]string{"x.mkv": {"t1", "t2"}})
			b.gone[b.dirs["t2"]] = true
			b.write("t3", "x.mkv", "a newer film, longer")
			if !stays {
				b.remove("t1", "x.mkv")
			}
			b.looksAt(Scope{"t3": lookingAt("x.mkv")})
			b.passesLater(3)
			delete(b.gone, b.dirs["t2"])
			b.passesLater(4)
			if stays {
				if got := b.text("SELECT state FROM files WHERE lpath = CAST('x.mkv' AS BLOB)"); got != "conflict" {
					t.Errorf("the film is %s, want a conflict", got)
				}
				return
			}
			b.inNoConflict()
			b.wantOnEach([]string{"t3"}, map[string]string{"x.mkv": "a newer film, longer"})
			if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND reason = 'overwritten'"); n != 1 {
				t.Errorf("%d versions in t2's trash, want the old film", n)
			}
		})
	}
}

func TestAFilmSavedWhereAWaitingRenameLeftIsAFilmOfItsOwn(t *testing.T) {
	const from, to, saved = "h.mkv", "g.mkv", "another film, saved since"
	b := benchOnTheKernelsClock(t, "propagate", 2, map[string][]string{from: {"t1", "t2", "t3"}, to: {"t1", "t2", "t3"}})
	b.gone[b.dirs["t1"]] = true
	pastTick()
	for _, id := range []string{"t2", "t3"} {
		b.rename(id, from, to)
	}
	b.passesLater(2)
	b.write("t3", from, saved)
	b.looksAt(Scope{"t3": lookingAt(from)})
	delete(b.gone, b.dirs["t1"])
	b.looksAt(Scope{"t1": Whole, "t3": lookingAt(from)})
	for range 3 {
		b.looksAt(Scope{"t3": lookingAt(from)})
	}
	b.passesLater(5)
	b.inNoConflict()
	b.wantOnEach(b.ids(), map[string]string{from: saved, to: "film " + from})
}

func TestAFilmSavedThenRenamedWhereAWaitingRenameLeftIsAFilmOfItsOwn(t *testing.T) {
	const from, to, last = "h.mkv", "g.mkv", "x.mkv"
	for _, tc := range []struct {
		name, saved, then, there string
		waits                    bool
	}{
		{"to a free name", "another film, saved since", last, "another film, saved since", false},
		{"to a free name, of the same size", "other film", last, "other film", false},
		{"to a name another film has", "another film, saved since", "k.mkv", "film k.mkv", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 1, map[string][]string{from: {"t1", "t2"}, to: {"t1", "t2"}, "k.mkv": {"t1", "t2"}})
			b.gone[b.dirs["t2"]] = true
			pastTick()
			b.rename("t1", from, to)
			b.passesLater(3)
			b.write("t3", from, tc.saved)
			b.passesLater(2)
			pastTick()
			b.rename("t3", from, tc.then)
			out := b.passesLater(2)
			if at := b.count("SELECT count(*) FROM files WHERE lpath = CAST(? AS BLOB)", last); (at == 1) != !tc.waits {
				t.Errorf("%d files at %s while the disk is away, after %+v", at, last, out.Decisions)
			}
			delete(b.gone, b.dirs["t2"])
			b.passesLater(5)
			if got := b.readMedia("t1", to); got != "film "+from {
				t.Errorf("t1 holds %q at %s", got, to)
			}
			if got := b.readMedia("t3", tc.then); got != tc.saved {
				t.Errorf("t3 holds %q at %s", got, tc.then)
			}
			if got := b.readMedia("t1", tc.then); got != tc.there {
				t.Errorf("t1 holds %q at %s", got, tc.then)
			}
			if !tc.waits {
				b.inNoConflict()
			}
		})
	}
}

func TestAConflictWithANewFilmEndsOnceTheFilmLeavesWhateverAnOldVersionOfItHolds(t *testing.T) {
	const from, to, changed, saved = "g.mkv", "h.mkv", "the film changed", "another film, saved since"
	b := benchOnTheKernelsClock(t, "propagate", 1, map[string][]string{from: {"t1", "t2"}, "k.mkv": {"t1", "t2"}})
	b.gone[b.dirs["t2"]], b.gone[b.dirs["t3"]] = true, true
	pastTick()
	b.write("t1", from, changed)
	b.passesLater(2)
	delete(b.gone, b.dirs["t3"])
	b.rename("t1", from, to)
	b.write("t3", from, saved)
	b.passScoped(Scope{"t1": lookingAt(from, to), "t3": Whole}, false)
	if state := b.text("SELECT state FROM files WHERE lpath = CAST('" + from + "' AS BLOB)"); state != "conflict" {
		t.Fatalf("%s is %s, want a conflict to end", from, state)
	}
	b.passesLater(2)
	b.inNoConflict()
	delete(b.gone, b.dirs["t2"])
	b.passesLater(4)
	b.inNoConflict()
	for name, text := range map[string]string{from: saved, to: changed} {
		for id, want := range map[string]string{"t1": text, "t2": "absent", "t3": text} {
			if got := b.readMedia(id, name); got != want {
				t.Errorf("%s holds %q at %s, not %q", id, got, name, want)
			}
		}
	}
}
