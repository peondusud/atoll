package jobs

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/view/writer"
)

// saveThroughView saves a file as programs do, a temporary file made through the view on the disk given, then renamed
// onto its name.
func saveThroughView(t *testing.T, b *bench, disk, name, text string) {
	t.Helper()
	tmp := name + ".save"
	madeInView(t, b, disk, tmp, text)
	if err := b.gatedView().Rename(t.Context(), tmp, name, false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
}

func madeInView(t *testing.T, b *bench, disk, name, text string) {
	t.Helper()
	if b.spaces == nil {
		b.spaces = map[string][2]int64{}
	}
	for _, id := range b.ids() {
		b.spaces[b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
	}
	b.spaces[b.dirs[disk]] = [2]int64{1 << 41, 1 << 40}
	b.realClock()
	f, _, err := b.gatedView().Create(t.Context(), name, 0o644, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(f, text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if !b.exists(disk, "media/"+name) {
		t.Fatalf("%s was not made on %s", name, disk)
	}
	pastTick()
	b.realClock()
}

// writeInPlaceThroughView writes into a file through the view, over all it held, and gives the disk whose copy it wrote.
func writeInPlaceThroughView(t *testing.T, b *bench, name, text string) string {
	t.Helper()
	f, err := b.openThroughView(b.gatedView(), b.treeOf(), name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(text), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	pastTick()
	for _, id := range b.ids() {
		if b.readMedia(id, name) == text {
			return id
		}
	}
	t.Fatalf("no disk holds at %s what was written", name)
	return ""
}

// holds checks what each disk holds at a name, "absent" when nothing, and how many files are in conflict.
func holds(t *testing.T, b *bench, name string, want map[string]string, conflicts int) {
	t.Helper()
	for _, id := range b.ids() {
		if got := b.readMedia(id, name); got != want[id] {
			t.Errorf("%s holds at %s %q, want %q", id, name, got, want[id])
		}
	}
	if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != conflicts {
		t.Errorf("%d files are in conflict, want %d", n, conflicts)
	}
}

// everywhere gives the same text on each disk.
func everywhere(b *bench, text string) map[string]string {
	want := map[string]string{}
	for _, id := range b.ids() {
		want[id] = text
	}
	return want
}

// inTrash counts the entries of the trash for a path, by reason.
func inTrash(b *bench, path, reason string) int {
	return b.count("SELECT count(*) FROM trash WHERE lpath = CAST(? AS BLOB) AND reason = ?", path, reason)
}

func TestAReplacementOverAFilePutThereDirectlyReplacesTheFilmPresented(t *testing.T) {
	const name = "Films/w.mkv"
	setup := func(t *testing.T, direct string) *bench {
		b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
		for _, id := range b.ids() {
			for i := range 8 {
				b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
			}
			b.write(id, "Films/x.mkv", "film x")
			b.write(id, "Films/v.mkv", "film v")
		}
		b.scan(true)
		b.passesLater(2)
		b.write("t2", name, "film w")
		b.write("t3", name, "film w")
		b.scan(true)
		return b
	}
	replace := func(t *testing.T, b *bench) {
		t.Helper()
		if err := b.gatedView().Rename(t.Context(), "Films/v.mkv", name, false, viewer); err != nil {
			t.Fatal(err)
		}
	}
	settled := func(t *testing.T, b *bench) {
		t.Helper()
		b.passesLater(6)
		holds(t, b, name, everywhere(b, "film v"), 0)
		holds(t, b, "Films/v.mkv", everywhere(b, "absent"), 0)
		if left := b.openViewOps(); len(left) > 0 {
			t.Errorf("operations of the view never taken in: %+v", left)
		}
	}
	for _, direct := range []string{"propagate", "restore"} {
		t.Run("a file copied there, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.write("t1", name, "put there directly")
			replace(t, b)
			settled(t, b)
			if n := inTrash(b, name, "overwritten"); n != 3 {
				t.Errorf("%d files are in the trash as overwritten, want the one put there and the film's two copies", n)
			}
		})
		t.Run("another film moved there, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.rename("t1", "Films/x.mkv", name)
			replace(t, b)
			settled(t, b)
		})
		t.Run("saved through the view first, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			saveThroughView(t, b, "t2", name, "film w, saved")
			b.write("t1", name, "put there directly")
			replace(t, b)
			settled(t, b)
		})
		t.Run("nothing there, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			replace(t, b)
			settled(t, b)
			if over, gone := inTrash(b, name, "overwritten"), inTrash(b, name, "deleted"); over != 1 || gone != 1 {
				t.Errorf("%d copies are in the trash as overwritten and %d as deleted, want the one presented, then the other", over, gone)
			}
		})
		t.Run("a copy of it there, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.write("t1", name, "film w")
			b.scan(true)
			replace(t, b)
			settled(t, b)
			if over, gone := inTrash(b, name, "overwritten"), inTrash(b, name, "deleted"); over != 1 || gone != 2 {
				t.Errorf("%d copies are in the trash as overwritten and %d as deleted, want the one there, then the others", over, gone)
			}
		})
		t.Run("a replica to make there, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.exec("INSERT INTO copies(file_id, disk_id, state, created_by, first_seen_ns) SELECT id, 't1', 'pending', 'atoll', 1 FROM files WHERE lpath = CAST(? AS BLOB)", name)
			b.write("t1", name, "put there directly")
			replace(t, b)
			settled(t, b)
		})
		t.Run("its copy there behind, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.write("t1", name, "film w")
			b.scan(true)
			b.gone[b.dirs["t1"]] = true
			b.rename("t2", name, "Films/z.mkv")
			b.rename("t3", name, "Films/z.mkv")
			b.passesLater(2)
			b.gone = map[string]bool{}
			b.write("t1", "Films/u.mkv", "film u")
			b.scan(true)
			b.write("t1", "Films/z.mkv", "put there directly")
			if err := b.gatedView().Rename(t.Context(), "Films/u.mkv", "Films/z.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.passesLater(1)
			for _, id := range []string{"t2", "t3"} {
				if got := b.readMedia(id, "Films/z.mkv"); got == "film w" {
					t.Errorf("%s still holds the film replaced after the first pass", id)
				}
			}
			b.passesLater(5)
			holds(t, b, "Films/z.mkv", everywhere(b, "film u"), 0)
			holds(t, b, name, everywhere(b, "absent"), 0)
		})
		t.Run("the film renamed away first, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			if err := b.gatedView().Rename(t.Context(), name, "Films/z.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			saveThroughView(t, b, "t1", name, "a new film")
			replace(t, b)
			settled(t, b)
			holds(t, b, "Films/z.mkv", everywhere(b, "film w"), 0)
			if n := inTrash(b, name, "overwritten"); n != 1 {
				t.Errorf("%d files of that name are in the trash as overwritten, want the new film alone", n)
			}
		})
		t.Run("then replaced again, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.write("t1", name, "put there directly")
			replace(t, b)
			if err := b.gatedView().Rename(t.Context(), "Films/x.mkv", name, false, viewer); err != nil {
				t.Fatal(err)
			}
			b.passesLater(6)
			holds(t, b, name, everywhere(b, "film x"), 0)
		})
		t.Run("then deleted, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.write("t1", name, "put there directly")
			replace(t, b)
			if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
				t.Fatal(err)
			}
			b.passesLater(6)
			holds(t, b, name, everywhere(b, "absent"), 0)
			holds(t, b, "Films/v.mkv", everywhere(b, "absent"), 0)
		})
		t.Run("a disk away, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.write("t1", name, "put there directly")
			replace(t, b)
			b.gone[b.dirs["t3"]] = true
			b.passesLater(3)
			b.gone = map[string]bool{}
			settled(t, b)
		})
		t.Run("a disk failed, "+direct, func(t *testing.T) {
			b := setup(t, direct)
			b.write("t1", name, "put there directly")
			replace(t, b)
			b.neverReadAgain("failed", "t3")
			b.passesLater(6)
			holds(t, b, name, map[string]string{"t1": "film v", "t2": "film v", "t3": "film w"}, 0)
		})
	}
	for _, tc := range []struct {
		name string
		do   func(b *bench)
		want map[string]string
	}{
		{"the film in conflict", func(b *bench) {
			b.write("t2", name, "film w, one")
			b.write("t3", name, "film w, two!")
			b.passesLater(3)
			b.realClock()
		}, map[string]string{"t2": "film w, one", "t3": "film w, two!"}},
		{"the film corrupt, in conflict too", func(b *bench) {
			b.write("t2", name, "film w, one")
			b.write("t3", name, "film w, two!")
			b.passesLater(3)
			b.exec("UPDATE files SET state = 'corrupt', conflict_held = 1 WHERE lpath = CAST(? AS BLOB)", name)
			b.realClock()
		}, map[string]string{"t2": "film w, one", "t3": "film w, two!"}},
		{"a copy edited before", func(b *bench) {
			b.write("t3", name, "film w, edited")
		}, map[string]string{"t3": "film w, edited"}},
		{"a copy edited before, its size and its modification time kept", func(b *bench) {
			at := b.mtimeOf("t3", name)
			b.write("t3", name, "film W")
			b.touch("t3", name, at)
		}, map[string]string{"t3": "film W"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := actsBench(t, "propagate")
			b.write("t2", name, "film w")
			b.write("t3", name, "film w")
			b.scan(true)
			b.realClock()
			tc.do(b)
			pastTick()
			b.write("t1", name, "put there directly")
			if err := b.gatedView().Rename(t.Context(), "A/g.mkv", name, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.passesLater(6)
			for id, want := range tc.want {
				if got := b.readMedia(id, name); got != want {
					t.Errorf("%s holds %q, want %q kept", id, got, want)
				}
			}
			if got := b.readMedia("t1", name); got != "film A/g" {
				t.Errorf("t1 holds %q, want the film renamed there", got)
			}
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 1 {
				t.Errorf("%d files are in conflict, want the one", n)
			}
		})
	}
	for _, between := range []bool{true, false} {
		t.Run(fmt.Sprintf("the film saved again since, a pass between %t", between), func(t *testing.T) {
			b := actsBench(t, "propagate")
			b.rename("t2", "A/g.mkv", "B/h.mkv")
			b.passLater()
			b.write("t1", "B/h.mkv", "edited h")
			saveThroughView(t, b, "t2", "B/h.mkv", "saved once")
			if between {
				b.passLater()
			}
			saveThroughView(t, b, "t3", "B/h.mkv", "saved last")
			b.passesLater(6)
			holds(t, b, "B/h.mkv", map[string]string{"t1": "edited h", "t2": "absent", "t3": "saved last"}, 1)
		})
	}
	t.Run("the film changed since", func(t *testing.T) {
		b := actsBench(t, "propagate")
		b.write("t2", name, "film w")
		b.scan(true)
		b.realClock()
		b.write("t1", name, "put there directly")
		if err := b.gatedView().Rename(t.Context(), "A/g.mkv", name, false, viewer); err != nil {
			t.Fatal(err)
		}
		pastTick()
		b.write("t2", name, "film w, edited since")
		b.passesLater(6)
		if got := b.readMedia("t2", name); got != "film w, edited since" {
			t.Errorf("t2 holds %q, want the edit kept", got)
		}
		if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 1 {
			t.Errorf("%d files are in conflict, want the one changed directly since", n)
		}
	})
}

