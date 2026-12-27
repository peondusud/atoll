package jobs

import (
	"fmt"
	"syscall"
	"testing"
	"time"
)

func besideTheRest(b *bench) {
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
	}
}

func TestTheFolderAtollMadeForAFilePutThereSinceStaysAtItsName(t *testing.T) {
	const ag, bh, ah, cg = "Shows/A/g.mkv", "Shows/B/h.mkv", "Shows/A/h.mkv", "Shows/C/g.mkv"
	for _, t3 := range []string{"away", "back", "retired"} {
		t.Run(t3, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
			besideTheRest(b)
			b.write("t1", ag, "film g")
			for _, id := range b.ids() {
				b.write(id, bh, "film h")
			}
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.now = time.Now().UnixNano()
			w := b.gatedView()
			if err := w.Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			if err := w.Unlink(t.Context(), cg, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.gone = map[string]bool{b.dirs["t3"]: true}
			b.passesLater(3)
			if b.exists("t2", "media/Shows/C") {
				t.Fatalf("t2 still holds the folder at its new name: %s", b.filesLine())
			}
			pastTick()
			b.rename("t1", bh, ah)
			pastTick()
			b.passesLater(2)
			if got := b.readMedia("t2", ah); got != "film h" {
				t.Fatalf("t2 holds %q at %s: %s", got, ah, b.filesLine())
			}
			for range 4 {
				if out := b.passesLater(1); len(out.Decisions) > 0 {
					t.Errorf("a later pass decides %+v", out.Decisions)
				}
				if got := b.readMedia("t2", ah); got != "film h" {
					t.Errorf("t2 holds %q at %s: %s", got, ah, b.filesLine())
				}
			}
			if t3 == "away" {
				return
			}
			b.gone = map[string]bool{}
			if t3 == "retired" {
				b.neverReadAgain(t3, "t3")
			}
			restsAsTheDaemon(t, b)
			for _, id := range b.ids() {
				if got := b.readMedia(id, ah); got != "film h" {
					t.Errorf("%s holds %q at %s: %s", id, got, ah, b.filesLine())
				}
			}
			if open := b.openViewOps(); len(open) > 0 {
				t.Errorf("no pass took in %+v", open)
			}
		})
	}
}

func TestAFileBroughtBelowARenameOfTheViewADiskMissedFollowsAtOnce(t *testing.T) {
	const ag, bg, bh, cg, ch, fg = "Shows/A/g.mkv", "Shows/B/g.mkv", "Shows/B/h.mkv", "Shows/C/g.mkv", "Shows/C/h.mkv", "Films/g.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	besideTheRest(b)
	b.write("t1", ag, "film a")
	b.write("t2", ag, "film a")
	b.write("t2", bg, "film b")
	b.write("t3", bg, "film b")
	b.write("t2", bh, "film h")
	b.write("t2", fg, "film f")
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.rename("t2", ag, bg)
	pastTick()
	b.fail = map[string]func(call, name string) error{b.dirs["t2"]: func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}}
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), "Shows/B", "Shows/C", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail = map[string]func(call, name string) error{}
	pastTick()
	b.write("t2", "Shows/C/other.mkv", "another")
	pastTick()
	b.rename("t3", cg, fg)
	pastTick()
	restsAsTheDaemon(t, b)
	for _, want := range []struct{ id, name, text string }{
		{"t1", cg, "film a"}, {"t2", cg, "film a"}, {"t2", ch, "film h"}, {"t2", "Shows/C/other.mkv", "another"}, {"t2", fg, "film f"}, {"t3", fg, "film b"},
	} {
		if got := b.readMedia(want.id, want.name); got != want.text {
			t.Errorf("%s holds %q at %s, want %q: %s", want.id, got, want.name, want.text, b.filesLine())
		}
	}
	if open := b.openViewOps(); len(open) > 0 {
		t.Errorf("no pass took in %+v", open)
	}
}
