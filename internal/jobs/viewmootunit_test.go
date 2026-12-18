package jobs

import (
	"math"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
)

// A file the view made, then moved for room, done, from its disk to a disk never read again, a disk failed or one taken
// out of the pool, went with that disk: its make is moot. A later operation of another kind, a move still planned, a
// move of another file, an earlier move, and a move to a disk of the pool still read take nothing away with them
// (specs.md §21.2; flaw 80 of conformance/models/README.md, the maintainer's remedy of 2026-12-12).
func TestAFileTheViewMadeGoesWithTheDiskItWasMovedTo(t *testing.T) {
	p := &pass{config: &config.Config{Disks: []config.Disk{{ID: "t1"}, {ID: "t2", State: config.DiskFailed}, {ID: "t3"}}}}
	made := catalog.ViewOp{ID: 2, Kind: catalog.ViewCreate, Disk: "t1", Path: "Films/a.mkv", State: catalog.OpDone}
	move := func(id int64, to, path string, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewMove, Disk: to, Disk2: "t1", Path: path, State: state}
	}
	for _, tc := range []struct {
		name string
		open []catalog.ViewOp
		want bool
	}{
		{"moved to a disk failed", []catalog.ViewOp{made, move(3, "t2", "Films/a.mkv", catalog.OpDone)}, true},
		{"moved to a disk taken out of the pool", []catalog.ViewOp{made, move(3, "t9", "Films/a.mkv", catalog.OpDone)}, true},
		{"a later operation of another kind", []catalog.ViewOp{made, {ID: 3, Kind: catalog.ViewUnlink, Disk: "t1", Path: "Other/b.mkv", State: catalog.OpDone}}, false},
		{"a move still planned", []catalog.ViewOp{made, move(3, "t2", "Films/a.mkv", catalog.OpPlanned)}, false},
		{"a move of another file", []catalog.ViewOp{made, move(3, "t2", "Films/b.mkv", catalog.OpDone)}, false},
		{"an earlier move", []catalog.ViewOp{move(1, "t2", "Films/a.mkv", catalog.OpDone), made}, false},
		{"moved to a disk of the pool still read", []catalog.ViewOp{made, move(3, "t3", "Films/a.mkv", catalog.OpDone)}, false},
	} {
		if got := p.movedToTakenOut(tc.open, &made); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A file's rename or replacement of the view comes back when the later renames and replacements of files done on its
// disk take what it moved from its new name back to its old one. An earlier operation at its new name, a later one
// still planned, a folder's rename, and an operation on another disk carry nothing; neither does an operation of
// another kind than a file's rename or replacement come back (specs.md §21.2; flaw 83 of conformance/models/README.md,
// the maintainer's remedy of 2026-12-12, "there and back").
func TestARenameOfTheViewComesBackByTheLaterOnesOnItsDisk(t *testing.T) {
	rename := func(id int64, disk, from, to, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Disk: disk, Path: from, Path2: to, State: state}
	}
	for _, tc := range []struct {
		name string
		ops  []catalog.ViewOp
		at   int
		want bool
	}{
		{"a rename renamed back", []catalog.ViewOp{rename(1, "t1", "a", "b", catalog.OpDone), rename(2, "t1", "b", "a", catalog.OpDone)}, 0, true},
		{"a replacement renamed back", []catalog.ViewOp{
			{ID: 1, Kind: catalog.ViewReplace, Disk: "t1", Path: "a", Path2: "b", State: catalog.OpDone},
			rename(2, "t1", "b", "a", catalog.OpDone),
		}, 0, true},
		{"past an earlier rename from its new name", []catalog.ViewOp{
			rename(1, "t1", "b", "c", catalog.OpDone), rename(2, "t1", "a", "b", catalog.OpDone), rename(3, "t1", "b", "a", catalog.OpDone),
		}, 1, true},
		{"a rename back still planned", []catalog.ViewOp{rename(1, "t1", "a", "b", catalog.OpDone), rename(2, "t1", "b", "a", catalog.OpPlanned)}, 0, false},
		{"a folder's rename back", []catalog.ViewOp{
			rename(1, "t1", "a", "b", catalog.OpDone), {ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "b", Path2: "a", Folder: true, State: catalog.OpDone},
		}, 0, false},
		{"a rename back on another disk", []catalog.ViewOp{rename(1, "t1", "a", "b", catalog.OpDone), rename(2, "t2", "b", "a", catalog.OpDone)}, 0, false},
		{"a deletion", []catalog.ViewOp{{ID: 1, Kind: catalog.ViewUnlink, Disk: "t1", Path: "a", State: catalog.OpDone}}, 0, false},
	} {
		p := &pass{viewOps: tc.ops}
		if got := p.cameBack(&p.viewOps[tc.at]); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A file's rename of the view is undone when no place of its new name's trail on its disk holds the inode it moved; but
// not while a later replacement or deletion of the view, not undone, sent to the trash of that disk the copy at a place
// of that trail (flaw 87 of conformance/models/README.md, the maintainer's remedy of 2026-12-14). A later operation of
// another kind, a later rename along the trail, and a deletion elsewhere on that disk hold nothing back.
func TestAFilesRenameOfTheViewIsUndoneUnlessTheViewTrashedItsCopy(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Other/k.mkv", "k")
	b.scan(true)
	renamed := catalog.ViewOp{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "Films/a.tmp", Path2: "Films/a.mkv", FileKey: "1", State: catalog.OpDone}
	replaced := renamed
	replaced.Kind = catalog.ViewReplace
	for _, tc := range []struct {
		name  string
		v     catalog.ViewOp
		later []catalog.ViewOp
		want  bool
	}{
		{"a rename alone", renamed, nil, true},
		{"a replacement alone", replaced, nil, true},
		{"a later make elsewhere", renamed, []catalog.ViewOp{{ID: 3, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Other/N", Folder: true, State: catalog.OpDone}}, true},
		{"a later rename along the trail", renamed, []catalog.ViewOp{{ID: 3, Kind: catalog.ViewRename, Disk: "t1", Path: "Films/a.mkv", Path2: "Films/b.mkv", State: catalog.OpDone}}, true},
		{"a later deletion elsewhere on its disk", renamed, []catalog.ViewOp{{ID: 3, Kind: catalog.ViewUnlink, Disk: "t1", Path: "Other/z.mkv", State: catalog.OpDone}}, true},
		{"a later deletion at its new name", renamed, []catalog.ViewOp{{ID: 3, Kind: catalog.ViewUnlink, Disk: "t1", Path: "Films/a.mkv", State: catalog.OpDone}}, false},
	} {
		p := unitPass(t, b, nil)
		p.viewOps = append([]catalog.ViewOp{tc.v}, tc.later...)
		p.viewNow = p.viewOps
		got, err := p.fileUndone(t.Context(), &p.viewOps[0])
		if err != nil || got != tc.want {
			t.Errorf("%s: %v (%v), want %v", tc.name, got, err, tc.want)
		}
	}
}

// A make of the view is moot (makeMissed) when a later folder's rename of the view, done, from the make's name keyed on
// the make's disk the folder the make made there, or keyed nothing there, and that disk holds that folder there still:
// past renames at other names, keyed nothing or another folder. Not for an earlier rename, a removal, a file's rename,
// a rename still planned or undone, nor when the disk holds at the name a file or another folder, nor for a make that
// keyed nothing (specs.md §21.2; flaw 55 and observations 11 and 14 of conformance/models/README.md, the maintainer's
// remedies of 2026-12-08, "make-moot" and "make-moot-unkeyed").
func TestWhenAMakeOfTheViewIsMootByARenameItsDiskMissed(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.mkdir("t1", "Shows/E")
	b.mkdir("t1", "Shows/G")
	b.write("t1", "Shows/F", "a file")
	key := strconv.FormatUint(b.inode("t1", "Shows/E"), 10)
	rename := func(id int64, from, keyed, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Disk: "t1", Path: from, Path2: from + "2", Folder: true, State: state,
			AtNS: math.MaxInt64, HolderKeys: map[string]string{"t1": keyed}}
	}
	for _, tc := range []struct {
		name, path, key string
		journal         []catalog.ViewOp
		want            bool
	}{
		{"a rename keyed the folder there", "Shows/E", key, []catalog.ViewOp{rename(3, "Shows/E", key, catalog.OpDone)}, true},
		{"a rename keyed nothing there", "Shows/E", key, []catalog.ViewOp{rename(3, "Shows/E", "", catalog.OpDone)}, true},
		{"past a rename at another name that keyed nothing", "Shows/E", key, []catalog.ViewOp{
			rename(3, "Other/X", "", catalog.OpDone), rename(4, "Shows/E", key, catalog.OpDone),
		}, true},
		{"past a rename that keyed another folder", "Shows/E", key, []catalog.ViewOp{
			rename(3, "Shows/E", "999", catalog.OpDone), rename(4, "Shows/E", key, catalog.OpDone),
		}, true},
		{"a rename that keyed the folder at another name", "Shows/E", key, []catalog.ViewOp{
			rename(3, "Other/X", key, catalog.OpDone), rename(4, "Shows/E", "", catalog.OpDone),
		}, false},
		{"an earlier rename", "Shows/E", key, []catalog.ViewOp{rename(1, "Shows/E", "", catalog.OpDone)}, false},
		{"a removal", "Shows/E", key, []catalog.ViewOp{
			{ID: 3, Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/E", Folder: true, State: catalog.OpDone, AtNS: math.MaxInt64},
		}, false},
		{"a file's rename", "Shows/E", key, []catalog.ViewOp{
			{ID: 3, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/E", Path2: "Shows/E2", State: catalog.OpDone, AtNS: math.MaxInt64},
		}, false},
		{"a rename still planned", "Shows/E", key, []catalog.ViewOp{rename(3, "Shows/E", key, catalog.OpPlanned)}, false},
		{"a rename undone", "Shows/E", key, []catalog.ViewOp{rename(3, "Shows/E", key, catalog.OpUndone)}, false},
		{"a file at the name", "Shows/F", strconv.FormatUint(b.inode("t1", "Shows/F"), 10), []catalog.ViewOp{rename(3, "Shows/F", "", catalog.OpDone)}, false},
		{"another folder at the name", "Shows/G", key, []catalog.ViewOp{rename(3, "Shows/G", "", catalog.OpDone)}, false},
		{"a make that keyed nothing", "Shows/E", "", []catalog.ViewOp{rename(3, "Shows/E", "", catalog.OpDone)}, false},
	} {
		p := unitPass(t, b, nil)
		made := catalog.ViewOp{ID: 2, Kind: catalog.ViewMkdir, Disk: "t1", Path: tc.path, Folder: true, State: catalog.OpDone,
			HolderKeys: map[string]string{"t1": tc.key}}
		p.viewNow = tc.journal
		got, err := p.makeMissed(t.Context(), &made)
		if err != nil || got != tc.want {
			t.Errorf("%s: %v (%v), want %v", tc.name, got, err, tc.want)
		}
	}
}

// makeMissed reads the folder's creation time against the rename that keyed it, or keyed nothing, at the make's name:
// never against an earlier rename at another name that keyed nothing, nor one that keyed another folder there, each
// journaled before the folder was born (flaw 47 of conformance/models/README.md, "born-after").
func TestAMootMakeReadsItsFoldersBirthAgainstTheRenameAtItsName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.realClock()
	b.mkdir("t1", "Shows/E")
	born := b.birthOf("t1", "Shows/E")
	key := strconv.FormatUint(b.inode("t1", "Shows/E"), 10)
	rename := func(id int64, from, keyed string, at int64) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Disk: "t1", Path: from, Path2: from + "2", Folder: true,
			State: catalog.OpDone, AtNS: at, HolderKeys: map[string]string{"t1": keyed}}
	}
	for name, first := range map[string]catalog.ViewOp{
		"at another name, keyed nothing": rename(3, "Other/X", "", born-1),
		"keyed another folder":           rename(3, "Shows/E", "999", born-1),
	} {
		p := unitPass(t, b, nil)
		made := catalog.ViewOp{ID: 2, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/E", Folder: true, State: catalog.OpDone,
			HolderKeys: map[string]string{"t1": key}}
		p.viewNow = []catalog.ViewOp{first, rename(4, "Shows/E", key, math.MaxInt64)}
		if got, err := p.makeMissed(t.Context(), &made); err != nil || !got {
			t.Errorf("past a rename %s: %v (%v), want moot", name, got, err)
		}
	}
}

// A folder's rename of the view has its rename back in the next operation of the view at or above either of its names,
// past those beside them and those strictly inside the folder, when that is a folder's rename from its new name to its
// old (renameBack; flaw 42's variant of conformance/models/README.md, the maintainer's remedy of 2026-12-05,
// "inside-past"). Another operation there first, or a rename on to a third name, leaves it with none.
func TestTheRenameBackOfAFoldersRenameOfTheView(t *testing.T) {
	rename := func(id int64, from, to string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Disk: "t1", Path: from, Path2: to, Folder: true, State: catalog.OpDone}
	}
	made := func(id int64, kind, path string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Disk: "t1", Path: path, Folder: kind == catalog.ViewMkdir, State: catalog.OpDone}
	}
	for _, tc := range []struct {
		name string
		open []catalog.ViewOp
		want int64
	}{
		{"renamed back at once", []catalog.ViewOp{rename(1, "Shows/D", "Shows/E"), rename(2, "Shows/E", "Shows/D")}, 2},
		{"past a file made beside", []catalog.ViewOp{
			rename(1, "Shows/D", "Shows/E"), made(2, catalog.ViewCreate, "Other/x.mkv"), rename(3, "Shows/E", "Shows/D"),
		}, 3},
		{"past a file made inside the folder", []catalog.ViewOp{
			rename(1, "Shows/D", "Shows/E"), made(2, catalog.ViewCreate, "Shows/E/x.mkv"), rename(3, "Shows/E", "Shows/D"),
		}, 3},
		{"a folder made at its old name first", []catalog.ViewOp{
			rename(1, "Shows/D", "Shows/E"), made(2, catalog.ViewMkdir, "Shows/D"), rename(3, "Shows/E", "Shows/D"),
		}, 0},
		{"renamed on to a third name", []catalog.ViewOp{rename(1, "Shows/D", "Shows/E"), rename(2, "Shows/E", "Shows/F")}, 0},
		{"none after it", []catalog.ViewOp{rename(1, "Shows/D", "Shows/E")}, 0},
	} {
		var got int64
		if w := renameBack(tc.open, 0); w != nil {
			got = w.ID
		}
		if got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}