func TestAVersionMovedBackDirectlyFromTheNameItWasReplacedAtStays(t *testing.T) {
	const from, to = "SB/h.mkv", "SB/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, back := range []string{from, "SB/z.mkv", ""} {
			t.Run(direct+", to "+back, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					for i := range 8 {
						b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
					}
					b.write(id, to, "film g")
					b.write(id, from, "film h")
				}
				b.scan(true)
				b.passesLater(2)
				if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
					t.Fatal(err)
				}
				saveThroughView(t, b, "t3", to, "the film saved")
				want := "film h"
				if back != "" {
					b.rename("t1", to, back)
				} else {
					back, want = from, "a new film"
					b.write("t1", from, want)
				}
				b.passesLater(6)
				holds(t, b, to, everywhere(b, "the film saved"), 0)
				holds(t, b, back, everywhere(b, want), 0)
				if left := b.openViewOps(); len(left) > 0 {
					t.Errorf("operations of the view never taken in: %+v", left)
				}
				for _, name := range []string{to, back} {
					if e, err := b.treeOf().Lookup(t.Context(), name); err != nil || e == nil {
						t.Errorf("the view presents nothing at %s: %v", name, err)
					}
				}
			})
		}
	}
}

func TestAVersionIsBackAtItsPlaceByItsInodeAlone(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "SB/h.mkv", "film h")
	b.scan(true)
	key := b.text("SELECT file_key FROM copies WHERE disk_id = 't1'")
	look := func(disk, key string) bool {
		t.Helper()
		back, err := unitPass(t, b, nil).atItsPlace(t.Context(), &viewVersion{disk: disk, name: "SB/g.mkv", key: key})
		if err != nil {
			t.Fatal(err)
		}
		return back
	}
	if !look("t1", key) {
		t.Error("the version the catalog holds at its place reads as gone")
	}
	if look("t1", "") || look("t2", key) {
		t.Error("a version with no inode, or of another disk, reads as back at its place")
	}
	b.rename("t1", "SB/h.mkv", "SB/z.mkv")
	b.write("t1", "SB/h.mkv", "another film")
	if look("t1", key) {
		t.Error("another film at the version's place reads as the version")
	}
}

