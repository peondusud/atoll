package jobs

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// An operation of the view touches a path at, below or above either of its names, and never beside them; a later
// operation that renames, removes or makes something at or above either name of an earlier one, by either of its own
// names, makes that one not the last there, and one strictly below them, a write or an extended attribute does not
// (specs.md §21.2; the maintainer's remedy, 2026-12-04).
func TestWhatAViewOperationTouches(t *testing.T) {
	rename := &catalog.ViewOp{ID: 5, Kind: catalog.ViewRename, Path: "d/a", Path2: "e/a"}
	for path, want := range map[string]bool{"d/a": true, "d/a/x": true, "d": true, "e/a": true, "e": true, "d/b": false, "d/ab": false, "f": false} {
		if got := touchesEither(rename, path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
	if touchesEither(&catalog.ViewOp{Path: "d/a"}, "x") {
		t.Error("a name the operation has not touches every path")
	}
	for _, tc := range []struct {
		name  string
		other catalog.ViewOp
		want  bool
	}{
		{"later, at its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Path: "d/a"}, true},
		{"later, above its new name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "e", Path2: "f"}, true},
		{"later, renamed to its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "g", Path2: "d/a"}, true},
		{"later, renamed from below to its new name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "d/a/x", Path2: "e/a"}, true},
		{"later, below its new name", catalog.ViewOp{ID: 6, Kind: catalog.ViewCreate, Path: "e/a/x"}, false},
		{"later, a file renamed below its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "d/a/x", Path2: "d/a/y"}, false},
		{"later, removed below its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRmdir, Path: "d/a/x"}, false},
		{"later, an attribute at its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewXattr, Path: "d/a"}, false},
		{"later, a write at its new name", catalog.ViewOp{ID: 6, Kind: catalog.ViewWrite, Path: "e/a"}, false},
		{"later, beside it", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "d/b", Path2: "g"}, false},
		{"earlier, at its old name", catalog.ViewOp{ID: 4, Kind: catalog.ViewMkdir, Path: "d/a"}, false},
	} {
		p := &pass{viewOps: []catalog.ViewOp{*rename, tc.other}}
		if got := p.touchedLater(rename); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

// The view's operations still under way on a disk give their names there, a move's on the disk it goes to and on the
// disk it leaves; one done, a part, or one of another disk gives none (specs.md §21.2).
func TestTheViewsOperationsUnderWayOnADisk(t *testing.T) {
	p := &pass{viewOps: []catalog.ViewOp{
		{Kind: catalog.ViewCreate, State: catalog.OpPlanned, Disk: "t1", Path: "a"},
		{Kind: catalog.ViewRename, State: catalog.OpPlanned, Disk: "t1", Path: "b", Path2: "c"},
		{Kind: catalog.ViewCreate, State: catalog.OpDone, Disk: "t1", Path: "d"},
		{Kind: catalog.ViewPart, State: catalog.OpPlanned, Disk: "t1", Path: "e"},
		{Kind: catalog.ViewCreate, State: catalog.OpPlanned, Disk: "t2", Path: "f"},
		{Kind: catalog.ViewMove, State: catalog.OpPlanned, Disk: "t2", Disk2: "t1", Path: "g"},
		{Kind: catalog.ViewRename, State: catalog.OpPlanned, Disk: "t2", Disk2: "t1", Path: "h", Path2: "i"},
	}}
	if got := p.viewPlannedOn("t1"); !slices.Equal(got, []string{"a", "b", "c", "g"}) {
		t.Errorf("t1: %q", got)
	}
	if got := p.viewPlannedOn("t2"); !slices.Equal(got, []string{"f", "g", "h", "i"}) {
		t.Errorf("t2: %q", got)
	}
}

// A file the view deleted, or replaced by a rename over it, journaled to the trash and not taken in yet, is deleted at
// its path, and only there (specs.md §21.2).
func TestWhatTheViewDeleted(t *testing.T) {
	p := &pass{viewOps: []catalog.ViewOp{
		{Kind: catalog.ViewUnlink, Path: "a", OpID: 3, FileKey: "7"},
		{Kind: catalog.ViewReplace, Path: "b.tmp", Path2: "b", OpID: 4, OpKind: catalog.OpTrash, OpFileKey: "8"},
		{Kind: catalog.ViewUnlink, Path: "c"},
	}}
	for path, want := range map[string]bool{"a": true, "b": true, "b.tmp": false, "c": false, "d": false} {
		if got := p.deletedThroughView(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

// A copy's rename waits while it would take the copy from below the new name of a folder the view renamed to below its
// old name; any other stands (specs.md §15.12; conformance/models/README.md, observation 5). A disk is the pool's when
// the configuration lists it.
func TestWhatAFolderRenamedThroughTheViewKeeps(t *testing.T) {
	p := &pass{kept: []watch.FolderMove{{From: "d", To: "e"}}, config: &config.Config{Disks: []config.Disk{{ID: "t1"}, {ID: "t2"}}}}
	for _, tc := range []struct {
		place, target string
		want          bool
	}{
		{"e/a", "d/a", true},
		{"e", "d", true},
		{"e/a", "f/a", false},
		{"f/a", "d/a", false},
		{"d/a", "e/a", false},
	} {
		if got := p.viewKeeps(tc.place, tc.target); got != tc.want {
			t.Errorf("%s to %s: %v", tc.place, tc.target, got)
		}
	}
	for disk, want := range map[string]bool{"t1": true, "t2": true, "t3": false} {
		if got := p.configured(disk); got != want {
			t.Errorf("%s: %v", disk, got)
		}
	}
}

// A folder that only moved with a folder above it, the same name below both, is no rename of its own; one that went
// elsewhere, or took another name, is (specs.md §15.12).
func TestTheTopMovesOfALook(t *testing.T) {
	list := []watch.FolderMove{{From: "d", To: "e"}, {From: "d/x", To: "e/x"}, {From: "d/y", To: "f/y"}, {From: "d/z", To: "e/w"}, {From: "g", To: "h"}}
	want := []watch.FolderMove{{From: "d", To: "e"}, {From: "d/y", To: "f/y"}, {From: "d/z", To: "e/w"}, {From: "g", To: "h"}}
	if got := topMoves(list); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	if len(list) != 5 {
		t.Error("the list given changed")
	}
}

// A file's row holds the change time a look found of a changed copy when the row of its copy on that disk says it, and
// never for a copy replaced by what is no regular file.
func TestARowHoldsTheChangeTimeALookFound(t *testing.T) {
	valid := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	f := &catalog.FileRow{Copies: []catalog.CopyRow{{Disk: "t1", CtimeNS: valid(5)}, {Disk: "t2"}}}
	for _, tc := range []struct {
		name string
		f    *catalog.FileRow
		disk string
		seen watch.CopySeen
		want bool
	}{
		{"edited, its time", f, "t1", watch.CopySeen{Verdict: solver.VerdictEdited, CtimeNS: 5}, true},
		{"replaced by a file, its time", f, "t1", watch.CopySeen{Verdict: solver.VerdictReplaced, Regular: true, CtimeNS: 5}, true},
		{"replaced by a folder", f, "t1", watch.CopySeen{Verdict: solver.VerdictReplaced, CtimeNS: 5}, false},
		{"another time", f, "t1", watch.CopySeen{Verdict: solver.VerdictEdited, CtimeNS: 6}, false},
		{"a row with no time", f, "t2", watch.CopySeen{Verdict: solver.VerdictEdited}, false},
		{"no copy on that disk", f, "t3", watch.CopySeen{Verdict: solver.VerdictEdited, CtimeNS: 5}, false},
		{"no file", nil, "t1", watch.CopySeen{Verdict: solver.VerdictEdited, CtimeNS: 5}, false},
	} {
		if got := holdsSeen(tc.f, tc.disk, &tc.seen); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

// A path's trail through the view: each rename of the view no pass has taken in, later than the one given, in their
// order; on a disk, a file's rename or replacement made there, and a folder's rename journaled with that disk among its
// holders, the path strictly below its old name; with no disk, every one. A file's rename carries nothing below its
// name, a folder named like it since included (conformance/models/README.md, flaws 36 and 37, the maintainer's remedy,
// 2026-12-04, "follow"). fileUndone follows a file's new name from its own rename on, never from an earlier one that
// moved another file away from that name.
func TestThePlacesAPathTakesThroughTheView(t *testing.T) {
	p := &pass{viewOps: []catalog.ViewOp{
		{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films/a.mkv", Path2: "Films/b.mkv"},
		{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "Films/c.mkv", Path2: "Films/a.mkv"},
		{ID: 3, Kind: catalog.ViewCreate, Disk: "t1", Path: "Other/n.mkv"},
		{ID: 4, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true, Holders: []string{"t1", "t2"}},
		{ID: 5, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/E/x.mkv", Path2: "Shows/E/y.mkv"},
		{ID: 6, Kind: catalog.ViewReplace, Disk: "t2", Path: "Films/d.tmp", Path2: "Films/d.mkv"},
		{ID: 7, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/G", Path2: "Shows/H"},
	}}
	for _, tc := range []struct {
		name, path, disk string
		after            int64
		want             []string
	}{
		{"a file's rename, past an earlier one at another name", "Films/c.mkv", "t1", 0, []string{"Films/c.mkv", "Films/a.mkv"}},
		{"a file's renames from a name an earlier one left", "Films/a.mkv", "t1", 0, []string{"Films/a.mkv", "Films/b.mkv"}},
		{"later than its own rename only", "Films/a.mkv", "t1", 2, []string{"Films/a.mkv"}},
		{"a folder's rename, then a file's below it", "Shows/D/x.mkv", "t1", 0, []string{"Shows/D/x.mkv", "Shows/E/x.mkv", "Shows/E/y.mkv"}},
		{"a folder's rename on another of its holders", "Shows/D/x.mkv", "t2", 0, []string{"Shows/D/x.mkv", "Shows/E/x.mkv"}},
		{"a folder's rename on a disk that held none of it", "Shows/D/x.mkv", "t3", 0, []string{"Shows/D/x.mkv"}},
		{"beside a folder renamed", "Shows/F/z.mkv", "t1", 0, []string{"Shows/F/z.mkv"}},
		{"beside a folder renamed, its name a start of another", "Shows/Dx/z.mkv", "t1", 0, []string{"Shows/Dx/z.mkv"}},
		{"below the name of a file renamed", "Shows/G/z.mkv", "t1", 0, []string{"Shows/G/z.mkv"}},
		{"a replacement on its disk", "Films/d.tmp", "t2", 0, []string{"Films/d.tmp", "Films/d.mkv"}},
		{"a replacement on another disk", "Films/d.tmp", "t1", 0, []string{"Films/d.tmp"}},
		{"every disk, a replacement", "Films/d.tmp", "", 0, []string{"Films/d.tmp", "Films/d.mkv"}},
		{"every disk, a folder's rename and a file's", "Shows/D/x.mkv", "", 0, []string{"Shows/D/x.mkv", "Shows/E/x.mkv", "Shows/E/y.mkv"}},
	} {
		if got := p.viewTrail(tc.path, tc.disk, tc.after); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, not %q", tc.name, got, tc.want)
		}
	}
	for path, want := range map[string]string{"Shows/D/x.mkv": "Shows/E/y.mkv", "Films/d.tmp": "Films/d.mkv", "Films/z.mkv": "Films/z.mkv"} {
		if got := p.viewPath(path); got != want {
			t.Errorf("the view presents %s at %s, not %s", path, got, want)
		}
	}
	behind := "Shows/D/x.mkv"
	elsewhere := "Films/y.mkv"
	for _, tc := range []struct {
		name   string
		f      *catalog.FileRow
		c      *catalog.CopyRow
		target string
		want   bool
	}{
		{"from its file's path, where the renames put it", &catalog.FileRow{Path: "Shows/D/x.mkv"}, &catalog.CopyRow{Disk: "t1"}, "Shows/E/y.mkv", true},
		{"from its row's place, where the renames put it", &catalog.FileRow{Path: "Shows/E/x.mkv"}, &catalog.CopyRow{Disk: "t1", OldPath: &behind}, "Shows/E/y.mkv", true},
		{"on another holder, where the folder's rename put it", &catalog.FileRow{Path: "Shows/D/x.mkv"}, &catalog.CopyRow{Disk: "t2"}, "Shows/E/x.mkv", true},
		{"elsewhere, a user's move", &catalog.FileRow{Path: "Shows/D/x.mkv"}, &catalog.CopyRow{Disk: "t1"}, "Shows/E/z.mkv", false},
		{"on a disk that held none of the folder", &catalog.FileRow{Path: "Shows/D/x.mkv"}, &catalog.CopyRow{Disk: "t3"}, "Shows/E/x.mkv", false},
		{"behind, brought to its file's path by a user", &catalog.FileRow{Path: "Films/z.mkv"}, &catalog.CopyRow{Disk: "t1", OldPath: &elsewhere}, "Films/z.mkv", false},
	} {
		if got := p.viewMoved(tc.f, tc.c, tc.target); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
