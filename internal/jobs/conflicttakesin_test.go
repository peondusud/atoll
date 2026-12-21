package jobs

import (
	"fmt"
	"syscall"
	"testing"
)

// The film F/g moved directly onto the name of B/h on a disk where B/h has no copy, B/h then in conflict, as a copy of
// B/g a user moved onto its name joined it; with, or without, B's folder then renamed through the view, which a disk
// misses, and F/g edited on another disk during the pass that follows. A file in conflict is a rival, or a holder, as
// any other: what moved there joins it as one more version, every version kept, and the passes come to rest (specs.md
// §15.12, Rivals; flaw 157 of conformance/models/README.md, the maintainer's remedy of 2026-12-21, "the conflict takes
// in"). Before, F/g waited path-taken at every pass, for good, its copy there hidden by the view, and with the folder's
// rename both files waited for one name (the random test of the passes, seed 92435).
func TestAFileMovedOntoTheNameOfAFileInConflictJoinsIt(t *testing.T) {
	for _, form := range []string{"with the folder renamed through the view", "edited during the pass", "directly alone"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Films/g.mkv", "film Films/g.mkv")
				b.write(id, "Shows/B/g.mkv", "film Shows/B/g.mkv")
			}
			b.write("t2", "Shows/B/h.mkv", "film Shows/B/h.mkv")
			b.scan(true)
			b.passesLater(2)
			b.rename("t3", "Shows/B/g.mkv", "Shows/B/h.mkv")
			pastTick()
			b.write("t1", "Shows/B/g.mkv", "edited 1 Shows/B/g.mkv")
			pastTick()
			b.passesLater(2)
			if got := b.text("SELECT state FROM files WHERE lpath = CAST('Shows/B/h.mkv' AS BLOB)"); got != "conflict" {
				t.Fatalf("B/h is %q before F/g moves there: %s", got, b.filesLine())
			}
			b.rename("t1", "Shows/B/g.mkv", "Shows/B/h.mkv")
			b.remove("t1", "Shows/B/h.mkv")
			b.rename("t1", "Films/g.mkv", "Shows/B/h.mkv")
			pastTick()
			at := "Shows/B/h.mkv"
			if form == "with the folder renamed through the view" {
				b.fail[b.dirs["t2"]] = func(call, _ string) error {
					if call == "rename" {
						return syscall.EIO
					}
					return nil
				}
				err := b.gatedView().Rename(t.Context(), "Shows/B", "Shows/A", false, viewer)
				delete(b.fail, b.dirs["t2"])
				if err != nil {
					t.Fatal(err)
				}
				at = "Shows/A/h.mkv"
				pastTick()
			}
			edited := false
			if form != "directly alone" {
				calls := 34
				b.fail = map[string]func(call, name string) error{b.dirs["t2"]: func(string, string) error {
					if calls--; calls == -1 {
						fail := b.fail
						b.fail = map[string]func(call, name string) error{}
						b.write("t3", "Films/g.mkv", "edited 2 Films/g.mkv")
						edited = true
						b.fail = fail
					}
					return nil
				}}
			}
			b.passesLater(1)
			b.fail = map[string]func(call, name string) error{}
			if form == "edited during the pass" && !edited {
				// The pass ended before its call there: the edit comes after it.
				b.write("t3", "Films/g.mkv", "edited 2 Films/g.mkv")
				edited = true
			}
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			restsAsTheDaemon(t, b)
			if got := b.text("SELECT state FROM files WHERE lpath = CAST(? AS BLOB)", at); got != "conflict" {
				t.Errorf("%s is %q: %s", at, got, b.filesLine())
			}
			want := map[string]string{"t1": "film Films/g.mkv", "t2": "film Shows/B/h.mkv", "t3": "film Shows/B/g.mkv"}
			for _, id := range b.ids() {
				if got := b.readMedia(id, at); got != want[id] {
					t.Errorf("%s holds %q at %s, want %q: %s", id, got, at, want[id], b.filesLine())
				}
				if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = ? AND f.lpath = CAST(? AS BLOB) AND c.old_lpath IS NULL", id, at); n != 1 {
					t.Errorf("%d copies of %s on %s: %s", n, at, id, b.filesLine())
				}
			}
			// An edit of F/g on a disk whose copy did not move stays, F/g a file of its own there.
			if got := b.readMedia("t3", "Films/g.mkv"); edited && got != "edited 2 Films/g.mkv" || !edited && got != "absent" {
				t.Errorf("t3 holds %q at F/g: %s", got, b.filesLine())
			}
		})
	}
}
