package jobs

import (
	"database/sql"
	"encoding/base64"
	"slices"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// An operation of the view touches a path at, below or above either of its names, and never beside them; one that
// renames, removes or makes something at or above either name of another, by either of its own names, is at or above
// it, and one strictly below them, a write or an extended attribute is not (specs.md §21.2; the maintainer's remedy,
// 2026-12-04).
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
		{"at its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Path: "d/a"}, true},
		{"above its new name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "e", Path2: "f"}, true},
		{"renamed to its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "g", Path2: "d/a"}, true},
		{"renamed from below to its new name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "d/a/x", Path2: "e/a"}, true},
		{"below its new name", catalog.ViewOp{ID: 6, Kind: catalog.ViewCreate, Path: "e/a/x"}, false},
		{"a file renamed below its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "d/a/x", Path2: "d/a/y"}, false},
		{"removed below its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewRmdir, Path: "d/a/x"}, false},
		{"an attribute at its old name", catalog.ViewOp{ID: 6, Kind: catalog.ViewXattr, Path: "d/a"}, false},
		{"a write at its new name", catalog.ViewOp{ID: 6, Kind: catalog.ViewWrite, Path: "e/a"}, false},
		{"beside it", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "d/b", Path2: "g"}, false},
	} {
		if got := atOrAbove(&tc.other, rename); got != tc.want {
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
		if got := p.deletedThroughView(&catalog.FileRow{Path: path}); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

// A file the view renamed, with its folder too, then deleted or replaced, is deleted at the path it had before, where
// its row still is; the file at a name it left before that name's was deleted is not, nor one whose rename may never be
// made (flaw 114, "deleted at the name it had").
func TestWhatTheViewDeletedAtANameItRenamed(t *testing.T) {
	p := &pass{viewOps: []catalog.ViewOp{
		{ID: 1, Kind: catalog.ViewRename, State: catalog.OpDone, Path: "d/a", Path2: "d/b"},
		{ID: 2, Kind: catalog.ViewRename, State: catalog.OpDone, Path: "d", Path2: "e", Folder: true, Holders: []string{"t1"}},
		{ID: 3, Kind: catalog.ViewUnlink, State: catalog.OpDone, Path: "e/b", OpID: 1, FileKey: "7"},
		{ID: 4, Kind: catalog.ViewRename, State: catalog.OpDone, Path: "e/c", Path2: "e/b"},
		{ID: 5, Kind: catalog.ViewReplace, State: catalog.OpDone, Path: "f", Path2: "g", OpID: 2, OpKind: catalog.OpTrash, OpFileKey: "8"},
		{ID: 6, Kind: catalog.ViewReplace, State: catalog.OpDone, Path: "h", Path2: "g", OpID: 3, OpKind: catalog.OpTrash, OpFileKey: "9"},
		{ID: 7, Kind: catalog.ViewRename, State: catalog.OpPlanned, Path: "i", Path2: "j"},
		{ID: 8, Kind: catalog.ViewUnlink, State: catalog.OpDone, Path: "j", OpID: 4, FileKey: "10"},
		{ID: 9, Kind: catalog.ViewRename, State: catalog.OpDone, Path: "k", Path2: "l"},
		{ID: 10, Kind: catalog.ViewRename, State: catalog.OpDone, Path: "m", Path2: "k"},
		{ID: 11, Kind: catalog.ViewUnlink, State: catalog.OpDone, Path: "k", OpID: 5, FileKey: "11"},
	}}
	for path, want := range map[string]bool{
		"d/a": true,  // renamed, then its folder, then deleted
		"d/b": true,  // the folder's alone
		"e/c": false, // renamed to the name after the deletion there
		"d/c": false, // the same, from the folder's old name
		"f":   true,  // renamed onto another, then replaced itself
		"g":   true,  // replaced
		"h":   false, // the last to take that name
		"i":   false, // a rename still planned
		"k":   false, // renamed away before the file that took its name was deleted
		"m":   true,  // that file
	} {
		if got := p.deletedThroughView(&catalog.FileRow{Path: path}); got != want {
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
		if got := p.viewKeeps("t1", tc.place, tc.target); got != tc.want {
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
		{"later than a rename that takes the path itself", "Films/a.mkv", "t1", 1, []string{"Films/a.mkv"}},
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
		{"at a folder's own old name, as a file named like it", "Shows/D", "t1", 0, []string{"Shows/D"}},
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

// The places a folder's path takes through the folders' renames of the view later than the one given, made on a disk
// as they journaled it a holder, at or above the path, in their order (folderTrail; Trail in ViewNames.tla): one at or
// before the one given, a file's, one with no second name, one of another holder, one elsewhere or something else than
// a rename takes it nowhere, and what follows them still does.
func TestThePlacesAFoldersPathTakesThroughTheView(t *testing.T) {
	folder := func(id int64, from, to string, holders ...string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Folder: true, Path: from, Path2: to, Holders: holders}
	}
	ops := []catalog.ViewOp{
		folder(1, "S/D", "S/A", "t1"),
		folder(2, "S/D", "S/B", "t1"),
		{ID: 3, Kind: catalog.ViewRename, Path: "S/D", Path2: "S/C"},
		{ID: 4, Kind: catalog.ViewMkdir, Folder: true, Path: "S/D"},
		folder(5, "S/D", "S/G", "t2"),
		folder(6, "T/Q", "T/R", "t1"),
		folder(7, "S", "V", "t1"),
		folder(8, "V/D", "V/E", "t1"),
		folder(9, "V/E", "", "t1"),
	}
	for _, tc := range []struct {
		name, path, disk string
		after            int64
		want             []string
	}{
		{"past the one given, through a folder above, then its own", "S/D", "t1", 2, []string{"S/D", "V/D", "V/E"}},
		{"on another holder", "S/D", "t2", 2, []string{"S/D", "S/G"}},
		{"from the first", "S/D", "t1", 0, []string{"S/D", "S/A", "V/A"}},
		{"elsewhere", "T/Q/x", "t1", 2, []string{"T/Q/x", "T/R/x"}},
		{"past every one", "S/D", "t1", 9, []string{"S/D"}},
	} {
		if got := folderTrail(ops, tc.path, tc.disk, tc.after); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, not %q", tc.name, got, tc.want)
		}
	}
}

// A folder's rename of the view waits for a later operation of the view at or above its old name or a name its chain
// passed: one under way among those the pass read, or one journaled since the pass began; never for one elsewhere, an
// earlier one, or itself (underWay; specs.md §21.2; flaws 44 and 45, the maintainer's remedy of 2026-12-05, "wait then
// follow").
func TestAFoldersRenameOfTheViewWaitsForALaterOneAtItsNames(t *testing.T) {
	rename := catalog.ViewOp{ID: 5, Kind: catalog.ViewRename, Folder: true, State: catalog.OpDone, Path: "S/D", Path2: "S/E"}
	for _, tc := range []struct {
		name string
		open []catalog.ViewOp
		now  []catalog.ViewOp
		want bool
	}{
		{"alone", nil, nil, false},
		{"under way at its new name", []catalog.ViewOp{{ID: 6, Kind: catalog.ViewRename, Folder: true, State: catalog.OpPlanned, Path: "S/E", Path2: "S/F"}}, nil, true},
		{"under way above its old name", []catalog.ViewOp{{ID: 6, Kind: catalog.ViewRename, Folder: true, State: catalog.OpPlanned, Path: "S", Path2: "T"}}, nil, true},
		{"under way elsewhere", []catalog.ViewOp{{ID: 6, Kind: catalog.ViewCreate, State: catalog.OpPlanned, Path: "T/x"}}, nil, false},
		{"under way, earlier", []catalog.ViewOp{{ID: 4, Kind: catalog.ViewRename, Folder: true, State: catalog.OpPlanned, Path: "S/E", Path2: "S/F"}}, nil, false},
		{"done, at its old name", []catalog.ViewOp{{ID: 6, Kind: catalog.ViewMkdir, Folder: true, State: catalog.OpDone, Path: "S/D"}}, nil, false},
		{"journaled since the pass began", nil, []catalog.ViewOp{{ID: 10, Kind: catalog.ViewMkdir, Folder: true, State: catalog.OpDone, Path: "S/D"}}, true},
		{"journaled since, elsewhere", nil, []catalog.ViewOp{{ID: 10, Kind: catalog.ViewMkdir, Folder: true, State: catalog.OpDone, Path: "T"}}, false},
		{"read when the pass began", nil, []catalog.ViewOp{{ID: 9, Kind: catalog.ViewMkdir, Folder: true, State: catalog.OpDone, Path: "S/D"}}, false},
	} {
		p := &pass{viewNext: 10, viewNow: tc.now}
		open := append([]catalog.ViewOp{rename}, tc.open...)
		if got := p.underWay(open, &open[0]); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
	// Itself under way, as a rename is while it runs: no later operation.
	itself := rename
	itself.State = catalog.OpPlanned
	p := &pass{viewNext: 10, viewNow: []catalog.ViewOp{itself}}
	if p.underWay([]catalog.ViewOp{itself}, &itself) {
		t.Error("a rename under way waits for itself")
	}
}

// A file waits for the next pass when an operation of the view journaled since this pass began is at, below or above a
// name of it: its path, where the view presents it, where a copy sits, or where a walk found a copy moved; a copy's
// verdict that moves nothing gives no name (touchedSince; flaw 43, the maintainer's remedy of 2026-12-05,
// "journaled-since").
func TestAFileTouchedByAnOperationOfTheViewJournaledSinceThePassBegan(t *testing.T) {
	f := &catalog.FileRow{ID: 7, Path: "S/a.mkv", Copies: []catalog.CopyRow{{Disk: "t1"}, {Disk: "t2"}}}
	for _, tc := range []struct {
		name  string
		seen  []watch.CopySeen
		later string
		want  bool
	}{
		{"none", nil, "", false},
		{"at its path", nil, "S/a.mkv", true},
		{"above its path", nil, "S", true},
		{"where a walk found a copy moved", []watch.CopySeen{{FileID: 7, Verdict: solver.VerdictMoved, Target: "O/a.mkv"}}, "O/a.mkv", true},
		{"a copy found at its place", []watch.CopySeen{{FileID: 7, Verdict: solver.VerdictThere}}, "O/a.mkv", false},
		{"elsewhere", []watch.CopySeen{{FileID: 7, Verdict: solver.VerdictMoved, Target: "O/a.mkv"}}, "P", false},
	} {
		p := &pass{walked: map[string]bool{"t1": true, "t2": true}, seen: map[string][]watch.CopySeen{"t2": tc.seen}}
		if tc.later != "" {
			p.viewLater = []catalog.ViewOp{{ID: 9, Kind: catalog.ViewMkdir, Folder: true, Path: tc.later}}
		}
		if got := p.touchedSince(f); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

// A folder's rename of the view that a holder made on its disk alone has something left to take there while another
// disk that held the folder, and did not make the rename, holds an entry below the old name with no job of that rename
// from that name to that one, even with no file of the catalog below it; never for a disk that held none of it, nor
// for a holder that made the rename and holds a user's folder at the old name (missedBy; specs.md §21.2;
// conformance/models/README.md, observation 5, flaw 42, the maintainer's remedy of 2026-12-05, "holder-keys"). A disk's
// entry records a folder by its inode at a name, or none (recordsAny).
func TestWhatAFoldersRenameOfTheViewLeftToTake(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.mkdir("t2", "S/E/sub")
	b.scan(true)
	p := &pass{db: b.db, made: map[int64]map[string]bool{}}
	ctx := t.Context()
	job := func(from, to string) {
		t.Helper()
		payload := `{"from_b64":"` + base64.StdEncoding.EncodeToString([]byte(from)) + `","to_b64":"` + base64.StdEncoding.EncodeToString([]byte(to)) + `"}`
		b.exec("INSERT INTO jobs(kind, src_disk, dst_disk, payload, state) VALUES ('rename', 't1', 't2', ?, 'queued')", payload)
	}
	back := func(holders ...string) *catalog.ViewOp {
		return &catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Folder: true, State: catalog.OpDone, Disk: "t1", Path: "S/E", Path2: "S/D", Holders: holders}
	}
	for _, tc := range []struct {
		name string
		v    *catalog.ViewOp
		made map[string]bool
		job  [2]string
		want bool
	}{
		{"an empty folder below it on a holder", back(), nil, [2]string{}, true},
		{"on a disk that held none of it", back("t1", "t3"), nil, [2]string{}, false},
		{"on a holder that made it", back(), map[string]bool{"t2": true}, [2]string{}, false},
		{"with a job of another rename from that name", back(), nil, [2]string{"S/E", "S/X"}, true},
		{"with a job of that rename", back(), nil, [2]string{"S/E", "S/D"}, false},
	} {
		if tc.job[0] != "" {
			job(tc.job[0], tc.job[1])
		}
		p.made[tc.v.ID] = tc.made
		if got, err := p.missedBy(ctx, tc.v); err != nil || got != tc.want {
			t.Errorf("%s: %v, %v", tc.name, got, err)
		}
	}
	ino, err := strconv.ParseUint(b.text("SELECT file_key FROM entries WHERE disk_id = 't2' AND lpath = ?", []byte("S/E/sub")), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		ino  uint64
		want bool
	}{
		{"its own", ino, true},
		{"another", ino + 1, false},
	} {
		if got, err := p.recordsAny(ctx, "t2", &fsx.Stat{Ino: tc.ino}, []string{"S/X", "S/E/sub"}); err != nil || got != tc.want {
			t.Errorf("an entry recording %s folder: %v, %v", tc.name, got, err)
		}
	}
}

// The disks that may follow a folder found renamed are the holders the view's renames of that folder, from that name
// to that one, journaled, but those that made one and hold a user's folder at the old name again; another operation
// of the view, a file's rename at those names or a folder's from another name, journals none (viewHolders, heldOnly;
// specs.md §21.2; the maintainer's remedies of 2026-12-04 and 2026-12-05, "holder-keys").
func TestTheDisksThatMayFollowAFolderFoundRenamed(t *testing.T) {
	move := watch.FolderMove{From: "S/D", To: "S/E"}
	all := []string{"t1", "t2", "t3", "t4"}
	for _, tc := range []struct {
		name string
		ops  []catalog.ViewOp
		want []string
	}{
		{"none journaled", nil, all},
		{"its own, past a file's rename and a folder's from another name", []catalog.ViewOp{
			{ID: 1, Kind: catalog.ViewRename, Path: "S/D", Path2: "S/E"},
			{ID: 2, Kind: catalog.ViewRename, Folder: true, Path: "S/C", Path2: "S/E", Holders: []string{"t4"}},
			{ID: 3, Kind: catalog.ViewRename, Folder: true, Path: "S/D", Path2: "S/X", Holders: []string{"t4"}},
			{ID: 4, Kind: catalog.ViewRename, Folder: true, Path: "S/D", Path2: "S/E", Holders: []string{"t1", "t2", "t3"}},
		}, []string{"t1", "t3"}},
		{"from before migration 0028", []catalog.ViewOp{{ID: 4, Kind: catalog.ViewRename, Folder: true, Path: "S/D", Path2: "S/E"}}, all},
	} {
		p := &pass{viewOps: tc.ops, made: map[int64]map[string]bool{4: {"t2": true}}}
		if got := p.heldOnly(move, slices.Clone(all)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, not %q", tc.name, got, tc.want)
		}
	}
}
