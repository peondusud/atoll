package writer

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// A new file written in parallel and truncated through the view, by its path, has its parts dropped at once, as one
// truncated through its descriptor: it is no new file written once; a change of its mode leaves them, as it changes
// none of its bytes (Setattr; specs.md §12.3, §21.2).
func TestATruncateThroughThePathDropsTheParts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change ops.UserAttrs
		want   []string
		size   string
	}{
		{"truncated", ops.UserAttrs{Size: ptr(int64(3))}, []string{"t2:undone:undone"}, "a n"},
		{"its mode changed", ops.UserAttrs{Mode: ptr(uint32(0o600))}, []string{"t2:planned:planned"}, "a new film, written once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := parallelBench(t, "", 400)
			f := b.writeNew("Films/new.mkv", "a new film, written once")
			n := b.lookup("Films/new.mkv")
			if n == nil {
				t.Fatal("not presented")
			}
			change := tc.change
			if _, err := b.w.Setattr(t.Context(), "Films/new.mkv", n, &change, Asked{Caller: root}); err != nil {
				t.Fatal(err)
			}
			b.w.Wait()
			if got := b.partRows(); !slices.Equal(got, tc.want) {
				t.Errorf("the parts: %v, want %v", got, tc.want)
			}
			if got := b.on(n.Disk, "Films/new.mkv"); got != tc.size {
				t.Errorf("%s holds %q", n.Disk, got)
			}
			must(t, f.Close())
		})
	}
}