// Of a file's copies, or of the files at one name, that the view alone put there, each on a disk of its own, the one
// its journal put there last is the version; the others are versions it replaced, and go to the trash, `overwritten`
// (specs.md §21.2; conformance/models/README.md, flaw 117, the maintainer's remedy of 2026-12-19, "the last replaces").
// Before, the two made a conflict, and the view's operations there stayed open until the user resolved it.
func TestTheLastFileTheViewPutAtANameReplacesThoseItPutThereBefore(t *testing.T) {
	const name = "A/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		t.Run("two saves, "+direct, func(t *testing.T) {
			b := actsBench(t, direct)
			saveThroughView(t, b, "t1", name, "the version saved 0")
			saveThroughView(t, b, "t2", name, "the version saved 1")
			settlesThroughView(t, b)
			holds(t, b, name, everywhere(b, "the version saved 1"), 0)
			if n := inTrash(b, name, "overwritten"); n != 4 {
				t.Errorf("%d versions are in the trash as overwritten, want the three copies and the first save", n)
			}
		})
		t.Run("three saves, "+direct, func(t *testing.T) {
			b := actsBench(t, direct)
			for i, id := range b.ids() {
				saveThroughView(t, b, id, name, fmt.Sprintf("the version saved %d", i))
			}
			settlesThroughView(t, b)
			holds(t, b, name, everywhere(b, "the version saved 2"), 0)
		})
		t.Run("back to the first disk, "+direct, func(t *testing.T) {
			b := actsBench(t, direct)
			for i, id := range []string{"t1", "t2", "t1"} {
				saveThroughView(t, b, id, name, fmt.Sprintf("the version saved %d", i))
			}
			settlesThroughView(t, b)
			holds(t, b, name, everywhere(b, "the version saved 2"), 0)
		})
		t.Run("a copy written in place, then a save, "+direct, func(t *testing.T) {
			b := actsBench(t, direct)
			b.realClock()
			disk := writeInPlaceThroughView(t, b, name, "written in place through the view")
			other := slices.DeleteFunc(b.ids(), func(id string) bool { return id == disk })[0]
			saveThroughView(t, b, other, name, "the version saved")
			settlesThroughView(t, b)
			holds(t, b, name, everywhere(b, "the version saved"), 0)
		})
		t.Run("two saves of a new name, "+direct, func(t *testing.T) {
			b := actsBench(t, direct)
			saveThroughView(t, b, "t1", "A/new.mkv", "the version saved 0")
			saveThroughView(t, b, "t2", "A/new.mkv", "the version saved 1")
			settlesThroughView(t, b)
			holds(t, b, "A/new.mkv", everywhere(b, "the version saved 1"), 0)
		})
		t.Run("two saves, then a deletion, "+direct, func(t *testing.T) {
			b := actsBench(t, direct)
			saveThroughView(t, b, "t1", name, "the version saved 0")
			saveThroughView(t, b, "t2", name, "the version saved 1")
			actThroughView(t, b, viewAct{name, ""})
			settlesThroughView(t, b, name)
			holds(t, b, name, everywhere(b, "absent"), 0)
		})
		t.Run("two saves, then a rename, "+direct, func(t *testing.T) {
			b := actsBench(t, direct)
			saveThroughView(t, b, "t1", name, "the version saved 0")
			saveThroughView(t, b, "t2", name, "the version saved 1")
			actThroughView(t, b, viewAct{name, "A/moved.mkv"})
			settlesThroughView(t, b, name)
			holds(t, b, "A/moved.mkv", everywhere(b, "the version saved 1"), 0)
		})
	}
	t.Run("two files renamed onto a third", func(t *testing.T) {
		b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
		b.write("t1", "B/g.mkv", "the film B/g")
		b.write("t2", "B/h.mkv", "the long film B/h")
		b.write("t3", name, "film A/g")
		b.scan(true)
		settlesThroughView(t, b)
		pastTick()
		actThroughView(t, b, viewAct{"B/h.mkv", name}, viewAct{"B/g.mkv", name})
		settlesThroughView(t, b, "B/g.mkv", "B/h.mkv")
		holds(t, b, name, everywhere(b, "the film B/g"), 0)
	})
}

