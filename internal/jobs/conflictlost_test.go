package jobs

import (
	"fmt"
	"testing"
)

// A file saved through the view on t3, the film F/g moved directly onto its name on t1, then the file saved again
// through the view on t2, which then fails or leaves the pool before any pass: the file is a conflict, whose operations
// of the view stand until someone resolves it. Those of t2 went with their disk, as flaw 132 says of a save lost so,
// and are taken in all the same: the view presents the conflict from the disks left, the save of t3, readable (specs.md
// §21.2; flaw 155 of conformance/models/README.md, the maintainer's remedy of 2026-12-21, "as flaw 132"). Before, the
// view presented the save of t2, from a disk never read again: every read of the file through the view answered an
// error until the conflict was resolved (the random test of the passes, seed 90873).
func TestAConflictWhoseSaveWentWithItsDiskPresentsWhatTheOtherDisksHold(t *testing.T) {
	for _, how := range []string{"retired", "failed", "kept"} {
		t.Run(how, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Films/g.mkv", "film Films/g.mkv")
			}
			b.write("t1", "Shows/B/g.mkv", "film Shows/B/g.mkv")
			b.scan(true)
			b.passesLater(2)
			saveWithout(t, b, "", "t3", "Shows/B/g.mkv", "saved 1 Shows/B/g.mkv")
			b.rename("t1", "Films/g.mkv", "Shows/B/g.mkv")
			saveWithout(t, b, "", "t2", "Shows/B/g.mkv", "saved 2 Shows/B/g.mkv")
			var lost []string
			want, from := "saved 1 Shows/B/g.mkv", "t3"
			if how != "kept" {
				b.neverReadAgain(how, "t2")
				lost = []string{"t2"}
			} else {
				want, from = "saved 2 Shows/B/g.mkv", "t2"
			}
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			restsAsTheDaemon(t, b, lost...)
			if got := b.text("SELECT state FROM files WHERE lpath = CAST('Shows/B/g.mkv' AS BLOB)"); got != "conflict" {
				t.Errorf("the file is %q: %s", got, b.filesLine())
			}
			n, err := b.treeOf().Lookup(t.Context(), "Shows/B/g.mkv")
			if err != nil || n == nil {
				t.Fatalf("the view presents %v at the name: %v", n, err)
			}
			if n.Disk != from || b.readMedia(from, "Shows/B/g.mkv") != want {
				t.Errorf("the view presents the name from %s, which holds %q", n.Disk, b.readMedia(n.Disk, "Shows/B/g.mkv"))
			}
			if how != "kept" {
				if open := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND disk_id = 't2'"); open != 0 {
					t.Errorf("%d operations of the view on t2 stand", open)
				}
			}
		})
	}
}
