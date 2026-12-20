package jobs

import (
	"fmt"
	"testing"
)

// A folder renamed through the view, then, once a pass has seen it, a file there renamed through the view onto another:
// the one replaced goes, and the other takes its name on every disk, whatever the pass did between the two, as it does
// when none ran between them (specs.md §15.12; flaw 141 of conformance/models/README.md). Before, the file renamed took
// the name first, the clock of the one replaced having started again: its other copies waited for that name where the
// replaced one's sat, path-taken at each pass, the view hiding them, and no operation of the view was taken in.
func TestAFileRenamedOntoAnotherInAFolderRenamedBeforeReplacesIt(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, names := range [][2]string{{"g.mkv", "h.mkv"}, {"h.mkv", "g.mkv"}} {
			for _, during := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %s onto %s, during a pass %v", direct, names[0], names[1], during), func(t *testing.T) {
					b := folderSeenRenamed(t, direct)
					from, to := "S/C/"+names[0], "S/C/"+names[1]
					rename := func() {
						b.realClock()
						if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
					}
					if during {
						b.duringAPass("t1", rename)
					} else {
						rename()
					}
					restsAsTheDaemon(t, b)
					for _, id := range b.ids() {
						if got, want := b.readMedia(id, to), "film "+names[0]; got != want {
							t.Errorf("%s holds %q at %s, want %q", id, got, to, want)
						}
						if got := b.readMedia(id, from); got != "absent" {
							t.Errorf("%s still holds %q at %s", id, got, from)
						}
					}
					if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
						t.Errorf("%d operations of the view not taken in: %s", n, b.filesLine())
					}
				})
			}
		}
	}
}

// A file renamed directly onto another on one disk, their folder then renamed through the view, and, once a pass has
// seen both, the name deleted through the view: the version the view presented there goes, and the file renamed stays at
// that name, on every disk (flaw 141, its other form).
func TestAFileRenamedDirectlyOntoOneTheViewThenDeletesKeepsItsName(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, "rest.mkv", "the rest")
				b.write(id, "F/g.mkv", "film F/g")
				b.write(id, "S/A/g.mkv", "film S/g")
			}
			b.scan(true)
			settlesThroughView(t, b)
			pastTick()
			b.rename("t1", "F/g.mkv", "S/A/g.mkv")
			pastTick()
			if err := b.gatedView().Rename(t.Context(), "S/A", "S/C", false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
			pastTick()
			b.realClock()
			if err := b.gatedView().Unlink(t.Context(), "S/C/g.mkv", viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			restsAsTheDaemon(t, b)
			for _, id := range b.ids() {
				if got := b.readMedia(id, "S/C/g.mkv"); got != "film F/g" {
					t.Errorf("%s holds %q at the name, want the file renamed there", id, got)
				}
				if got := b.readMedia(id, "F/g.mkv"); got != "absent" {
					t.Errorf("%s still holds %q at its old name", id, got)
				}
			}
			if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
				t.Errorf("%d operations of the view not taken in: %s", n, b.filesLine())
			}
		})
	}
}

// folderSeenRenamed has a folder of two files on three disks renamed through the view, S/A to S/C, and a pass that saw
// it and decided nothing, their clocks having just started.
func folderSeenRenamed(t *testing.T, direct string) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		b.write(id, "rest.mkv", "the rest")
		b.write(id, "S/A/g.mkv", "film g.mkv")
		b.write(id, "S/A/h.mkv", "film h.mkv")
	}
	b.scan(true)
	settlesThroughView(t, b)
	pastTick()
	if err := b.gatedView().Rename(t.Context(), "S/A", "S/C", false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	b.realClock()
	b.now += settleNS + 60_000_000_000
	b.pass()
	if n := b.count("SELECT count(*) FROM copies WHERE gone_kind = 'moved'"); n != 6 {
		t.Fatalf("the pass recorded %d copies moved: %s", n, b.filesLine())
	}
	pastTick()
	return b
}