// A version the view replaced on another disk, written into directly since, its change time past the replacement's, is
// a version of its own: the two are a conflict, as before, and nothing of either goes.
func TestAVersionTheViewReplacedThatChangedSinceIsAConflict(t *testing.T) {
	const name = "A/g.mkv"
	b := actsBench(t, "propagate")
	saveThroughView(t, b, "t1", name, "the version saved 0")
	saveThroughView(t, b, "t2", name, "the version saved 1")
	b.write("t1", name, "the version saved 0, then written into")
	for range 4 {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		b.pass()
	}
	if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 1 {
		t.Errorf("%d files are in conflict, want the one changed directly since", n)
	}
	if got := b.readMedia("t1", name); got != "the version saved 0, then written into" {
		t.Errorf("t1 holds %q", got)
	}
	if got := b.readMedia("t2", name); got != "the version saved 1" {
		t.Errorf("t2 holds %q", got)
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone'"); n == 0 {
		t.Error("the view's operations were taken in, though the conflict there is not resolved")
	}
}

// While the clock guard stands, no change time tells a version the view replaced from one written into since: it stays, and
// its name waits, until the clock is right again (specs.md §15.6, §21.2).
func TestAVersionTheViewReplacedWaitsWhileTheClockIsBehind(t *testing.T) {
	const name = "A/g.mkv"
	b := actsBench(t, "propagate")
	saveThroughView(t, b, "t1", name, "the version saved 0")
	saveThroughView(t, b, "t2", name, "the version saved 1")
	b.realClock()
	b.now += settleNS + 60_000_000_000
	newest := b.clockSetBack(time.Hour)
	for range 2 {
		b.pass()
		if got := b.readMedia("t1", name); got != "the version saved 0" {
			t.Fatalf("t1 holds %q while the clock is behind", got)
		}
		if got := b.readMedia("t3", name); got != "film A/g" {
			t.Fatalf("t3 holds %q while the clock is behind", got)
		}
	}
	b.exec("DELETE FROM events WHERE ts_ns = ?", newest)
	settlesThroughView(t, b)
	holds(t, b, name, everywhere(b, "the version saved 1"), 0)
}

