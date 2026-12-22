package jobs

import (
	"fmt"
	"testing"
)

// A film moved directly onto another's name on one disk, overwriting it there, then that name renamed through the view,
// which still presents the overwritten film from that disk: the view moved the copy of the film that moved there, whose
// inode its row on that disk holds. That copy follows the view's rename, and the film overwritten is as after a direct
// `mv`: renamed where it moved elsewhere, deleted otherwise, its copies to the trash (specs.md §21.2;
// conformance/models/README.md, flaw 159, the maintainer's remedy of 2026-12-22, "by the inode", as for flaw 156).
// Before, flaw 78's rule made the row of the film overwritten follow that inode too, two rows held one file, and the
// rename of the one overwritten ended changed at each pass, for good; found by the random test of the passes, seed
// 103931, a regression of this branch, never released.
func TestAViewRenameMakesTheCopyWhoseInodeItMovedFollow(t *testing.T) {
	const fh, ag, bh = "Films/h.mkv", "Shows/A/g.mkv", "Shows/B/h.mkv"
	for _, form := range []string{"moved elsewhere too", "overwritten alone"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, bh, "film b")
			}
			b.write("t2", fh, "film f")
			b.write("t1", ag, "film a")
			b.scan(true)
			b.passesLater(2)
			if form == "moved elsewhere too" {
				b.rename("t3", bh, ag)
			}
			// On t1, a's copy moved onto b's name; then, through the view, which presents b from t1, b renamed onto f.
			b.rename("t1", ag, bh)
			if err := b.gatedView().Rename(t.Context(), bh, fh, false, viewer); err != nil {
				t.Fatal(err)
			}
			b.passesLater(1)
			restsAsTheDaemon(t, b)
			if got := b.readMedia("t1", fh); got != "film a" {
				t.Errorf("t1 holds %q at %s, want a's copy, %q", got, fh, "film a")
			}
			want := map[bool]string{true: "film b", false: "absent"}[form == "moved elsewhere too"]
			for _, id := range []string{"t2", "t3"} {
				if got := b.readMedia(id, ag); got != want {
					t.Errorf("%s holds %q at %s, want %q", id, got, ag, want)
				}
				if got := b.readMedia(id, bh); got != "absent" {
					t.Errorf("%s holds %q at %s", id, got, bh)
				}
			}
			if form == "overwritten alone" {
				if n := b.count("SELECT count(*) FROM files WHERE lpath = CAST(? AS BLOB)", bh); n != 0 {
					t.Errorf("b is still in the catalog: %s", b.filesLine())
				}
			}
		})
	}
}
