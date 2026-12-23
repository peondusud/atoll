package jobs

import (
	"errors"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/view/writer"
)

// A folder one of whose disks is lost for good, failed or out of the pool, is renamed through the view as often as the
// user likes, there and back, then emptied and removed: that disk, which no pass reads again, holds nothing back
// (specs.md §18, §21.2; the maintainer's remedy of 2026-12-20, "a lost disk holds no folder", observation 34 of
// conformance/models/README.md). Before, each of those renames answered EXDEV, for good.
func TestAFolderOfADiskLostForGoodIsRenamedThroughTheView(t *testing.T) {
	names := []string{"Show", "Show (2024)", "Show 2", "Show"}
	for _, how := range []string{"failed", "retired"} {
		for _, form := range []struct {
			name, lost string
			alone      string // a file that disk alone holds in the folder
		}{
			{"a replica there", "t3", ""},
			{"the first disk", "t1", ""},
			{"a file there alone", "t3", "e2.mkv"},
		} {
			t.Run(how+"/"+form.name, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "rest.mkv", "the rest")
					b.write(id, "Show/e1.mkv", "episode")
				}
				if form.alone != "" {
					b.write(form.lost, "Show/"+form.alone, "another episode")
				}
				b.scan(true)
				settlesThroughView(t, b)
				b.neverReadAgain(how, form.lost)
				left := slices.DeleteFunc([]string{"t1", "t2", "t3"}, func(id string) bool { return id == form.lost })
				lostView := func() *writer.Writer {
					if how == "failed" {
						return b.viewWithout(form.lost)
					}
					return b.gatedView()
				}
				rests := func() {
					t.Helper()
					pastTick()
					restsAsTheDaemon(t, b, form.lost)
					if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
						t.Errorf("%d operations of the view no pass took in", n)
					}
					pastTick()
				}
				rests()
				for i := range len(names) - 1 {
					if err := lostView().Rename(t.Context(), names[i], names[i+1], false, viewer); err != nil {
						t.Fatalf("%s to %s: %v", names[i], names[i+1], err)
					}
					rests()
					for _, id := range left {
						if got := b.readMedia(id, names[i+1]+"/e1.mkv"); got != "episode" {
							t.Errorf("%s holds %q at %s: %s", id, got, names[i+1], b.filesLine())
						}
					}
					if got := b.presented(names[i+1] + "/e1.mkv"); got == "" || got == form.lost {
						t.Errorf("the view presents the file from %q", got)
					}
					if n, err := b.treeOf().Lookup(t.Context(), names[i]); n != nil || err != nil {
						t.Errorf("the view still presents %s: %v, %v", names[i], n, err)
					}
				}
				n, err := b.treeOf().Lookup(t.Context(), "Show")
				if n == nil || err != nil {
					t.Fatalf("the view presents no folder: %v", err)
				}
				mode := uint32(0o750)
				if _, err := lostView().Setattr(t.Context(), "Show", n, &ops.UserAttrs{Mode: &mode}, writer.Asked{Caller: viewer}); err != nil {
					t.Errorf("the folder's mode: %v", err)
				}
				rests()
				if err := lostView().Unlink(t.Context(), "Show/e1.mkv", viewer); err != nil {
					t.Fatal(err)
				}
				rests()
				// A file that a failed disk alone holds is listed there still, until that disk leaves the pool.
				var want error
				if form.alone != "" && how == "failed" {
					want = writer.ErrNotEmpty
				}
				if err := lostView().Rmdir(t.Context(), "Show", viewer); !errors.Is(err, want) {
					t.Fatalf("the folder's removal: %v, want %v", err, want)
				}
				rests()
				for _, id := range left {
					if b.exists(id, "media/Show") != (want != nil) {
						t.Errorf("%s has the folder: %v", id, want == nil)
					}
				}
				if got := b.presented("Show"); (got == "") != (want == nil) {
					t.Errorf("the view presents the folder from %q", got)
				}
			})
		}
	}
}