// A version the view replaced goes only while the file that replaced it is where the view put it: its disk away, the
// name waits and nothing is copied over it; that file taken away directly, it may be the last copy left of the file, and
// it stays.
func TestAVersionTheViewReplacedStaysWithoutTheOneThatReplacedIt(t *testing.T) {
	const name = "A/g.mkv"
	two := func(t *testing.T, direct string) *bench {
		b := actsBench(t, direct)
		saveThroughView(t, b, "t1", name, "the version saved 0")
		saveThroughView(t, b, "t2", name, "the version saved 1")
		return b
	}
	t.Run("its disk away", func(t *testing.T) {
		b := two(t, "propagate")
		b.gone[b.dirs["t2"]] = true
		for range 3 {
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
			if got := b.readMedia("t1", name); got != "the version saved 0" {
				t.Fatalf("t1 holds %q while t2, which holds what replaced it, is away", got)
			}
			if got := b.readMedia("t3", name); got != "film A/g" {
				t.Fatalf("t3 holds %q while t2 is away", got)
			}
		}
		b.gone = map[string]bool{}
		settlesThroughView(t, b)
		holds(t, b, name, everywhere(b, "the version saved 1"), 0)
	})
	t.Run("its own disk away", func(t *testing.T) {
		b := two(t, "propagate")
		b.gone[b.dirs["t1"]] = true
		for range 3 {
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
		}
		if got := b.readMedia("t3", name); got != "the version saved 1" {
			t.Errorf("t3 holds %q, want what the view put there last", got)
		}
		if got := b.readMedia("t1", name); got != "the version saved 0" {
			t.Errorf("t1, away, holds %q", got)
		}
		b.gone = map[string]bool{}
		settlesThroughView(t, b)
		holds(t, b, name, everywhere(b, "the version saved 1"), 0)
	})
	t.Run("its own disk failed", func(t *testing.T) {
		// What the view put there went with the disk: its operation is taken in, and waits for nothing there.
		b := two(t, "propagate")
		b.config.Disks[0].State = config.DiskFailed
		settlesThroughView(t, b)
		for _, id := range []string{"t2", "t3"} {
			if got := b.readMedia(id, name); got != "the version saved 1" {
				t.Errorf("%s holds %q, want what the view put there last", id, got)
			}
		}
	})
	t.Run("its disk away, the first written in place", func(t *testing.T) {
		b := actsBench(t, "propagate")
		b.realClock()
		disk := writeInPlaceThroughView(t, b, name, "written in place through the view")
		other := slices.DeleteFunc(b.ids(), func(id string) bool { return id == disk })[0]
		saveThroughView(t, b, other, name, "the version saved")
		b.gone[b.dirs[other]] = true
		for range 3 {
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
			if got := b.readMedia(disk, name); got != "written in place through the view" {
				t.Fatalf("%s holds %q while %s, which holds what replaced it, is away", disk, got, other)
			}
			if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone' AND kind = 'write'"); n != 1 {
				t.Fatalf("%d writes of the view wait, want the one whose version is still there", n)
			}
		}
		b.gone = map[string]bool{}
		settlesThroughView(t, b)
		holds(t, b, name, everywhere(b, "the version saved"), 0)
	})
	t.Run("its disk failed", func(t *testing.T) {
		// The version saved last went with that disk and replaced nothing: the one saved before it stays (flaw 132).
		b := two(t, "propagate")
		b.config.Disks[1].State = config.DiskFailed
		settlesThroughView(t, b)
		for _, id := range []string{"t1", "t3"} {
			if got := b.readMedia(id, name); got != "the version saved 0" {
				t.Errorf("%s holds %q, want the version saved before the one lost", id, got)
			}
		}
		if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't1'"); n != 1 {
			t.Errorf("t1's trash holds %d versions, want its first", n)
		}
	})
	t.Run("its disk failed, the first written in place", func(t *testing.T) {
		b := actsBench(t, "propagate")
		b.realClock()
		disk := writeInPlaceThroughView(t, b, name, "written in place through the view")
		other := slices.DeleteFunc(b.ids(), func(id string) bool { return id == disk })[0]
		saveThroughView(t, b, other, name, "the version saved")
		b.config.Disks[slices.Index(b.ids(), other)].State = config.DiskFailed
		settlesThroughView(t, b)
		for _, id := range b.ids() {
			if got := b.readMedia(id, name); id != other && got != "written in place through the view" {
				t.Errorf("%s holds %q, want what was written before the version lost", id, got)
			}
		}
	})
	for _, direct := range []string{"propagate", "restore"} {
		t.Run("taken away directly, "+direct, func(t *testing.T) {
			b := two(t, direct)
			b.remove("t2", name)
			settlesThroughView(t, b)
			holds(t, b, name, everywhere(b, "the version saved 0"), 0)
		})
	}
	t.Run("replaced directly", func(t *testing.T) {
		b := two(t, "propagate")
		b.write("t2", "A/tmp", "the version saved directly")
		b.rename("t2", "A/tmp", name)
		settlesThroughView(t, b)
		holds(t, b, name, everywhere(b, "the version saved directly"), 0)
	})
}

// A version the view replaced whose disk cannot send it to the trash counts as gone, so that the file it was replaced
// by is protected, and goes once the disk can; the view's operations at its name are taken in then.
func TestAVersionTheViewReplacedOnAReadOnlyDiskGoesOnceItCan(t *testing.T) {
	const name = "A/g.mkv"
	b := actsBench(t, "propagate")
	saveThroughView(t, b, "t1", name, "the version saved 0")
	saveThroughView(t, b, "t2", name, "the version saved 1")
	b.ro[b.dirs["t1"]] = true
	for range 4 {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		b.pass()
		if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone' AND disk_id = 't1'"); n == 0 {
			t.Fatal("the view's operations on t1 were taken in, its version still there")
		}
	}
	if got := b.readMedia("t3", name); got != "the version saved 1" {
		t.Errorf("t3 holds %q, want what the view put there last", got)
	}
	if got := b.readMedia("t1", name); got != "the version saved 0" {
		t.Errorf("t1, read-only, holds %q", got)
	}
	if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
		t.Error("a file is in conflict")
	}
	b.ro = map[string]bool{}
	settlesThroughView(t, b)
	holds(t, b, name, everywhere(b, "the version saved 1"), 0)
}

// So does one written in place through the view, whose write alone names it.
func TestAVersionWrittenThroughTheViewThenReplacedWaitsOnAReadOnlyDisk(t *testing.T) {
	const name = "A/g.mkv"
	b := actsBench(t, "propagate")
	b.realClock()
	disk := writeInPlaceThroughView(t, b, name, "written in place through the view")
	other := slices.DeleteFunc(b.ids(), func(id string) bool { return id == disk })[0]
	saveThroughView(t, b, other, name, "the version saved")
	b.ro[b.dirs[disk]] = true
	for range 4 {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		b.pass()
		if got := b.readMedia(disk, name); got != "written in place through the view" {
			t.Fatalf("%s, read-only, holds %q", disk, got)
		}
		if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone' AND kind = 'write'"); n != 1 {
			t.Fatalf("%d writes of the view wait, want the one whose version is still there", n)
		}
	}
	b.ro = map[string]bool{}
	settlesThroughView(t, b)
	holds(t, b, name, everywhere(b, "the version saved"), 0)
}

// A dry run says what a pass would do: the version the view replaced to the trash, and the save of the last one; it
// sends nothing.
func TestADryRunSaysTheVersionTheViewReplacedGoes(t *testing.T) {
	const name = "A/g.mkv"
	b := actsBench(t, "propagate")
	saveThroughView(t, b, "t1", name, "the version saved 0")
	saveThroughView(t, b, "t2", name, "the version saved 1")
	b.realClock()
	b.now += settleNS + 60_000_000_000
	dry := b.dryPass()
	if got := b.readMedia("t1", name); got != "the version saved 0" {
		t.Fatalf("a dry run left t1 with %q", got)
	}
	want := []Operation{{Disk: "t1", Kind: KindTrash, Path: name, Reason: "overwritten", Outcome: OutcomeToTrash}}
	if !slices.Equal(dry.Operations, want) {
		t.Errorf("the dry run does %+v, want %+v", dry.Operations, want)
	}
	if slices.ContainsFunc(dry.Decisions, func(d Decision) bool { return d.Kind == "conflict" }) {
		t.Errorf("the dry run decides %+v, a conflict the pass would not make", dry.Decisions)
	}
}

