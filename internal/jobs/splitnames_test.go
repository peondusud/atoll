package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/solver"
)

// splitBench gives three disks that hold these files in sync, hashed, the clock a moment later.
func splitBench(t *testing.T, direct string, files ...string) *bench {
	t.Helper()
	b := newBenchWith(t, "[deletes]\ndirect = \""+direct+"\"\n[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		for _, f := range files {
			b.write(id, f, "film "+f)
		}
	}
	b.scan(true)
	b.settle()
	b.realClock()
	pastTick()
	return b
}

// settlesAs runs passes until everything due is done, and checks what they decided, in order, that the last did
// nothing and left no operation of the view to take in, and the files and their states.
func (b *bench) settlesAs(states string, want ...Decision) {
	b.t.Helper()
	var decided []Decision
	var out *Outcome
	for i := range 7 {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		dry := b.dryPass()
		out = b.pass()
		// A change left at the path of a file this pass decided is modified in that pass, once its row says so: a dry run,
		// which changes no row, says nothing of it.
		said := slices.DeleteFunc(slices.Clone(out.Decisions), func(d Decision) bool {
			return d.Kind == string(solver.ModModified) && slices.ContainsFunc(out.Decisions, func(o Decision) bool { return o.Path == d.Path && o.Kind == "renamed" })
		})
		if i > 0 && !slices.Equal(dry.Decisions, said) {
			b.t.Errorf("pass %d decides %+v, and a dry run before it %+v", i, out.Decisions, dry.Decisions)
		}
		decided = append(decided, out.Decisions...)
	}
	if len(out.Decisions) != 0 || len(out.Operations) != 0 {
		b.t.Errorf("the last pass decides %+v and runs %+v, want a pool settled", out.Decisions, out.Operations)
	}
	if !slices.Equal(decided, want) {
		b.t.Errorf("decided\n%+v, want\n%+v", decided, want)
	}
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || state, ', ') FROM (SELECT lpath, state FROM files ORDER BY lpath)"); got != states {
		b.t.Errorf("files %q, want %q", got, states)
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone'"); n != 0 {
		b.t.Errorf("%d operations of the view are not taken in", n)
	}
}

// holdsOn checks what the copy of a file on each disk holds, in the order of the disks, "" for no copy.
func (b *bench) holdsOn(path string, want ...string) {
	b.t.Helper()
	for i, id := range b.ids() {
		got := ""
		if b.exists(id, "media/"+path) {
			got = b.readMedia(id, path)
		}
		if got != want[i] {
			b.t.Errorf("%s on %s holds %q, want %q", path, id, got, want[i])
		}
	}
}

// A file renamed directly onto another's name on one disk, and onto a third's on another, both changed on the third
// disk, can have neither name: each copy that moved joins the file at the name its user gave it, in conflict, every
// version kept, and what is left of it at its own path goes to the trash, as for a file moved onto one name, whatever
// deletes.direct says (specs.md §15.12, Rivals; conformance/models/README.md, flaw 127, the maintainer's remedy of
// 2026-12-19, "a conflict at each name"). Before, it waited path-taken at every pass, for good, and nothing was decided
// of the two others, whose edits were never copied.
func TestAFileMovedOntoTwoNamesJoinsEach(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := splitBench(t, direct, "Films/g.mkv", "Films/h.mkv", "Films/x.mkv")
			b.rename("t1", "Films/x.mkv", "Films/g.mkv")
			b.rename("t3", "Films/x.mkv", "Films/h.mkv")
			b.write("t2", "Films/g.mkv", "g edited on t2")
			b.write("t2", "Films/h.mkv", "h edited on t2")
			b.duePasses(1)
			dry := b.dryPass()
			if want := []Decision{{Path: "Films/x.mkv", Kind: "deleted"}}; !slices.Equal(dry.Decisions, want) {
				t.Errorf("a dry run decides %+v, want %+v", dry.Decisions, want)
			}
			if want := []Operation{{Disk: "t2", Kind: KindTrash, Path: "Films/x.mkv", Reason: reasonDeleted, Outcome: OutcomeToTrash}}; !slices.Equal(trashesOf(dry), want) {
				t.Errorf("a dry run sends %+v to the trash, want %+v", trashesOf(dry), want)
			}
			b.settlesAs("Films/g.mkv conflict, Films/h.mkv conflict",
				Decision{Path: "Films/x.mkv", Kind: "deleted"},
				Decision{Path: "Films/x.mkv", Kind: "renamed", To: "Films/g.mkv"},
				Decision{Path: "Films/x.mkv", Kind: "renamed", To: "Films/h.mkv"},
				Decision{Path: "Films/g.mkv", Kind: "conflict"},
				Decision{Path: "Films/h.mkv", Kind: "conflict"})
			b.holdsOn("Films/g.mkv", "film Films/x.mkv", "g edited on t2", "film Films/g.mkv")
			b.holdsOn("Films/h.mkv", "film Films/h.mkv", "h edited on t2", "film Films/x.mkv")
			b.holdsOn("Films/x.mkv", "", "", "")
		})
	}
}

