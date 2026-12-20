package jobs

import (
	"fmt"
	"testing"
)

// A file saved through the view on a disk that held no copy of it, then renamed through the view before its change is
// decided, as a media manager that writes a file then gives it its final name: the version saved follows the rename, and
// every copy holds it at the new name (specs.md §15.10, §21.2; flaw 140 of conformance/models/README.md). Before, the
// rename gave the copy saved the change time the walk found, which then read as no later than itself, as a copy of before
// put back does: a conflict between the two versions at the new name, for the user to resolve, the view's rename never
// taken in.
func TestAFileSavedThroughTheViewThenRenamedIsItsNewVersionThere(t *testing.T) {
	const name, to = "F/h.nfo", "F/i.nfo"
	for _, on := range []string{"t1", "t2", "t3"} {
		for _, text := range []string{"the new text", "NEW TEXT"} {
			for passes := range 3 {
				t.Run(fmt.Sprintf("on %s, %q, %d passes", on, text, passes), func(t *testing.T) {
					b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
					for _, id := range b.ids() {
						b.write(id, "rest.mkv", "the rest")
					}
					for _, id := range []string{"t1", "t2"} {
						b.write(id, name, "old text")
					}
					b.scan(true)
					settlesThroughView(t, b)
					pastTick()
					saveThroughView(t, b, on, name, text)
					pastTick()
					for range passes {
						b.realClock()
						b.now += 1_000_000_000
						b.pass()
					}
					pastTick()
					if err := b.gatedView().Rename(t.Context(), name, to, false, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
					restsAsTheDaemon(t, b)
					if got := b.text("SELECT state FROM files WHERE lpath = CAST('" + to + "' AS BLOB)"); got != "ok" {
						t.Errorf("%s is %s: %s", to, got, b.filesLine())
					}
					holds := 0
					for _, id := range b.ids() {
						if got := b.readMedia(id, name); got != "absent" {
							t.Errorf("%s still holds %q at %s", id, got, name)
						}
						switch got := b.readMedia(id, to); got {
						case text:
							holds++
						case "absent":
						default:
							t.Errorf("%s holds %q at %s", id, got, to)
						}
					}
					if holds < 2 || b.presented(to) == "" {
						t.Errorf("%d disks hold the version saved, the view presents %q", holds, b.presented(to))
					}
					if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
						t.Errorf("%d operations of the view not taken in", n)
					}
				})
			}
		}
	}
}
