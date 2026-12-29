package jobs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/view/writer"
)

func linkAwayBench(t *testing.T) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		b.write(id, "Shows/A/h.mkv", "film Shows/A/h.mkv")
	}
	return b
}

func (b *bench) linkAt(id, path string) string {
	b.t.Helper()
	target, err := os.Readlink(filepath.Join(b.dirs[id], "media", path))
	if err != nil {
		return "none"
	}
	return target
}

func putThroughView(t *testing.T, w *writer.Writer, how, path string) error {
	t.Helper()
	save := func(name string) error {
		f, _, err := w.Create(t.Context(), name, 0o644, viewer)
		if err != nil {
			return err
		}
		return f.Close()
	}
	switch how {
	case "create":
		return save(path)
	case "save":
		if err := save(path + ".save"); err != nil {
			t.Fatal(err)
		}
		err := w.Rename(t.Context(), path+".save", path, false, viewer)
		if err != nil {
			if uerr := w.Unlink(t.Context(), path+".save", viewer); uerr != nil {
				t.Fatal(uerr)
			}
		}
		return err
	case "mkdir":
		_, err := w.Mkdir(t.Context(), path, 0o755, viewer)
		return err
	case "symlink":
		_, err := w.Symlink(t.Context(), path, "other.mkv", viewer)
		return err
	default:
		_, err := w.Link(t.Context(), "Shows/A/h.mkv", path, viewer)
		return err
	}
}

func TestTheViewRefusesTheNameOfALinkOnADiskMissing(t *testing.T) {
	const at = "Shows/A/l.mkv"
	for _, made := range []string{"directly", "through the view, taken in", "through the view, not taken in"} {
		for _, how := range []string{"create", "save", "mkdir", "symlink", "link"} {
			t.Run(made+", "+how, func(t *testing.T) {
				b := linkAwayBench(t)
				if made == "directly" {
					if err := os.Symlink("h.mkv", filepath.Join(b.dirs["t1"], "media", at)); err != nil {
						t.Fatal(err)
					}
				}
				b.scan(true)
				b.passesLater(2)
				b.realClock()
				on := "t1"
				if made != "directly" {
					if _, err := b.gatedView().Symlink(t.Context(), at, "h.mkv", viewer); err != nil {
						t.Fatal(err)
					}
					for _, id := range b.ids() {
						if b.linkAt(id, at) != "none" {
							on = id
						}
					}
					pastTick()
				}
				if made == "through the view, taken in" {
					b.passesLater(2)
				}
				b.gone = map[string]bool{b.dirs[on]: true}
				b.passesLater(1)
				b.realClock()
				err := putThroughView(t, b.viewWithout(on), how, at)
				if err == nil || made != "through the view, not taken in" && !errors.Is(err, writer.ErrNoHandle) {
					t.Errorf("at the name of a link on a disk missing, the view answers %v, not that it may not write there", err)
				}
				b.gone = map[string]bool{}
				b.passesLater(1)
				restsAsTheDaemon(t, b)
				for _, id := range b.ids() {
					want := "none"
					if id == on {
						want = "h.mkv"
					}
					if got := b.linkAt(id, at); got != want {
						t.Errorf("%s: a link to %q at %s once the disk is back, want %q", id, got, at, want)
					}
				}
			})
		}
	}
}

func TestTheViewFreesTheNameOfALinkItsDiskIsLostOrItTookAway(t *testing.T) {
	const at = "Shows/A/l.mkv"
	for _, how := range []string{"retired", "unlinked", "renamed", "its folder renamed"} {
		t.Run(how, func(t *testing.T) {
			b := linkAwayBench(t)
			if err := os.Symlink("h.mkv", filepath.Join(b.dirs["t1"], "media", at)); err != nil {
				t.Fatal(err)
			}
			b.scan(true)
			b.passesLater(2)
			b.realClock()
			g := b.gatedView()
			var err error
			switch how {
			case "unlinked":
				err = g.Unlink(t.Context(), at, viewer)
			case "renamed":
				err = g.Rename(t.Context(), at, "Shows/A/m.mkv", false, viewer)
			case "its folder renamed":
				err = g.Rename(t.Context(), "Shows/A", "Shows/C", false, viewer)
			}
			if err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.gone = map[string]bool{b.dirs["t1"]: true}
			b.passesLater(1)
			if how == "retired" {
				b.neverReadAgain("retired", "t1")
				b.passesLater(1)
			}
			b.realClock()
			w := b.viewWithout("t1")
			if how == "its folder renamed" {
				if _, err := w.Mkdir(t.Context(), "Shows/A", 0o755, viewer); err != nil {
					t.Fatal(err)
				}
			}
			if err := putThroughView(t, w, "create", at); err != nil {
				t.Errorf("the view refuses a name no link on a disk missing holds any more: %v", err)
			}
			if how != "retired" {
				b.gone = map[string]bool{}
				b.passesLater(1)
			}
			restsAsTheDaemon(t, b)
			held := 0
			for _, id := range []string{"t2", "t3"} {
				if b.exists(id, "media/"+at) && b.linkAt(id, at) == "none" {
					held++
				}
			}
			if held == 0 {
				t.Errorf("the file made at the name is on no disk: %s", b.filesLine())
			}
		})
	}
}