// And that it cannot, on a disk that is read-only.
func TestADryRunSaysTheVersionTheViewReplacedWaitsOnAReadOnlyDisk(t *testing.T) {
	const name = "A/g.mkv"
	b := actsBench(t, "propagate")
	saveThroughView(t, b, "t1", name, "the version saved 0")
	saveThroughView(t, b, "t2", name, "the version saved 1")
	b.ro[b.dirs["t1"]] = true
	b.realClock()
	b.now += settleNS + 60_000_000_000
	dry := b.dryPass()
	want := Operation{Disk: "t1", Kind: KindTrash, Path: name, Reason: "overwritten", Outcome: OutcomeUnavailable}
	if !slices.Contains(dry.Operations, want) {
		t.Errorf("the dry run does %+v, want %+v among them", dry.Operations, want)
	}
}

// A pass killed as it sends a version the view replaced to the trash, before the move or once it is made, ends as one
// that was not.
func TestAPassKilledAsItSendsAVersionTheViewReplaced(t *testing.T) {
	const name = "A/g.mkv"
	for _, point := range []string{"journaled"} {
		t.Run(point, func(t *testing.T) {
			b := actsBench(t, "propagate")
			saveThroughView(t, b, "t1", name, "the version saved 0")
			saveThroughView(t, b, "t2", name, "the version saved 1")
			b.realClock()
			b.now += settleNS + 60_000_000_000
			stop := errors.New("killed")
			b.at[point] = func() { panic(stop) } //nolint:forbidigo // what stands for kill -9
			func() {
				defer func() {
					if r := recover(); r != stop { //nolint:errorlint // the very value
						t.Fatalf("the pass was not killed: %v", r)
					}
				}()
				b.pass()
			}()
			settlesThroughView(t, b)
			holds(t, b, name, everywhere(b, "the version saved 1"), 0)
		})
	}
}

func TestReplacedElsewhereReadsNoVersionThatCameSince(t *testing.T) {
	const name = "Films/w.mkv"
	b := actsBench(t, "propagate")
	b.write("t1", name, "film w")
	b.write("t3", name, "film w")
	b.scan(true)
	b.exec("INSERT INTO copies(file_id, disk_id, state, created_by, first_seen_ns) SELECT id, 't2', 'pending', 'atoll', 1 FROM files WHERE lpath = CAST(? AS BLOB)", name)
	b.exec("UPDATE files SET updated_ns = 1")
	id := int64(b.count("SELECT id FROM files WHERE lpath = CAST(? AS BLOB)", name))
	key := func(disk string) string {
		return b.text("SELECT file_key FROM copies WHERE disk_id = ? AND file_id = ?", disk, id)
	}
	const replace, write = catalog.ViewReplace, catalog.ViewWrite
	op := func(n int64, kind, disk, key string) catalog.ViewOp {
		v := catalog.ViewOp{ID: n, Kind: kind, Disk: disk, Path: name, FileKey: key, State: catalog.OpDone, AtNS: n}
		if kind == replace {
			v.Path, v.Path2, v.OpDisk = "Films/v.mkv", name, disk
			v.Presented = sql.NullInt64{Int64: id, Valid: true}
		}
		return v
	}
	both := []string{"t1 " + key("t1"), "t3 " + key("t3")}
	for _, tc := range []struct {
		name string
		open []catalog.ViewOp
		want []string
	}{
		{"nothing since", []catalog.ViewOp{op(1, replace, "t2", "7")}, both},
		{"what the file holds saved since", []catalog.ViewOp{op(1, replace, "t2", "7"), op(2, replace, "t3", key("t3"))}, nil},
		{"what the file holds saved before", []catalog.ViewOp{op(1, write, "t3", key("t3")), op(2, replace, "t2", "7")}, both},
		{"the same inode on another disk since", []catalog.ViewOp{op(1, replace, "t2", "7"), op(2, write, "t2", key("t3"))}, both},
		{"a write of no inode where a replica is to make", []catalog.ViewOp{op(1, replace, "t2", "7"), op(2, write, "t2", "")}, both},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := unitPass(t, b, nil)
			p.viewOps = tc.open
			out, err := p.replacedElsewhere(t.Context(), tc.open)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, v := range tc.open {
				for _, l := range out[v.ID] {
					got = append(got, l.disk+" "+l.key)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("the copies replaced are %q, want %q", got, tc.want)
			}
		})
	}
}

