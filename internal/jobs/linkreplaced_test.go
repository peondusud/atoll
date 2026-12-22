package jobs

import (
	"os"
	"path/filepath"
	"testing"
)

// A link the view made, which a user's file takes the name of, or which goes, between a pass's look at it and the read
// of its target: the pass takes what is there now, and goes on. Before, it ended in an error, all it had left to do put
// off to the next one (the random test of the passes, seed 210137).
func TestALinkReplacedUnderAPassEndsNothing(t *testing.T) {
	const link = "Films/l.mkv"
	for _, how := range []string{"replaced", "removed"} {
		t.Run(how, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
			for _, id := range b.ids() {
				b.write(id, "Films/a.mkv", "film A")
				b.write(id, "Films/b.mkv", "film B")
			}
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.realClock()
			if _, err := b.gatedView().Symlink(t.Context(), link, "nowhere", viewer); err != nil {
				t.Fatal(err)
			}
			on := ""
			for _, id := range b.ids() {
				if _, err := os.Lstat(filepath.Join(b.dirs[id], "media", link)); err == nil {
					on = id
				}
			}
			reads := 0
			b.fail[b.dirs[on]] = func(call, name string) error {
				if call != "readlink" || name != filepath.Base(link) {
					return nil
				}
				if reads++; reads > 1 {
					return nil
				}
				at := filepath.Join(b.dirs[on], "media", link)
				if how == "removed" {
					return os.Remove(at)
				}
				return os.Rename(filepath.Join(b.dirs[on], "media", "Films/b.mkv"), at)
			}
			pastTick()
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
			if reads == 0 {
				t.Fatal("no pass read the link")
			}
			delete(b.fail, b.dirs[on])
			pastTick()
			restsAsTheDaemon(t, b)
			if how == "replaced" {
				for _, id := range b.ids() {
					if got := b.readMedia(id, link); got != "film B" {
						t.Errorf("%s holds %q at the link's name, want the film moved there: %s", id, got, b.filesLine())
					}
				}
			}
		})
	}
}
