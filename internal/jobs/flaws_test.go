//go:build flaws

package jobs

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

import (
	"slices"
	"testing"
)

// viewAct is an act of a user through the view, its gate in place (specs.md §21.2): to "" deletes the file from names.
type viewAct struct{ from, to string }

// actThroughView makes the acts one after the other, with no pass in between.
func actThroughView(t *testing.T, b *bench, acts ...viewAct) {
	t.Helper()
	w := b.gatedView()
	for _, a := range acts {
		var err error
		if a.to == "" {
			err = w.Unlink(t.Context(), a.from, viewer)
		} else {
			err = w.Rename(t.Context(), a.from, a.to, false, viewer)
		}
		if err != nil {
			t.Fatalf("%+v through the view: %v", a, err)
		}
	}
}

// settlesThroughView runs passes until the disks and the catalog should agree: the last decides and does nothing, and
// no operation of the view waits. It also checks that no disk holds a name the user left, by a rename, a replacement
// or a deletion.
func settlesThroughView(t *testing.T, b *bench, left ...string) {
	t.Helper()
	var last *Outcome
	for range 6 {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		last = b.pass()
	}
	if n := len(last.Decisions) + len(last.Operations); n != 0 {
		t.Errorf("the sixth pass still decides %+v and does %+v", last.Decisions, last.Operations)
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone'"); n != 0 {
		t.Errorf("%d operations of the view no pass took in", n)
	}
	for _, id := range b.ids() {
		for _, name := range left {
			if b.exists(id, "media/"+name) {
				t.Errorf("%s holds %s, which the user left, and the view presents it from %q", id, name, b.presented(name))
			}
		}
	}
}

// flawBench gives three disks, replicated twice, that hold A/g.mkv, B/g.mkv and B/h.mkv, in sync.
func flawBench(t *testing.T, direct string) *bench {
	t.Helper()
	ids := []string{"t1", "t2", "t3"}
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", ids...)
	for _, id := range ids {
		b.write(id, "A/g.mkv", "film A/g")
		b.write(id, "B/g.mkv", "the film B/g")
		b.write(id, "B/h.mkv", "the long film B/h")
	}
	b.scan(true)
	pastTick()
	return b
}

func (b *bench) ids() []string {
	ids := make([]string, 0, len(b.config.Disks))
	for i := range b.config.Disks {
		ids = append(ids, b.config.Disks[i].ID)
	}
	slices.Sort(ids)
	return ids
}

// TestFlawAFileGivenANameTheViewEmptiedIsHidden: flaw 111.
func TestFlawAFileGivenANameTheViewEmptiedIsHidden(t *testing.T) {
	for name, do := range map[string]func(t *testing.T, b *bench){
		"renamed, then another file renamed there": func(t *testing.T, b *bench) {
			actThroughView(t, b, viewAct{"a.mkv", "new.mkv"})
			b.rename("t1", "b.mkv", "a.mkv")
		},
		"deleted, then a new file written there": func(t *testing.T, b *bench) {
			actThroughView(t, b, viewAct{"a.mkv", ""})
			pastTick()
			b.write("t1", "a.mkv", "another film, longer")
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1")
			b.write("t1", "a.mkv", "film a")
			b.write("t1", "b.mkv", "the film b")
			b.scan(true)
			pastTick()
			do(t, b)
			settlesThroughView(t, b)
			if got := b.presented("a.mkv"); got != "t1" {
				t.Errorf("the view presents a.mkv from %q, which t1 holds", got)
			}
		})
	}
}

// TestFlawAFileDeletedInAFolderTheViewRenamedComesBack: flaw 112.
func TestFlawAFileDeletedInAFolderTheViewRenamedComesBack(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run("deleted/"+direct, func(t *testing.T) {
			b := flawBench(t, direct)
			actThroughView(t, b, viewAct{"B", "C"}, viewAct{"C/g.mkv", ""})
			settlesThroughView(t, b, "B/g.mkv", "B/h.mkv", "C/g.mkv")
		})
		t.Run("replaced/"+direct, func(t *testing.T) {
			b := flawBench(t, direct)
			actThroughView(t, b, viewAct{"B", "C"}, viewAct{"C/g.mkv", "C/h.mkv"})
			settlesThroughView(t, b, "B/g.mkv", "B/h.mkv", "C/g.mkv")
			for _, id := range b.ids() {
				if b.exists(id, "media/C/h.mkv") && b.readMedia(id, "C/h.mkv") != "the film B/g" {
					t.Errorf("%s holds at C/h.mkv the version the user replaced", id)
				}
			}
		})
	}
}

// TestFlawAFileReplacedThenRenamedThroughTheViewComesBack: flaw 113.
func TestFlawAFileReplacedThenRenamedThroughTheViewComesBack(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := flawBench(t, direct)
			actThroughView(t, b, viewAct{"A/g.mkv", "B/g.mkv"}, viewAct{"B/g.mkv", "B/x.mkv"})
			settlesThroughView(t, b, "A/g.mkv", "B/g.mkv")
		})
	}
}

// TestFlawAFileRenamedThenDeletedThroughTheViewComesBack: flaw 114, with deletes.direct = "restore" alone.
func TestFlawAFileRenamedThenDeletedThroughTheViewComesBack(t *testing.T) {
	t.Run("renamed, then deleted", func(t *testing.T) {
		b := flawBench(t, "restore")
		actThroughView(t, b, viewAct{"A/g.mkv", "A/x.mkv"}, viewAct{"A/x.mkv", ""})
		settlesThroughView(t, b, "A/g.mkv", "A/x.mkv")
	})
	t.Run("renamed onto another, then deleted", func(t *testing.T) {
		b := flawBench(t, "restore")
		actThroughView(t, b, viewAct{"A/g.mkv", "B/g.mkv"}, viewAct{"B/g.mkv", ""})
		settlesThroughView(t, b, "A/g.mkv", "B/g.mkv")
	})
}
