//go:build flaws

package jobs

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

import "testing"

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
			b := actsBench(t, direct)
			actThroughView(t, b, viewAct{"B", "C"}, viewAct{"C/g.mkv", ""})
			settlesThroughView(t, b, "B/g.mkv", "B/h.mkv", "C/g.mkv")
		})
		t.Run("replaced/"+direct, func(t *testing.T) {
			b := actsBench(t, direct)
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

// TestFlawAFileRenamedThenDeletedThroughTheViewComesBack: flaw 114, with deletes.direct = "restore" alone.
func TestFlawAFileRenamedThenDeletedThroughTheViewComesBack(t *testing.T) {
	t.Run("renamed, then deleted", func(t *testing.T) {
		b := actsBench(t, "restore")
		actThroughView(t, b, viewAct{"A/g.mkv", "A/x.mkv"}, viewAct{"A/x.mkv", ""})
		settlesThroughView(t, b, "A/g.mkv", "A/x.mkv")
	})
	t.Run("renamed onto another, then deleted", func(t *testing.T) {
		b := actsBench(t, "restore")
		actThroughView(t, b, viewAct{"A/g.mkv", "B/g.mkv"}, viewAct{"B/g.mkv", ""})
		settlesThroughView(t, b, "A/g.mkv", "B/g.mkv")
	})
}
