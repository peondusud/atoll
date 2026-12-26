package jobs

import (
	"fmt"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

const filmsLine = "SELECT group_concat(CAST(lpath AS TEXT) || ':' || state, ' ') FROM (SELECT lpath, state FROM files WHERE lpath < x'52' ORDER BY lpath)"

func savesBench(t *testing.T, replicas int, direct string, films ...string) *bench {
	t.Helper()
	b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", replicas, direct), "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 20 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		for _, film := range films {
			b.write(id, film, "the old "+film)
		}
	}
	b.scan(true)
	b.passesLater(2)
	b.realClock()
	return b
}

func passesOn(b *bench, n int) *Outcome {
	var last *Outcome
	for range n {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		last = b.pass()
	}
	return last
}

func TestASaveRenamedThroughTheViewThenUnpluggedIsItsFilesChange(t *testing.T) {
	const saved = "saved, another size"
	for _, tc := range []struct {
		name          string
		first         viewAct
		at, to, text  string
		decided, away bool
	}{
		{"its folder renamed before, a pass between", viewAct{"B", "C"}, "C/g.mkv", "A/h.mkv", saved, true, true},
		{"its folder renamed before", viewAct{"B", "C"}, "C/g.mkv", "A/h.mkv", saved, false, true},
		{"its folder renamed before, its disk there", viewAct{"B", "C"}, "C/g.mkv", "A/h.mkv", saved, true, false},
		{"renamed before, a pass between", viewAct{"B/g.mkv", "A/y.mkv"}, "A/y.mkv", "A/h.mkv", saved, true, true},
		{"renamed before", viewAct{"B/g.mkv", "A/y.mkv"}, "A/y.mkv", "A/h.mkv", saved, false, true},
		{"not renamed before", viewAct{}, "B/g.mkv", "A/h.mkv", saved, true, true},
		{"not renamed since", viewAct{}, "B/g.mkv", "", saved, true, true},
		{"renamed onto another film", viewAct{"B", "C"}, "C/g.mkv", "A/x.mkv", saved, true, true},
		{"of the same size", viewAct{"B", "C"}, "C/g.mkv", "A/h.mkv", "THE OLD B/g.mkv", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := savesBench(t, 2, "propagate", "A/x.mkv", "B/g.mkv")
			if tc.first.from != "" {
				actThroughView(t, b, tc.first)
				pastTick()
				b.realClock()
			}
			if tc.decided {
				b.pass()
			}
			saveThroughView(t, b, "t2", tc.at, tc.text)
			name := tc.at
			if tc.to != "" {
				name = tc.to
				actThroughView(t, b, viewAct{tc.at, tc.to})
			}
			pastTick()
			b.realClock()
			if tc.away {
				b.gone = map[string]bool{b.dirs["t2"]: true}
				b.passesLater(4)
				b.gone = nil
			}
			last := passesOn(b, 5)
			if n := len(last.Decisions) + len(last.Operations); n != 0 {
				t.Errorf("not at rest: %+v %+v", last.Decisions, last.Operations)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("not taken in: %+v", open)
			}
			want := "A/x.mkv:ok " + name + ":ok"
			switch name {
			case "A/h.mkv":
				want = "A/h.mkv:ok A/x.mkv:ok"
			case "A/x.mkv":
				want = "A/x.mkv:ok"
			}
			if got := b.text(filmsLine); got != want {
				t.Errorf("files %s, want %s", got, want)
			}
			for _, id := range b.ids() {
				if got := b.readMedia(id, name); got != tc.text {
					t.Errorf("%s holds %q at %s, want the save", id, got, name)
				}
			}
		})
	}
}

func TestAVersionTheViewReplacedElsewhereIsKeptWhereItsUserMovedIt(t *testing.T) {
	const g, h, x = "F/g.mkv", "B/h.mkv", "F/x.mkv"
	for _, direct := range []string{"restore", "propagate"} {
		for _, taken := range []bool{true, false} {
			for _, away := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, its new name taken %v, its disk unplugged %v", direct, taken, away), func(t *testing.T) {
					b := savesBench(t, 1, direct, g, h)
					if taken {
						for _, id := range []string{"t2", "t3"} {
							b.write(id, x, "another film")
						}
						b.scan(true)
						b.passesLater(2)
						b.realClock()
					}
					actThroughView(t, b, viewAct{g, h})
					pastTick()
					b.realClock()
					b.pass()
					saveThroughView(t, b, "t3", h, "saved, another size")
					b.rename("t1", h, x)
					pastTick()
					b.realClock()
					if away {
						b.gone = map[string]bool{b.dirs["t1"]: true}
						b.passesLater(4)
						b.gone = nil
					}
					last := passesOn(b, 8)
					if n := len(last.Decisions) + len(last.Operations); n != 0 {
						t.Errorf("not at rest: %+v %+v", last.Decisions, last.Operations)
					}
					if open := b.openViewOps(); len(open) != 0 {
						t.Errorf("not taken in: %+v", open)
					}
					want := h + ":ok " + x + ":ok"
					if taken {
						want = h + ":ok " + x + ":conflict"
					}
					if got := b.text(filmsLine); got != want {
						t.Errorf("files %s, want %s", got, want)
					}
					if got := b.readMedia("t1", x); got != "the old "+g {
						t.Errorf("t1 holds %q at %s, want the film moved there", got, x)
					}
					saves := 0
					for _, id := range b.ids() {
						if got := b.readMedia(id, h); got == "saved, another size" {
							saves++
						} else if got != "absent" {
							t.Errorf("%s holds %q at %s", id, got, h)
						}
						if got := b.readMedia(id, g); got != "absent" {
							t.Errorf("%s holds %q at %s", id, got, g)
						}
					}
					if saves != 2 {
						t.Errorf("the save on %d disks, want 2", saves)
					}
				})
			}
		}
	}
}