// replacedVersions follows each file the view put somewhere through its later operations, and says what came after it.
func TestReplacedVersions(t *testing.T) {
	op := func(id int64, kind, disk, path, path2, key string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Disk: disk, Path: path, Path2: path2, FileKey: key, State: catalog.OpDone, AtNS: id * 10}
	}
	planned := func(v catalog.ViewOp) catalog.ViewOp {
		v.State = catalog.OpPlanned
		return v
	}
	onto := func(v catalog.ViewOp, trash string) catalog.ViewOp {
		v.OpDisk = trash
		return v
	}
	moved := func(v catalog.ViewOp, from string) catalog.ViewOp {
		v.Disk2 = from
		return v
	}
	undone := func(v catalog.ViewOp) catalog.ViewOp {
		v.State = catalog.OpUndone
		return v
	}
	folder := func(v catalog.ViewOp) catalog.ViewOp {
		v.Folder = true
		return v
	}
	const rename, replace, unlink, link, create, write, move = catalog.ViewRename, catalog.ViewReplace, catalog.ViewUnlink, catalog.ViewLink, catalog.ViewCreate, catalog.ViewWrite, catalog.ViewMove
	elsewhere := func(name string) map[int64][]*viewVersion {
		switch name {
		case "a copy the view put none over":
			return map[int64][]*viewVersion{1: {{disk: "t2", name: "n", key: "9"}}}
		case "a copy the view saved over":
			return map[int64][]*viewVersion{2: {{disk: "t2", name: "n", key: "9"}, {disk: "t3", name: "n", key: "8"}}}
		}
		return nil
	}
	for _, c := range []struct {
		name string
		open []catalog.ViewOp
		// want gives each, as disk, name, inode, the replacement after it and its time, then the last's disk and name,
		// "deleted" once the view deleted that one.
		want []string
	}{
		{"nothing replaced", []catalog.ViewOp{op(1, rename, "t1", "x", "n", "5")}, nil},
		{"a copy the view put none over", []catalog.ViewOp{op(1, replace, "t1", "x", "n", "5")}, []string{"t2 n 9 1 10 t1 n"}},
		{"a copy the view saved over", []catalog.ViewOp{op(1, replace, "t2", "s", "n", "6"), op(2, replace, "t1", "x", "n", "5")}, []string{"t2 n 6 2 20 t1 n", "t3 n 8 2 20 t1 n"}},
		{"two disks", []catalog.ViewOp{op(1, replace, "t1", "x", "n", "5"), op(2, replace, "t2", "y", "n", "6")}, []string{"t1 n 5 2 20 t2 n"}},
		{"one disk", []catalog.ViewOp{op(1, replace, "t1", "x", "n", "5"), op(2, replace, "t1", "y", "n", "6")}, nil},
		{"the first replacement of each counts", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), op(2, replace, "t2", "x", "n", "6"), op(3, replace, "t3", "y", "n", "7")},
			[]string{"t1 n  2 20 t3 n", "t2 n 6 3 30 t3 n"}},
		{"the trash of another disk took it", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), onto(op(2, replace, "t2", "x", "n", "6"), "t1")}, nil},
		{"a planned one is not made yet", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), planned(op(2, replace, "t2", "x", "n", "6"))}, nil},
		{"an undone one put nothing", []catalog.ViewOp{undone(op(1, create, "t1", "n", "", "")), op(2, replace, "t2", "x", "n", "6")}, nil},
		{"a folder is no version", []catalog.ViewOp{folder(op(1, rename, "t1", "x", "n", "5")), op(2, replace, "t2", "x", "n", "6")}, nil},
		{"on the replacement's own disk, the trash another's", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), onto(op(2, replace, "t1", "x", "n", "5"), "t3")}, nil},
		{"one replaced, then renamed on its disk, the other away", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), op(2, replace, "t2", "x", "n", "6"), op(3, rename, "t1", "n", "m", "5")},
			[]string{"t1 n  2 20 t2 n"}},
		{"written in place", []catalog.ViewOp{op(1, write, "t1", "n", "", ""), op(2, replace, "t2", "x", "n", "6")}, []string{"t1 n  2 20 t2 n"}},
		{"a rename, then written into", []catalog.ViewOp{op(1, rename, "t1", "x", "n", "5"), op(2, write, "t1", "n", "", ""), op(3, replace, "t2", "y", "n", "6")},
			[]string{"t1 n 5 3 30 t2 n"}},
		{"a hard link", []catalog.ViewOp{op(1, link, "t1", "x", "n", "5"), op(2, replace, "t2", "y", "n", "6")}, []string{"t1 n 5 2 20 t2 n"}},
		{"another name", []catalog.ViewOp{op(1, create, "t1", "m", "", ""), op(2, replace, "t2", "x", "n", "6")}, nil},
		{"renamed away before", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), op(2, rename, "t1", "n", "m", "5"), op(3, replace, "t2", "x", "n", "6")}, nil},
		{"deleted before", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), op(2, unlink, "t1", "n", "", "5"), op(3, replace, "t2", "x", "n", "6")}, nil},
		{"the last deleted", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), op(2, replace, "t2", "x", "n", "6"), op(3, unlink, "t2", "n", "", "6")},
			[]string{"t1 n  2 20 deleted"}},
		{"the last renamed", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), op(2, replace, "t2", "x", "n", "6"), op(3, rename, "t2", "n", "m", "6")},
			[]string{"t1 n  2 20 t2 m"}},
		{"the last renamed onto a name of its own disk", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), op(2, replace, "t2", "x", "n", "6"), op(3, replace, "t2", "n", "m", "6"), op(4, replace, "t2", "z", "m", "8")},
			[]string{"t1 n  2 20 t2 m"}},
		{"moved to another disk", []catalog.ViewOp{op(1, create, "t1", "n", "", ""), moved(op(2, move, "t3", "n", "", "5"), "t1"), op(3, replace, "t2", "x", "n", "6")},
			[]string{"t3 n  3 30 t2 n"}},
		{"a file whose inode is known, moved to another disk", []catalog.ViewOp{op(1, link, "t1", "x", "n", "5"), moved(op(2, move, "t3", "n", "", "5"), "t1"), op(3, replace, "t2", "x", "n", "6")},
			[]string{"t3 n  3 30 t2 n"}},
		{"by their replacements, then by disk", []catalog.ViewOp{op(1, create, "t3", "n", "", ""), op(2, create, "t1", "n", "", ""), op(3, create, "t1", "a", "", ""), op(4, replace, "t2", "x", "n", "6"), op(5, replace, "t2", "y", "a", "7")},
			[]string{"t1 n  4 40 t2 n", "t3 n  4 40 t2 n", "t1 a  5 50 t2 a"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for range 20 { // maps are read along the way: the order is the same each time
				var got []string
				for _, l := range replacedVersions(c.open, elsewhere(c.name)) {
					last := "deleted"
					if e := l.last(); !e.deleted {
						last = e.disk + " " + e.name
					}
					got = append(got, fmt.Sprintf("%s %s %s %d %d %s", l.disk, l.name, l.key, l.by, l.atNS, last))
				}
				if !slices.Equal(got, c.want) {
					t.Fatalf("got %q, want %q", got, c.want)
				}
			}
		})
	}
}

