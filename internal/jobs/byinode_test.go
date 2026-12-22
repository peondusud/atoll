package jobs

import (
	"fmt"
	"strings"
	"syscall"
	"testing"
)

// A film B/h deleted through the view, a symbolic link made at its name through the view, then a file saved there
// through the view onto that link, which a pass takes in as B/h made again; B/h saved again through the view while
// that pass runs, after its look. What the view presented at B/h when the second save ran was its own file, which the
// pass took in as B/h's copy: the second save replaced B/h's version, a change of B/h, replicated (specs.md §21.2; flaw
// 156 of conformance/models/README.md, the maintainer's remedy of 2026-12-21, "by the inode"). Before, the second save
// read as replacing another file than B/h, the copy it replaced as gone: B/h held one copy, its replica changed at every
// pass, until the net, or for good with a disk taken out, as the passes never came to rest (the random test of the
// passes, seed 90150).
func TestASaveOverAFileTheViewMadeThatAPassTookInReplacesThatFile(t *testing.T) {
	for _, form := range []string{"a disk taken out", "a disk away and back", "every disk here"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Shows/B/g.mkv", "film Shows/B/g.mkv")
				b.write(id, "Shows/B/h.mkv", "film Shows/B/h.mkv")
			}
			b.scan(true)
			b.passesLater(2)
			away := ""
			if form != "every disk here" {
				away = "t2"
				b.gone[b.dirs[away]] = true
			}
			w := b.viewWithout(away)
			if err := w.Unlink(t.Context(), "Shows/B/h.mkv", viewer); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Symlink(t.Context(), "Shows/B/h.mkv", "nowhere", viewer); err != nil {
				t.Fatal(err)
			}
			saveWithout(t, b, away, "t1", "Shows/B/h.mkv", "saved 1 Shows/B/h.mkv")
			calls := 39
			b.fail = map[string]func(call, name string) error{b.dirs["t3"]: func(string, string) error {
				if calls--; calls == -1 {
					fail := b.fail
					b.fail = map[string]func(call, name string) error{}
					saveWithout(t, b, away, "t1", "Shows/B/h.mkv", "saved 2 Shows/B/h.mkv")
					b.fail = fail
				}
				return nil
			}}
			b.passesLater(1)
			b.fail = map[string]func(call, name string) error{}
			var lost []string
			if form == "a disk taken out" {
				b.neverReadAgain("retired", "t2")
				lost = []string{"t2"}
			}
			b.gone = map[string]bool{}
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			restsAsTheDaemon(t, b, lost...)
			held := 0
			for _, id := range b.ids() {
				switch got := b.readMedia(id, "Shows/B/h.mkv"); got {
				case "saved 2 Shows/B/h.mkv":
					held++
				case "absent":
				default:
					t.Errorf("%s holds %q at B/h: %s", id, got, b.filesLine())
				}
			}
			if held != 2 || strings.Contains(b.filesLine(), "/pending/") {
				t.Errorf("B/h is on %d disks: %s", held, b.filesLine())
			}
		})
	}
}

// A film A/g renamed through the view onto F/g, which its disk answers with an error that leaves the rename planned,
// never made; F/g, still itself there, renamed through the view onto B/h; then B/h saved through the view, on another
// disk. The view presented at B/h the film F/g's copy, which the passes took in as B/h's version: the save replaced
// that, a change of B/h, replicated (specs.md §21.2; flaw 156 of conformance/models/README.md, the maintainer's remedy
// of 2026-12-21, "by the inode"). Before, the journal followed the rename left planned and named A/g as the file the
// save replaced: B/h's replica changed at every pass, one copy short, until the net (the random test of the passes,
// seed 90446).
func TestASaveAfterARenameOfTheViewThatNeverRanReplacesTheFileTheViewPresented(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		b.write(id, "Films/g.mkv", "film Films/g.mkv")
	}
	for _, id := range []string{"t2", "t3"} {
		b.write(id, "Shows/A/g.mkv", "film Shows/A/g.mkv")
	}
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/B/h.mkv", "film Shows/B/h.mkv")
	}
	b.scan(true)
	b.passesLater(2)
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}
	if err := b.gatedView().Rename(t.Context(), "Shows/A/g.mkv", "Films/g.mkv", false, viewer); err == nil {
		t.Fatal("the rename the disk fails is made")
	}
	delete(b.fail, b.dirs["t2"])
	if err := b.gatedView().Rename(t.Context(), "Films/g.mkv", "Shows/B/h.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passesLater(2)
	saveWithout(t, b, "", "t1", "Shows/B/h.mkv", "saved 1 Shows/B/h.mkv")
	b.passesLater(1)
	if err := b.gatedView().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	restsAsTheDaemon(t, b)
	for _, id := range b.ids() {
		if got := b.readMedia(id, "Shows/B/h.mkv"); got != "saved 1 Shows/B/h.mkv" {
			t.Errorf("%s holds %q at B/h: %s", id, got, b.filesLine())
		}
		if got := b.readMedia(id, "Shows/A/g.mkv"); got != "film Shows/A/g.mkv" {
			t.Errorf("%s holds %q at A/g: %s", id, got, b.filesLine())
		}
		if got := b.readMedia(id, "Films/g.mkv"); got != "absent" {
			t.Errorf("%s holds %q at F/g: %s", id, got, b.filesLine())
		}
	}
}

// A film renamed through the view onto another, then saved twice there through the view, the second time while the
// pass that records the first runs, after its look at that disk: when the second save ran, the catalog knew no file by
// the inode it replaced, and the view's journal named the film renamed, as its operations said; that pass took the first
// save in as a file of its own, holding that inode. The second save replaced that file, as its inode says, a change of
// it, replicated (specs.md §21.2; flaw 156 of conformance/models/README.md, the maintainer's remedy of 2026-12-21, "by
// the inode"). Before, it read as replacing the film, the copy it replaced as left for another: the file's replica
// ended changed at every pass, until the net, then for good; found by the random test of the passes, seed 105794, a
// regression of this branch, never released.
func TestASaveOverOneAPassTookInSinceReplacesTheFileItsInodeNames(t *testing.T) {
	const ah, bg = "Shows/A/h.mkv", "Shows/B/g.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		b.write(id, ah, "film h")
	}
	b.write("t1", bg, "film g")
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), ah, bg, false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passesLater(2)
	pastTick()
	saveWithout(t, b, "", "t1", bg, "saved 1")
	pastTick()
	calls := 4
	b.fail = map[string]func(call, name string) error{b.dirs["t1"]: func(string, string) error {
		if calls--; calls == -1 {
			fail := b.fail
			b.fail = map[string]func(call, name string) error{}
			pastTick()
			saveWithout(t, b, "", "t1", bg, "saved 2")
			pastTick()
			b.fail = fail
		}
		return nil
	}}
	b.passesLater(1)
	b.fail = map[string]func(call, name string) error{}
	restsAsTheDaemon(t, b)
	for _, id := range b.ids() {
		if got := b.readMedia(id, bg); got != "saved 2" {
			t.Errorf("%s holds %q at %s: %s", id, got, bg, b.filesLine())
		}
		if got := b.readMedia(id, ah); got != "absent" {
			t.Errorf("%s holds %q at %s: %s", id, got, ah, b.filesLine())
		}
	}
}
