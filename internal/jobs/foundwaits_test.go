package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/watch"
)

// Flaw 54 of conformance/models/README.md, the maintainer's remedy of 2026-12-06, "found-waits" (foundWaits; TFound in
// ViewNames.tla): a folder's rename of the view waits for a disk it names as a holder that has a move of that folder,
// from its old name to its new, found by the pass and not decided, as it waits for a file whose move no decision took,
// or put off by its walk, from a name that waits ("put-off-waits").
func TestWhenAFolderRenameOfTheViewWaitsForAMoveFoundAndNotDecided(t *testing.T) {
	rename := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		State: catalog.OpDone, Holders: []string{"t1", "t2"}}
	move := watch.FolderMove{From: "Shows/D", To: "Shows/E"}
	for _, tc := range []struct {
		name  string
		v     func(v catalog.ViewOp) catalog.ViewOp
		moves []watch.FolderMove
		undue []string
		put   []watch.FolderMove
		want  bool
	}{
		{"t2's move found and not decided", nil, []watch.FolderMove{move}, []string{"Shows/D"}, nil, true},
		{"t2's move put off", nil, nil, nil, []watch.FolderMove{move}, true},
		{"a move put off to another name", nil, nil, nil, []watch.FolderMove{{From: "Shows/D", To: "Shows/F"}}, false},
		{"a move put off on a disk the rename does not name", func(v catalog.ViewOp) catalog.ViewOp {
			v.Holders = []string{"t1"}
			return v
		}, nil, nil, []watch.FolderMove{move}, false},
		{"t2's move decided", nil, []watch.FolderMove{move}, nil, nil, false},
		{"no move found", nil, nil, []string{"Shows/D"}, nil, false},
		{"a move to another name", nil, []watch.FolderMove{{From: "Shows/D", To: "Shows/F"}}, []string{"Shows/D"}, nil, false},
		{"a move from another name", nil, []watch.FolderMove{{From: "Shows/C", To: "Shows/E"}}, []string{"Shows/C"}, nil, false},
		{"another folder undue", nil, []watch.FolderMove{move}, []string{"Shows/C"}, nil, false},
		{"a disk the rename does not name", func(v catalog.ViewOp) catalog.ViewOp {
			v.Holders = []string{"t1"}
			return v
		}, []watch.FolderMove{move}, []string{"Shows/D"}, nil, false},
		{"a file's rename", func(v catalog.ViewOp) catalog.ViewOp {
			v.Folder = false
			return v
		}, []watch.FolderMove{move}, []string{"Shows/D"}, nil, false},
		{"a folder made", func(v catalog.ViewOp) catalog.ViewOp {
			v.Kind, v.Path2 = catalog.ViewMkdir, ""
			return v
		}, []watch.FolderMove{move}, []string{"Shows/D"}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := rename
			if tc.v != nil {
				v = tc.v(v)
			}
			p := &pass{config: &config.Config{Disks: []config.Disk{{ID: "t1"}, {ID: "t2"}}},
				moves: map[string][]watch.FolderMove{"t2": tc.moves}, undue: map[string][]string{"t2": tc.undue},
				putOff: map[string][]watch.FolderMove{"t2": tc.put}}
			if got := p.foundWaits(&v); got != tc.want {
				t.Errorf("foundWaits = %v, not %v", got, tc.want)
			}
		})
	}
}