// One of the two names is held by a file with no copy on that disk: the copy that moved there joins it, the other is
// given up to the file whose copy it overwrote. A copy left at the file's own path that changed stays, its file a file
// of its own there.
func TestAFileMovedOntoTwoNamesJoinsOneWithNoCopyThere(t *testing.T) {
	for _, edited := range []bool{false, true} {
		t.Run(map[bool]string{false: "left as it was", true: "left edited"}[edited], func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, "Films/g.mkv", "film Films/g.mkv")
				b.write(id, "Films/x.mkv", "film Films/x.mkv")
			}
			b.write("t1", "Films/h.mkv", "film Films/h.mkv")
			b.scan(true)
			b.settle()
			b.realClock()
			pastTick()
			b.rename("t1", "Films/x.mkv", "Films/g.mkv")
			b.rename("t3", "Films/x.mkv", "Films/h.mkv")
			b.write("t2", "Films/g.mkv", "g edited on t2")
			var want []Decision
			states, left := "Films/g.mkv conflict, Films/h.mkv conflict", ""
			if edited {
				left = "x edited on t2"
				b.write("t2", "Films/x.mkv", left)
				states += ", Films/x.mkv unprotected"
			} else {
				want = append(want, Decision{Path: "Films/x.mkv", Kind: "deleted"})
			}
			want = append(want,
				Decision{Path: "Films/x.mkv", Kind: "renamed", To: "Films/g.mkv"},
				Decision{Path: "Films/x.mkv", Kind: "renamed", To: "Films/h.mkv"},
				Decision{Path: "Films/h.mkv", Kind: "conflict"},
				Decision{Path: "Films/g.mkv", Kind: "conflict"})
			if edited {
				want = append(want, Decision{Path: "Films/x.mkv", Kind: "modified"})
			}
			b.settlesAs(states, want...)
			b.holdsOn("Films/g.mkv", "film Films/x.mkv", "g edited on t2", "film Films/g.mkv")
			b.holdsOn("Films/h.mkv", "film Films/h.mkv", "", "film Films/x.mkv")
			b.holdsOn("Films/x.mkv", "", left, "")
		})
	}
}

// Two files renamed directly to each other's names, each on its own disk, and a third, first by path of the two that
// want it, to one of those names on another disk: the two go first, as neither could leave otherwise, and the third
// then joins the file at that name, in conflict (specs.md §15.12; conformance/models/README.md, flaw 128, the
// maintainer's remedy of 2026-12-19, "the swap first"; flaw 99). Before, all three waited path-taken at every pass, for
// good.
func TestASwapGoesBeforeAThirdFile(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := splitBench(t, direct, "Films/a.mkv", "Films/a2.mkv", "Films/b.mkv")
			b.rename("t1", "Films/a.mkv", "Films/b.mkv")
			b.rename("t2", "Films/b.mkv", "Films/a.mkv")
			b.rename("t3", "Films/a2.mkv", "Films/a.mkv")
			b.settlesAs("Films/a.mkv conflict, Films/b.mkv ok",
				Decision{Path: "Films/a.mkv", Kind: "renamed", To: "Films/b.mkv"},
				Decision{Path: "Films/a2.mkv", Kind: "path-taken", To: "Films/a.mkv"},
				Decision{Path: "Films/b.mkv", Kind: "renamed", To: "Films/a.mkv"},
				Decision{Path: "Films/a2.mkv", Kind: "deleted"},
				Decision{Path: "Films/a2.mkv", Kind: "renamed", To: "Films/a.mkv"},
				Decision{Path: "Films/a.mkv", Kind: "conflict"})
			b.holdsOn("Films/a.mkv", "film Films/b.mkv", "film Films/b.mkv", "film Films/a2.mkv")
			b.holdsOn("Films/b.mkv", "film Films/a.mkv", "film Films/a.mkv", "film Films/a.mkv")
			b.holdsOn("Films/a2.mkv", "", "", "")
		})
	}
}

// A folder renamed through the view, another file edited directly on one disk, then a file of that folder renamed onto
// it through the view: its other copies, which the folder's rename took to a name short of the one the view presents it
// at, are left by that move as any at its own path, and go to the trash, and the two versions stay, in conflict (specs.md
// §15.12; conformance/models/README.md, flaw 76, whose remedies did not reach a file whose folder had been renamed
// through the view before). Before, it waited path-taken at every pass, for good, the two operations of the view never
// taken in, and the view presented nothing at the old name.
func TestAFileOfAFolderRenamedThroughTheViewPutOntoAnEditedOne(t *testing.T) {
	const a, b2, c = "Shows/A/h.mkv", "Shows/B/h.mkv", "Shows/C/h.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, edited := range []string{"t2", "t3"} {
			t.Run(direct+", edited on "+edited, func(t *testing.T) {
				b := splitBench(t, direct, a, b2)
				if err := b.viewOf().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
					t.Fatal(err)
				}
				b.write(edited, b2, "edited on its disk")
				if err := b.viewOf().Rename(t.Context(), c, b2, false, viewer); err != nil {
					t.Fatal(err)
				}
				b.settlesAs(b2+" conflict",
					Decision{Path: a, Kind: "renamed", To: c},
					Decision{Path: a, Kind: "path-taken", To: b2},
					Decision{Path: c, Kind: "deleted"},
					Decision{Path: c, Kind: "gone"},
					Decision{Path: b2, Kind: "conflict"})
				want := []string{"film " + a, "film " + b2, "film " + b2}
				want[slices.Index(b.ids(), edited)] = "edited on its disk"
				b.holdsOn(b2, want...)
				for _, path := range []string{a, c} {
					b.holdsOn(path, "", "", "")
				}
			})
		}
	}
}
