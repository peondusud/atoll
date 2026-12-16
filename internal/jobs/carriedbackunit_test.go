package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// A folder found renamed on t1 from Shows/E back to Shows/D carries the view's rename of Shows/D to Shows/E back to t2,
// which has a folder's job queued from Shows/D to Shows/E (carriedBack; flaw 50, "back-carried"), whatever operations of
// the view come before it in the journal: one at other names, and one from Shows/D whose chain ends elsewhere.
func TestARenameBackIsCarriedPastTheViewsOtherOperations(t *testing.T) {
	keys := map[string]string{"t1": "11", "t2": "12"}
	rename := func(id int64, from, to string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Disk: "t1", Path: from, Path2: to, Folder: true,
			State: catalog.OpDone, Holders: []string{"t1", "t2"}, HolderKeys: keys}
	}
	move := watch.FolderMove{From: "Shows/E", To: "Shows/D"}
	jobs := map[string][]catalog.FolderJob{"t2": {{Src: "t1", Dst: "t2", From: "Shows/D", To: "Shows/E"}}}
	for _, tc := range []struct {
		name   string
		before catalog.ViewOp
	}{
		{"at other names", rename(1, "Other/A", "Other/B")},
		{"from the old name, its chain ending elsewhere", rename(1, "Shows/D", "Shows/F")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &pass{viewOps: []catalog.ViewOp{tc.before, rename(2, "Shows/D", "Shows/E")}, backJobs: jobs}
			if got := p.carriedBack("t1", move); !slices.Equal(got, []string{"t2"}) {
				t.Errorf("carried back to %v, want [t2]", got)
			}
		})
	}
}