func TestASliceOfReadsLeavesAFileTheViewReplacedFromAnotherDisk(t *testing.T) {
	const name = "A/w.mkv"
	b := actsBench(t, "propagate")
	b.write("t2", name, "film w")
	b.scan(true)
	b.touch("t2", name, touchedNS)
	b.realClock()
	b.now += settleNS + 60_000_000_000
	out := b.passLater()
	if len(out.ToRead) != 1 {
		t.Fatalf("the pass leaves %+v to read, want the file touched", out.ToRead)
	}
	b.write("t1", name, "put there directly")
	if err := b.gatedView().Rename(t.Context(), "A/g.mkv", name, false, viewer); err != nil {
		t.Fatal(err)
	}
	b.realClock()
	b.now += settleNS + 60_000_000_000
	slice, _ := b.readChanged(out.ToRead, farNS)
	if len(slice.Decisions) != 0 {
		t.Errorf("the slice decides %+v", slice.Decisions)
	}
	settlesThroughView(t, b)
	holds(t, b, "A/g.mkv", everywhere(b, "absent"), 0)
	if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
		t.Errorf("%d files are in conflict", n)
	}
}

// A file a pass left to read, which the view then replaced twice, each on a disk of its own, waits for the next pass:
// the slice that reads it once found two versions, a conflict (specs.md §15.13).
func TestASliceOfReadsLeavesAFileTheViewReplacedOnTwoDisks(t *testing.T) {
	const name = "A/g.mkv"
	b := actsBench(t, "propagate")
	b.touch("t1", name, touchedNS)
	b.realClock()
	b.now += settleNS + 60_000_000_000
	out := b.passLater()
	if len(out.ToRead) != 1 {
		t.Fatalf("the pass leaves %+v to read, want the file touched", out.ToRead)
	}
	saveThroughView(t, b, "t1", name, "the version saved 0")
	saveThroughView(t, b, "t2", name, "the version saved 1")
	b.realClock()
	b.now += settleNS + 60_000_000_000
	slice, _ := b.readChanged(out.ToRead, farNS)
	if len(slice.Decisions) != 0 {
		t.Errorf("the slice decides %+v", slice.Decisions)
	}
	settlesThroughView(t, b)
	holds(t, b, name, everywhere(b, "the version saved 1"), 0)
}

// A file renamed through the view onto another, whose disk fails at the rename, the file replaced in the trash already:
// the view holds that name too until its reprise (EBUSY), which finishes the rename; a file saved there directly takes it
// all the same, and the reprise then undoes the replacement, the file back at its old name (flaw 122 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-19, "both names held, and undone if taken": before,
// what took the name kept the reprise from ending, and the view presented the file nowhere, for good).
func TestAReplacementLeftPlannedHoldsItsNewNameOrIsUndone(t *testing.T) {
	const from, to = "Films/x.mkv", "Shows/y.mkv"
	for _, form := range []string{"a file made through the view", "a folder made through the view", "a symbolic link made through the view", "a file saved directly"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, from, "the film")
			}
			b.write("t2", to, "the show")
			b.write("t3", to, "the show")
			b.scan(true)
			b.settle()
			b.realClock()
			pastTick()
			b.fail[b.dirs["t1"]] = func(call, _ string) error {
				if call == "rename" {
					return syscall.EIO
				}
				return nil
			}
			if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err == nil {
				t.Fatal("the rename went through")
			}
			delete(b.fail, b.dirs["t1"])
			w := b.gatedView()
			var err error
			switch form {
			case "a file made through the view":
				_, _, err = w.Create(t.Context(), to, 0o644, viewer)
			case "a folder made through the view":
				_, err = w.Mkdir(t.Context(), to, 0o755, viewer)
			case "a symbolic link made through the view":
				_, err = w.Symlink(t.Context(), to, "nowhere", viewer)
			default:
				b.write("t1", to, "saved directly")
			}
			saved := form == "a file saved directly"
			if !saved && !errors.Is(err, writer.ErrHeld) {
				t.Errorf("%s at the name held: %v", form, err)
			}
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			settlesThroughView(t, b)
			at, gone := to, from
			if saved {
				at, gone = from, ""
			}
			if b.presented(at) == "" || gone != "" && b.presented(gone) != "" {
				t.Errorf("the view presents %s from %q and %s from %q", from, b.presented(from), to, b.presented(to))
			}
			for _, id := range b.ids() {
				if got := b.readMedia(id, at); got != "the film" {
					t.Errorf("%s holds %q at %s", id, got, at)
				}
			}
			if saved && b.presented(to) == "" {
				t.Errorf("the view presents nothing at %s, where a file was saved", to)
			}
		})
	}
}
