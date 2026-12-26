package jobs

import (
	"errors"
	"fmt"
	"testing"

	"github.com/peondusud/atoll/internal/view/writer"
)

// Flaw 106 of conformance/models/README.md, the maintainer's remedy of 2026-12-18, "elsewhere": a file deleted through
// the view, its other copy waiting for the pass, is made again at its name through the view before that pass, the disk
// placement picks being the one that holds the copy that waits. A file's rename on that disk onto the name answers
// EXDEV, nothing changed, and the program copies instead; something new goes to another disk, where the name is free.
// The pass then sends the copy that waited to its trash, and the new version stays, made again (specs.md §15.10,
// §21.2). Before, each answered EEXIST, while the view presented nothing at the name.
func TestAFileMadeAgainThroughTheViewAtANameItDeletedGoesWhereTheNameIsFree(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := newBenchWith(t, fmt.Sprintf("[deletes]\ndirect = %q\n", direct), "t1", "t2")
			b.write("t1", "Films/a.mkv", "the old film")
			b.write("t2", "Films/a.mkv", "the old film")
			b.scan(true)
			w := b.viewOf()
			gone := b.presented("Films/a.mkv")
			waits := map[string]string{"t1": "t2", "t2": "t1"}[gone]
			if err := w.Unlink(t.Context(), "Films/a.mkv", viewer); err != nil {
				t.Fatal(err)
			}
			if !b.exists(waits, "media/Films/a.mkv") || b.presented("Films/a.mkv") != "" {
				t.Fatalf("once deleted through the view, %s holds no copy that waits, or the view presents one", waits)
			}
			// Placement picks the disk that holds the copy that waits: the other has less room.
			b.spaces = map[string][2]int64{b.dirs[gone]: {1 << 30, 1 << 28}}
			tmp, _, err := w.Create(t.Context(), "Films/a.tmp", 0o644, viewer)
			if err != nil {
				t.Fatal(err)
			}
			_ = tmp.Close()
			if tmp.OnDisk() != waits {
				t.Fatalf("the temporary file is on %s, want %s, the disk placement picks", tmp.OnDisk(), waits)
			}
			if err := w.Rename(t.Context(), "Films/a.tmp", "Films/a.mkv", false, viewer); !errors.Is(err, writer.ErrNameLeftThere) {
				t.Errorf("a rename onto the name on the disk that holds the copy that waits: %v, want %v", err, writer.ErrNameLeftThere)
			}
			if b.presented("Films/a.tmp") != waits || b.presented("Films/a.mkv") != "" {
				t.Errorf("the rename refused changed something: a.tmp on %q, a.mkv on %q", b.presented("Films/a.tmp"), b.presented("Films/a.mkv"))
			}
			f, _, err := w.Create(t.Context(), "Films/a.mkv", 0o644, viewer)
			if err != nil {
				t.Fatalf("a new file at the name deleted through the view: %v", err)
			}
			if _, err := f.WriteAt([]byte("the new film"), 0); err != nil {
				t.Fatal(err)
			}
			_ = f.Close()
			if f.OnDisk() != gone {
				t.Errorf("the new file is on %s, want %s, where the name is free", f.OnDisk(), gone)
			}
			// As mv does across two filesystems: the copy made, the source goes.
			if err := w.Unlink(t.Context(), "Films/a.tmp", viewer); err != nil {
				t.Fatal(err)
			}
			b.spaces = nil
			// What the view wrote has the times of the wall clock.
			b.realClock()
			for range 4 {
				b.pass()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("not taken in: %+v", open)
			}
			if got := b.presented("Films/a.mkv"); got == "" || b.read(got, "Films/a.mkv") != "the new film" {
				t.Errorf("the view presents Films/a.mkv from %q, want the new film", got)
			}
			for _, id := range []string{"t1", "t2"} {
				if b.exists(id, "media/Films/a.mkv") && b.read(id, "Films/a.mkv") != "the new film" {
					t.Errorf("%s holds %q at Films/a.mkv", id, b.read(id, "Films/a.mkv"))
				}
			}
			if got := b.count("SELECT count(*) FROM trash WHERE disk_id = ? AND lpath = CAST('Films/a.mkv' AS BLOB)", waits); got != 1 {
				t.Errorf("%d entries of the old film in the trash of %s, want the copy that waited", got, waits)
			}
			if got := b.filesLine(); got != "Films/a.mkv:t1/ok/"+map[string]string{"t1": "user", "t2": "atoll"}[gone]+" Films/a.mkv:t2/ok/"+map[string]string{"t1": "atoll", "t2": "user"}[gone] {
				t.Errorf("files %s, want the new film alone, on both disks", got)
			}
		})
	}
}

