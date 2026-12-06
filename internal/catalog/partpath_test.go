package catalog

import (
	"testing"

	"github.com/peondusud/atoll/internal/vectors"
)

type partPathVector struct {
	Path string `json:"path"`
	Ops  []struct {
		Kind   string `json:"kind"`
		Path   string `json:"path"`
		Path2  string `json:"path2"`
		Folder bool   `json:"folder"`
	} `json:"ops"`
	Now  *string `json:"now"`
	Note string  `json:"note"`
}

// TestPartPathVectors: where the file of a part the view wrote in parallel is now, after the view's operations done
// since the part (specs.md §21.2).
func TestPartPathVectors(t *testing.T) {
	for i, v := range vectors.Load[partPathVector](t, "view_part_path.json") {
		p := v.Path
		for _, op := range v.Ops {
			if p != "" {
				p = partPathAfter(p, op.Kind, op.Path, op.Path2, op.Folder)
			}
		}
		want := ""
		if v.Now != nil {
			want = *v.Now
		}
		if p != want {
			t.Errorf("vector %d (%s): %q, want %q", i, v.Note, p, want)
		}
	}
}
