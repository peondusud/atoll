package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// What a later operation of the view brought below the old name of its folder's rename of Shows/D to Shows/E on t1
// (broughtBelow; "own-since"): a later file's rename or replacement to that very path, a later folder's rename held on
// t1 to a name at or below the old name and at or above the path; not an earlier operation, one of another kind, a
// file's rename to another path, a folder's rename not held on t1, nor one to a name above the old name.
func TestWhatTheViewBroughtBelowARenamesOldName(t *testing.T) {
	v := catalog.ViewOp{ID: 5, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		State: catalog.OpDone, Holders: []string{"t1", "t2"}}
	const path = "Shows/D/s/e1.mkv"
	for _, tc := range []struct {
		name string
		w    catalog.ViewOp
		want bool
	}{
		{"a later file's rename to the path", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "a.mkv", Path2: path}, true},
		{"a later replacement at the path", catalog.ViewOp{ID: 6, Kind: catalog.ViewReplace, Path: "a.mkv", Path2: path}, true},
		{"a later file's rename to another path", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "a.mkv", Path2: "Shows/D/s/e2.mkv"}, false},
		{"an earlier file's rename to the path", catalog.ViewOp{ID: 4, Kind: catalog.ViewRename, Path: "a.mkv", Path2: path}, false},
		{"a later folder made at the path", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Path: path, Path2: path}, false},
		{"a later folder's rename held on t1 above the path", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "Other/s", Path2: "Shows/D/s", Folder: true, Holders: []string{"t1"}}, true},
		{"a later folder's rename not held on t1", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "Other/s", Path2: "Shows/D/s", Folder: true, Holders: []string{"t2"}}, false},
		{"a later folder's rename above the old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "Other", Path2: "Shows", Folder: true, Holders: []string{"t1"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &pass{viewOps: []catalog.ViewOp{v, tc.w}}
			if got := p.broughtBelow(&v, "t1", path); got != tc.want {
				t.Errorf("brought below: %v, want %v", got, tc.want)
			}
		})
	}
}

// A folder's rename of the view, Shows/D to Shows/E, waits for a later operation of the view at or above its old name
// still planned (underWay; "wait then follow"): not for one done, nor for one planned at other names.
func TestARenameOfTheViewWaitsForALaterOperationUnderWayAtItsName(t *testing.T) {
	v := catalog.ViewOp{ID: 5, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		State: catalog.OpDone, Holders: []string{"t1", "t2"}}
	for _, tc := range []struct {
		name string
		w    catalog.ViewOp
		want bool
	}{
		{"planned at its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Path: "Shows/D", State: catalog.OpPlanned}, true},
		{"done at its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Path: "Shows/D", State: catalog.OpDone}, false},
		{"planned at other names", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Path: "Films/A", State: catalog.OpPlanned}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open := []catalog.ViewOp{v, tc.w}
			p := &pass{viewOps: open, viewNext: 100}
			if got := p.underWay(open, &v); got != tc.want {
				t.Errorf("under way: %v, want %v", got, tc.want)
			}
		})
	}
}

// A copy on a disk taken out whose clock runs already keeps that clock as it runs, whatever the view's journal says of
// it (startTakenOut; StartClocks, "keeping one that runs"): what a walk of that disk recorded before it went, here a
// move, is not read again from the journal's deletion, and its clock does not start again; a copy with no clock gets
// the journal's.
func TestACopyOnADiskTakenOutKeepsTheClockThatRuns(t *testing.T) {
	for _, tc := range []struct {
		name, set, want string
	}{
		{"a clock that runs", "gone_ns = 7, gone_kind = 'moved'", "7 moved"},
		{"no clock", "gone_ns = NULL, gone_kind = NULL", "gone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
			}
			b.scan(true)
			disk := b.presented("Films/a.mkv")
			if err := b.viewOf().Unlink(t.Context(), "Films/a.mkv", viewer); err != nil {
				t.Fatal(err)
			}
			b.takeOut(disk, "failed")
			b.exec("UPDATE copies SET "+tc.set+" WHERE disk_id = ?", disk)
			p := unitPass(t, b, nil)
			ops, err := catalog.OpenViewOps(t.Context(), b.db)
			if err != nil {
				t.Fatal(err)
			}
			p.viewOps = ops
			if err := p.startTakenOut(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := b.text("SELECT CASE WHEN gone_ns = 7 THEN '7 ' ELSE '' END || COALESCE(gone_kind, 'none') FROM copies WHERE disk_id = ?", disk)
			if got != tc.want {
				t.Errorf("the copy's clock reads %q, want %q", got, tc.want)
			}
		})
	}
}