func TestADirectChangeBesideASaveOfAnotherFilmAtItsNameIsAConflict(t *testing.T) {
	const g, h, edited, saved = "F/g.mkv", "B/h.mkv", "changed directly on t2, longer", "saved, another size"
	for _, when := range []string{"before", "between", "after"} {
		for _, decided := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, a pass between %v", when, decided), func(t *testing.T) {
				b := savesBench(t, 1, "propagate", g, h)
				change := func(at string) {
					if at == when {
						pastTick()
						b.write("t2", h, edited)
						pastTick()
						b.realClock()
					}
				}
				change("before")
				actThroughView(t, b, viewAct{g, h})
				pastTick()
				b.realClock()
				change("between")
				if decided {
					b.pass()
					b.realClock()
				}
				saveThroughView(t, b, "t3", h, saved)
				change("after")
				pastTick()
				passesOn(b, 7)
				if got := b.text(filmsLine); got != h+":conflict" {
					t.Errorf("files %s, want %s in conflict", got, h)
				}
				for id, want := range map[string]string{"t2": edited, "t3": saved} {
					if got := b.readMedia(id, h); got != want {
						t.Errorf("%s holds %q, want %q", id, got, want)
					}
				}
			})
		}
	}
}

func TestASaveOfTheFilmItsUserChangedDirectlyReplacesThatVersion(t *testing.T) {
	const h, edited, saved = "B/h.mkv", "changed directly on t2, longer", "saved, another size"
	b := savesBench(t, 1, "propagate", h)
	b.write("t2", h, edited)
	pastTick()
	b.realClock()
	b.passesLater(1)
	b.realClock()
	saveThroughView(t, b, "t3", h, saved)
	pastTick()
	passesOn(b, 5)
	if got := b.text(filmsLine); got != h+":ok" {
		t.Errorf("files %s", got)
	}
	if got := b.count("SELECT count(*) FROM trash WHERE size = ?", len(edited)); got == 0 {
		t.Errorf("the version changed directly is in no trash")
	}
}

func TestCarriedUnreadAndTakenElsewhere(t *testing.T) {
	op := func(id int64, kind, disk, from, to string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Disk: disk, Path: from, Path2: to, State: catalog.OpDone, FileKey: "k"}
	}
	save := op(2, catalog.ViewReplace, "t2", "tmp", "a")
	underWay := op(3, catalog.ViewRename, "t2", "a", "b")
	underWay.State = catalog.OpPlanned
	for _, tc := range []struct {
		name  string
		v     catalog.ViewOp
		since []catalog.ViewOp
		noRow map[string][]string
		want  bool
	}{
		{"carried where the walk left it", save, []catalog.ViewOp{op(3, catalog.ViewRename, "t2", "a", "b")}, map[string][]string{"t2": {"b"}}, true},
		{"being carried where the walk left it", save, []catalog.ViewOp{underWay}, map[string][]string{"t2": {"b"}}, true},
		{"carried twice", save, []catalog.ViewOp{op(3, catalog.ViewRename, "t2", "a", "b"), op(4, catalog.ViewRename, "t2", "b", "c")}, map[string][]string{"t2": {"c"}}, true},
		{"carried on from where the walk left something", save, []catalog.ViewOp{op(3, catalog.ViewRename, "t2", "a", "b"), op(4, catalog.ViewRename, "t2", "b", "c")}, map[string][]string{"t2": {"b"}}, false},
		{"left on another disk", save, []catalog.ViewOp{op(3, catalog.ViewRename, "t2", "a", "b")}, map[string][]string{"t1": {"b"}}, false},
		{"not carried", save, nil, map[string][]string{"t2": {"a"}}, false},
		{"carried before", save, []catalog.ViewOp{op(1, catalog.ViewRename, "t2", "a", "b")}, map[string][]string{"t2": {"b"}}, false},
		{"a rename", op(2, catalog.ViewRename, "t2", "tmp", "a"), []catalog.ViewOp{op(3, catalog.ViewRename, "t2", "a", "b")}, map[string][]string{"t2": {"b"}}, false},
	} {
		p := &pass{viewNow: append([]catalog.ViewOp{tc.v}, tc.since...), noRow: tc.noRow}
		slices.SortFunc(p.viewNow, func(a, b catalog.ViewOp) int { return int(a.ID - b.ID) })
		if got := p.carriedUnread(&tc.v); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	p := &pass{replaced: []*viewVersion{{disk: "t1", name: "a", key: "k"}, {disk: "t1", name: "b"}}}
	for _, tc := range []struct {
		disk, key, target string
		want              bool
	}{{"t1", "k", "c", true}, {"t1", "k", "a", false}, {"t2", "k", "c", false}, {"t1", "l", "c", false}, {"t1", "", "c", false}} {
		if got := p.takenElsewhere(tc.disk, tc.key, tc.target); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
}
