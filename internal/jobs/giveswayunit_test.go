package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// Which holder of a name comes along with a file a copy of which moved there: one with no copy on the disk of that copy,
// a pending one or one behind, which may give way to it there; one with a copy at the name on that disk gives none, and
// a copy of the file that moved to another name, or that did not move, says nothing of this one, whatever the holder has
// on its disk (specs.md §15.5; conformance/models/README.md, flaw 99).
func TestWhichHolderOfANameGivesWayToACopyMovedThere(t *testing.T) {
	const name = "Shows/A/g.mkv"
	moved := func(to string) watch.CopySeen {
		return watch.CopySeen{FileID: 1, Verdict: solver.VerdictMoved, Target: to}
	}
	there := watch.CopySeen{FileID: 1, Verdict: solver.VerdictThere}
	ok, behind := string(solver.CopyOK), "Shows/B/g.mkv"
	for _, tc := range []struct {
		name   string
		t1, t2 watch.CopySeen
		holder []catalog.CopyRow
		want   bool
	}{
		{"no copy on that disk", moved(name), there, []catalog.CopyRow{{Disk: "t2", State: ok}}, true},
		{"a copy at the name there", moved(name), there, []catalog.CopyRow{{Disk: "t2", State: ok}, {Disk: "t1", State: ok}}, false},
		{"a pending copy there", moved(name), there, []catalog.CopyRow{{Disk: "t1", State: string(solver.CopyPending)}}, true},
		{"a copy behind there", moved(name), there, []catalog.CopyRow{{Disk: "t1", State: ok, OldPath: &behind}}, true},
		{"no copy where the file's copy did not move", moved(name), there, []catalog.CopyRow{{Disk: "t1", State: ok}}, false},
		{"no copy where the file's copy moved to another name", moved(name), moved(behind),
			[]catalog.CopyRow{{Disk: "t1", State: ok}}, false},
		{"a copy moved to another name alone", moved(behind), there, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &pass{walked: map[string]bool{"t1": true, "t2": true},
				seen: map[string][]watch.CopySeen{"t1": {tc.t1}, "t2": {tc.t2}}}
			f := &catalog.FileRow{ID: 1, Path: "g.mkv", Copies: []catalog.CopyRow{{Disk: "t1", State: ok}, {Disk: "t2", State: ok}}}
			holder := &catalog.FileRow{ID: 2, Path: name, Copies: tc.holder}
			if got := givesWayTo(holder, p, f, name); got != tc.want {
				t.Errorf("the holder gives way: %v, want %v", got, tc.want)
			}
		})
	}
}
