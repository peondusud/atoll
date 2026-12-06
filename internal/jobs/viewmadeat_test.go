package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// What the operations of the view later than a folder's rename leave at its old name on a disk (viewMadeAt; specs.md
// §21.2, "made-past" and its extension, the maintainer's remedies of 2026-12-05): each journal as the view writes it,
// the rename of Shows/D to Shows/E made on t1 and t2 first. An operation reaches the disk it names, a folder's rename
// every disk it journaled as a holder, a folder's removal every disk; an operation undone reaches none.
func TestWhatTheViewLeavesAtTheOldNameOfARename(t *testing.T) {
	rename := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		State: catalog.OpDone, Holders: []string{"t1", "t2"}}
	mkdir := func(id int64, disk, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewMkdir, Disk: disk, Path: "Shows/D", Folder: true, State: state}
	}
	for _, tc := range []struct {
		name  string
		later []catalog.ViewOp
		disk  string
		want  bool
	}{
		{"a folder made there on that disk", []catalog.ViewOp{mkdir(2, "t1", catalog.OpDone)}, "t1", true},
		{"a folder made there on another disk", []catalog.ViewOp{mkdir(2, "t2", catalog.OpDone)}, "t1", false},
		{"a folder made there, undone", []catalog.ViewOp{mkdir(2, "t1", catalog.OpUndone)}, "t1", false},
		{"a folder made there undone, then one made", []catalog.ViewOp{mkdir(2, "t1", catalog.OpUndone), mkdir(3, "t1", catalog.OpDone)}, "t1", true},
		// A folder's removal reaches every disk: what the view made there on t1 is gone once t2's removal ran.
		{"a folder made there, then removed on another disk", []catalog.ViewOp{mkdir(2, "t1", catalog.OpDone),
			{ID: 3, Kind: catalog.ViewRmdir, Disk: "t2", Path: "Shows/D", Folder: true, State: catalog.OpDone}}, "t1", false},
		// A folder's rename reaches each disk it journaled as a holder, t1 here, though it ran on t2 first.
		{"a folder renamed there, t1 a holder", []catalog.ViewOp{{ID: 2, Kind: catalog.ViewRename, Disk: "t2", Path: "Shows/X",
			Path2: "Shows/D", Folder: true, State: catalog.OpDone, Holders: []string{"t2", "t1"}}}, "t1", true},
		{"a folder renamed there, t1 no holder", []catalog.ViewOp{{ID: 2, Kind: catalog.ViewRename, Disk: "t2", Path: "Shows/X",
			Path2: "Shows/D", Folder: true, State: catalog.OpDone, Holders: []string{"t2"}}}, "t1", false},
		// A file's rename has no holders: it reaches its own disk alone.
		{"a file renamed there on another disk", []catalog.ViewOp{{ID: 2, Kind: catalog.ViewRename, Disk: "t2", Path: "Shows/x.mkv",
			Path2: "Shows/D", State: catalog.OpDone}}, "t1", false},
		{"a file renamed there on that disk", []catalog.ViewOp{{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/x.mkv",
			Path2: "Shows/D", State: catalog.OpDone}}, "t1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &pass{viewNow: append([]catalog.ViewOp{rename}, tc.later...)}
			if got := p.viewMadeAt(&p.viewNow[0], tc.disk, "Shows/D"); got != tc.want {
				t.Errorf("viewMadeAt on %s: %v, want %v", tc.disk, got, tc.want)
			}
		})
	}
}