// Flaw 106, after a rename: a file renamed through the view, its other copy still at the old name until a pass, and a
// new file made at the old name through the view, placement picking that copy's disk: the new file goes where the name
// is free, and the pass takes the rename to the other copy and the new file to the other disk, nothing lost. Before,
// EEXIST.
func TestAFileMadeThroughTheViewAtTheOldNameOfARenameGoesWhereTheNameIsFree(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Films/a.mkv", "the film")
	b.write("t2", "Films/a.mkv", "the film")
	b.scan(true)
	w := b.viewOf()
	moved := b.presented("Films/a.mkv")
	other := map[string]string{"t1": "t2", "t2": "t1"}[moved]
	if err := w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists(other, "media/Films/a.mkv") {
		t.Fatalf("%s holds no copy at the old name", other)
	}
	b.spaces = map[string][2]int64{b.dirs[moved]: {1 << 30, 1 << 28}}
	f, _, err := w.Create(t.Context(), "Films/a.mkv", 0o644, viewer)
	if err != nil {
		t.Fatalf("a new file at the old name: %v", err)
	}
	if _, err := f.WriteAt([]byte("another film"), 0); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if f.OnDisk() != moved {
		t.Errorf("the new file is on %s, want %s, where the name is free", f.OnDisk(), moved)
	}
	b.spaces = nil
	b.realClock()
	for range 4 {
		b.pass()
		b.now += settleNS + 60_000_000_000
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("not taken in: %+v", open)
	}
	for _, id := range []string{"t1", "t2"} {
		if got := b.read(id, "Films/a.mkv") + ", " + b.read(id, "Films/b.mkv"); got != "another film, the film" {
			t.Errorf("%s holds %s at a.mkv and b.mkv", id, got)
		}
	}
	if got := b.count("SELECT count(*) FROM trash"); got != 0 {
		t.Errorf("%d entries in a trash", got)
	}
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ':' || state, ' ') FROM (SELECT lpath, state FROM files ORDER BY lpath)"); got != "Films/a.mkv:ok Films/b.mkv:ok" {
		t.Errorf("files %s", got)
	}
}

// Flaw 107 of conformance/models/README.md, the maintainer's remedy of 2026-12-18, "the view's journal": a file on t1
// and t2, deleted through the view, made again through the view before a pass on t3, which holds no copy of it. The
// walk finds t3's copy, where t3 has no row, before the pass decided the deletion: the view's journal, which holds the
// deletion at that path then the creation there on t3, says it is that file made again, as made-again-replaces says of
// a deletion decided (specs.md §15.10, §21.2): a change of the file, the old version going to the trash on every disk,
// the new one replicated. Before, the file was in conflict, the old version on t2 against the new on t3, and neither
// operation of the view was ever taken in.
func TestAFileMadeAgainThroughTheViewOnADiskWithNoCopyIsThatFileMadeAgain(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := newBenchWith(t, fmt.Sprintf("[deletes]\ndirect = %q\n", direct), "t1", "t2", "t3")
			b.write("t1", "Films/a.mkv", "the old film")
			b.write("t2", "Films/a.mkv", "the old film")
			b.scan(true)
			w := b.viewOf()
			if err := w.Unlink(t.Context(), "Films/a.mkv", viewer); err != nil {
				t.Fatal(err)
			}
			b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 30, 1 << 27}, b.dirs["t2"]: {1 << 30, 1 << 27}}
			f, _, err := w.Create(t.Context(), "Films/a.mkv", 0o644, viewer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteAt([]byte("the new film, longer"), 0); err != nil {
				t.Fatal(err)
			}
			_ = f.Close()
			if f.OnDisk() != "t3" {
				t.Fatalf("the new file is on %s, want t3", f.OnDisk())
			}
			b.spaces = nil
			b.realClock()
			for range 4 {
				b.pass()
				b.now += settleNS + 60_000_000_000
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ':' || state, ' ') FROM files"); got != "Films/a.mkv:ok" {
				t.Errorf("files %s, want the new film alone, ok", got)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("not taken in: %+v", open)
			}
			held := 0
			for _, id := range []string{"t1", "t2", "t3"} {
				if !b.exists(id, "media/Films/a.mkv") {
					continue
				}
				held++
				if got := b.read(id, "Films/a.mkv"); got != "the new film, longer" {
					t.Errorf("%s holds %q", id, got)
				}
			}
			if held < 2 {
				t.Errorf("the new film on %d disks", held)
			}
			if got := b.rows("SELECT disk_id AS x FROM trash WHERE lpath = CAST('Films/a.mkv' AS BLOB) ORDER BY disk_id"); got != "t1, t2" {
				t.Errorf("the old film in the trash of %q, want t1 and t2", got)
			}
		})
	}
}

func TestAFileSavedAgainWhereAnotherOnlyPassedIsThatFileMadeAgain(t *testing.T) {
	const g, h = "Films/g.mkv", "Films/h.mkv"
	for _, tc := range []struct {
		name          string
		decided, away bool
	}{{"at once", false, false}, {"after a pass", true, false}, {"its disk unplugged", false, true}, {"its disk unplugged after a pass", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
			for i := range 20 {
				b.write("t1", fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
			}
			for _, id := range []string{"t2", "t3"} {
				b.write(id, g, "film g")
				b.write(id, h, "film h")
			}
			b.scan(true)
			b.passesLater(2)
			b.realClock()
			actThroughView(t, b, viewAct{g, h}, viewAct{h, g})
			pastTick()
			b.realClock()
			if tc.decided {
				b.pass()
			}
			if tc.away {
				b.gone = map[string]bool{b.dirs["t2"]: true}
			}
			saveThroughView(t, b, "t1", h, "the new film h")
			b.passesLater(3)
			if got := b.readMedia("t3", h); got != "absent" {
				t.Errorf("t3 holds %q at %s", got, h)
			}
			b.gone = nil
			b.passesLater(4)
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ':' || state, ' ') FROM (SELECT lpath, state FROM files WHERE lpath < x'52' ORDER BY lpath)"); got != g+":unprotected "+h+":unprotected" {
				t.Errorf("files %s", got)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("not taken in: %+v", open)
			}
			for _, id := range []string{"t1", "t2", "t3"} {
				wantG, wantH := "film g", "absent"
				if id == "t1" {
					wantG, wantH = "absent", "the new film h"
				}
				if gotG, gotH := b.readMedia(id, g), b.readMedia(id, h); gotG != wantG || gotH != wantH {
					t.Errorf("%s holds %q and %q, want %q and %q", id, gotG, gotH, wantG, wantH)
				}
			}
		})
	}
}
