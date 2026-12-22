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

// A folder renamed through the view and seen by a pass; one of its files then renamed through the view to a name where
// two others are moved directly, each on a disk of its own; then that name deleted through the view, or a fourth file
// renamed onto it there. The file deleted goes first, whatever a pass did in between, and the others join one file at the
// name once it is gone, in conflict, every version kept (specs.md §15.12, Rivals; flaws 98 and 141 of
// conformance/models/README.md). Before, the others joined there while the one deleted had no copy at the name yet: with
// a pass between, it then waited for the name for good, path-taken at each pass, the view's operations never taken in;
// without one, the catalog refused both at one name, and that pass and each one after it ended in an error.
func TestFilesMovedWhereTheViewDeletedAnotherWaitUntilItIsGone(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, onto := range []bool{false, true} {
			for _, between := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, another renamed onto it %v, a pass between %v", direct, onto, between), func(t *testing.T) {
					b := movedTogether(t, direct, "S", true, 0)
					if between {
						b.pass()
						pastTick()
						b.realClock()
					}
					w, left := b.gatedView(), "absent"
					err := w.Unlink(t.Context(), "a.mkv", viewer)
					if onto {
						left = "film Z"
						err = w.Rename(t.Context(), "z.mkv", "a.mkv", false, viewer)
					}
					if err != nil {
						t.Fatal(err)
					}
					pastTick()
					restsAsTheDaemon(t, b)
					inConflictAtA(t, b, "S", map[string]string{"t1": "absent", "t2": left, "t3": "film X", "t4": "film Y"})
					if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
						t.Errorf("%d operations of the view not taken in: %s", n, b.filesLine())
					}
				})
			}
		}
	}
}

// The same with nothing deleted, the other disk of the file the view renamed away: it takes its name, and the two moved
// there join it, in conflict (flaws 98 and 99). Before, they were decided as rivals at a name no file held in the pass
// that gave it to the first, which the catalog refused, that pass and each one after it ending in an error.
func TestFilesMovedWhereTheViewBringsAnotherJoinIt(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, seen := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, a pass saw its folder renamed %v", direct, seen), func(t *testing.T) {
				b := movedTogether(t, direct, "S", seen, 0)
				b.gone[b.dirs["t1"]] = true
				restsAsTheDaemon(t, b, "t1")
				inConflictAtA(t, b, "S", map[string]string{"t2": "film G", "t3": "film X", "t4": "film Y"})
			})
		}
	}
}

// The same with more files to decide than one page of the pass holds, the two moved there on an earlier page than the one
// the view deleted there or brings there: they are decided together all the same (flaws 98 and 141). Before, the two were
// decided alone on their page and joined one file at the name, which the third, on its own page, then waited for, for good.
func TestFilesMovedWhereTheViewHasAnotherOfALaterPageAreDecidedWithIt(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted there %v", deleted), func(t *testing.T) {
			b := movedTogether(t, "propagate", "z", false, 1000)
			want := map[string]string{"t2": "film G", "t3": "film X", "t4": "film Y"}
			if deleted {
				if err := b.gatedView().Unlink(t.Context(), "a.mkv", viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				want["t1"], want["t2"] = "absent", "absent"
				restsAsTheDaemon(t, b)
			} else {
				b.gone[b.dirs["t1"]] = true
				restsAsTheDaemon(t, b, "t1")
			}
			inConflictAtA(t, b, "z", want)
		})
	}
}

// movedTogether has a folder's A renamed C there through the view, which a pass saw or not, then its file g.mkv, on t1
// and t2, renamed a.mkv through the view, and x.mkv on t3 and y.mkv on t4 moved to a.mkv directly. As many other files as
// crowd says, by path after those two, are moved directly on t4.
func movedTogether(t *testing.T, direct, folder string, seen bool, crowd int) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3", "t4")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
	}
	for i := range crowd {
		b.write("t4", fmt.Sprintf("yy/%04d.mkv", i), fmt.Sprintf("one of a crowd %d", i))
	}
	g := folder + "/A/g.mkv"
	for _, c := range [][3]string{{"t1", g, "film G"}, {"t2", g, "film G"}, {"t2", "z.mkv", "film Z"}, {"t3", "x.mkv", "film X"}, {"t4", "y.mkv", "film Y"}} {
		b.write(c[0], c[1], c[2])
	}
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), folder+"/A", folder+"/C", false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	if seen {
		b.pass()
		pastTick()
	}
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), folder+"/C/g.mkv", "a.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	b.rename("t3", "x.mkv", "a.mkv")
	b.rename("t4", "y.mkv", "a.mkv")
	for i := range crowd {
		b.rename("t4", fmt.Sprintf("yy/%04d.mkv", i), fmt.Sprintf("yy/%04d moved.mkv", i))
	}
	pastTick()
	return b
}

// inConflictAtA says that a.mkv is one file in conflict holding these versions, and that nothing is left at the names its
// copies had before.
func inConflictAtA(t *testing.T, b *bench, folder string, want map[string]string) {
	t.Helper()
	for id, version := range want {
		if got := b.readMedia(id, "a.mkv"); got != version {
			t.Errorf("%s holds %q at the name, want %q", id, got, version)
		}
		for _, old := range []string{folder + "/A/g.mkv", folder + "/C/g.mkv", "x.mkv", "y.mkv"} {
			if got := b.readMedia(id, old); got != "absent" {
				t.Errorf("%s still holds %q at %s", id, got, old)
			}
		}
	}
	if n := b.count("SELECT count(*) FROM files WHERE lpath = CAST('a.mkv' AS BLOB) AND state = 'conflict'"); n != 1 {
		t.Errorf("the versions at the name are not in conflict: %s", b.filesLine())
	}
}
