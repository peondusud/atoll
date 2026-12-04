package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/view/writer"
)

// A folder's rename back through the view, made on t1 alone, stands past a later operation of the view inside the
// folder: a file made, deleted or renamed in it changes neither of the folder's names, so the rename back is still the
// last operation of the view at them, and t2, which missed it, follows (specs.md §21.2; the maintainer's remedy for the
// first flaw candidate of 2026-12-04, TODO.md). Before, any such operation let the rename back go, and the passes read
// t2's folder at Shows/E as a user's rename, which they took to t1.
func TestARenameBackStandsPastALaterOperationInsideTheFolder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later func(t *testing.T, w *writer.Writer)
		files []string
	}{
		{"create", func(t *testing.T, w *writer.Writer) {
			t.Helper()
			f, _, err := w.Create(t.Context(), "Shows/D/new.mkv", 0o644, viewer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteAt([]byte("a new episode"), 0); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/D/e1.mkv", "Shows/D/e2.mkv", "Shows/D/new.mkv"}},
		{"delete", func(t *testing.T, w *writer.Writer) {
			t.Helper()
			if err := w.Unlink(t.Context(), "Shows/D/e2.mkv", viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/D/e1.mkv"}},
		{"rename", func(t *testing.T, w *writer.Writer) {
			t.Helper()
			if err := w.Rename(t.Context(), "Shows/D/e2.mkv", "Shows/D/e3.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/D/e1.mkv", "Shows/D/e3.mkv"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
				b.write(id, "Shows/D/e2.mkv", "the second episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			b.renameBackOnT1(false)
			tc.later(t, b.viewOf())
			b.passes(6)
			for _, id := range []string{"t1", "t2"} {
				if b.exists(id, "media/Shows/E") || !b.exists(id, "media/Shows/D/e1.mkv") {
					t.Errorf("%s does not hold the folder at Shows/D alone, the name the view gave it back", id)
				}
			}
			if got, want := b.filesOf(), joinPaths(tc.files); got != want {
				t.Errorf("the catalog holds %s, not %s", got, want)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

// joinPaths gives paths as filesOf does.
func joinPaths(paths []string) string {
	out := ""
	for i, p := range paths {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}
