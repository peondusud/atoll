package jobs

import (
	"errors"
	"fmt"
	"testing"

	"github.com/peondusud/atoll/internal/view/writer"
)

// A file whose one copy is on a disk a pass found missing: Atoll's own view, which cannot present it, refuses to make or
// to rename anything onto its name, EROFS, as it does before a pass finds the disk missing, since a missing disk is never
// empty (invariant 4; specs.md §21.2; conformance/models/README.md, flaw 162, the maintainer's remedy of 2026-12-22,
// "refuse"). Back, the disk presents the file again, and a save replaces it as any other. Before, the save landed on
// another disk, and the file was in conflict once the disk came back, the view presenting the version before (the
// random test of the passes, seed 130342; in v0.1.1 too).
func TestTheViewRefusesTheNameOfAFileWhoseCopiesAreOnADiskMissing(t *testing.T) {
	for _, form := range []string{"create", "save", "mkdir", "symlink", "link"} {
		t.Run(form, func(t *testing.T) {
			const sag, sah = "Shows/A/g.mkv", "Shows/A/h.mkv"
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, sah, "film "+sah)
			}
			b.write("t1", sag, "film "+sag)
			b.scan(true)
			b.passesLater(2)
			b.gone = map[string]bool{b.dirs["t1"]: true}
			b.passesLater(1)
			w := b.viewWithout("t1")
			b.realClock()
			var err error
			switch form {
			case "create":
				var f *writer.File
				if f, _, err = w.Create(t.Context(), sag, 0o644, viewer); err == nil {
					_ = f.Close()
				}
			case "save":
				var f *writer.File
				if f, _, err = w.Create(t.Context(), sag+".save", 0o644, viewer); err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteAt([]byte("saved "+sag), 0); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				err = w.Rename(t.Context(), sag+".save", sag, false, viewer)
				// As a program does of its temporary file once its save failed.
				if uerr := w.Unlink(t.Context(), sag+".save", viewer); uerr != nil {
					t.Fatal(uerr)
				}
			case "mkdir":
				_, err = w.Mkdir(t.Context(), sag, 0o755, viewer)
			case "symlink":
				_, err = w.Symlink(t.Context(), sag, "h.mkv", viewer)
			case "link":
				_, err = w.Link(t.Context(), sah, sag, viewer)
			}
			if !errors.Is(err, writer.ErrNoHandle) {
				t.Errorf("the view's %s at a name its file holds on a disk missing answers %v, not that it may not write there", form, err)
			}
			for _, id := range []string{"t2", "t3"} {
				if got := b.readMedia(id, sag); got != "absent" {
					t.Errorf("%s holds %q at the name of a file on a disk missing", id, got)
				}
			}
			b.gone = map[string]bool{}
			b.passesLater(1)
			restsAsTheDaemon(t, b)
			if got := b.readMedia("t1", sag); got != "film "+sag {
				t.Errorf("t1 holds %q at A/g once back, not the film", got)
			}
			if state := b.text("SELECT state FROM files WHERE lpath = CAST('" + sag + "' AS BLOB)"); state == "conflict" {
				t.Errorf("A/g is in conflict once its disk is back: %s", b.filesLine())
			}
			if form != "save" {
				return
			}
			// Back, its disk presents it again: a save replaces it, as any other.
			g := b.gatedView()
			b.realClock()
			f, _, err := g.Create(t.Context(), sag+".save", 0o644, viewer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteAt([]byte("saved "+sag), 0); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.realClock()
			if err := g.Rename(t.Context(), sag+".save", sag, false, viewer); err != nil {
				t.Fatalf("a save at A/g once its disk is back: %v", err)
			}
			restsAsTheDaemon(t, b)
			for _, id := range []string{"t1", "t2", "t3"} {
				if got := b.readMedia(id, sag); got != "absent" && got != "saved "+sag {
					t.Errorf("%s holds %q at A/g after the save", id, got)
				}
			}
		})
	}
}

// The same file, its folder renamed through the view before its disk went missing, the rename not taken in yet: the view
// took the file from that name itself, and presents nothing there for its user's act, not for the disk missing; a file
// made at its old name is made (flaw 162's remedy, "refuse", which leaves out a name the view took away itself). Before,
// the folder's rename was never read, the comparison of its name with the path's a text with a blob, and the view
// refused the name.
func TestTheViewRefusesNoNameItTookAwayByAFolderRenameFromADiskMissing(t *testing.T) {
	const sag, sah = "Shows/A/g.mkv", "Shows/A/h.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		b.write(id, sah, "film "+sah)
	}
	b.write("t1", sag, "film "+sag)
	b.scan(true)
	b.passesLater(2)
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	b.gone = map[string]bool{b.dirs["t1"]: true}
	b.passesLater(1)
	if len(b.openViewOps()) == 0 {
		t.Fatal("the folder's rename was taken in with its disk missing")
	}
	w := b.viewWithout("t1")
	b.realClock()
	if _, err := w.Mkdir(t.Context(), "Shows/A", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	f, _, err := w.Create(t.Context(), sag, 0o644, viewer)
	if err != nil {
		t.Fatalf("the view refuses a name it took away itself, by a folder's rename: %v", err)
	}
	_ = f.Close()
}
