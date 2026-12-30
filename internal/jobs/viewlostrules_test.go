package jobs

import (
	"database/sql"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// What a replacement of the view put at its new name, by the operations of the view after it: still there, or elsewhere,
// and deleted through the view since, whatever name it had then.
func TestWhatARenameOntoANamePutThereByTheOperationsSince(t *testing.T) {
	op := func(id int64, kind, from, to, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Path: from, Path2: to, State: state, Disk: "t2"}
	}
	first := op(5, catalog.ViewReplace, "x", "y", catalog.OpDone)
	for name, c := range map[string]struct {
		since          []catalog.ViewOp
		stays, deleted bool
	}{
		"nothing since":                  {nil, true, false},
		"one before it":                  {[]catalog.ViewOp{op(4, catalog.ViewRename, "y", "z", catalog.OpDone)}, true, false},
		"a rename planned":               {[]catalog.ViewOp{op(6, catalog.ViewRename, "y", "z", catalog.OpPlanned)}, true, false},
		"a rename undone":                {[]catalog.ViewOp{op(6, catalog.ViewRename, "y", "z", catalog.OpUndone)}, true, false},
		"renamed":                        {[]catalog.ViewOp{op(6, catalog.ViewRename, "y", "z", catalog.OpDone)}, false, false},
		"deleted":                        {[]catalog.ViewOp{op(6, catalog.ViewUnlink, "y", "", catalog.OpDone)}, false, true},
		"a deletion elsewhere":           {[]catalog.ViewOp{op(6, catalog.ViewUnlink, "z", "", catalog.OpDone)}, true, false},
		"a folder's removal":             {[]catalog.ViewOp{op(6, catalog.ViewRmdir, "y", "", catalog.OpDone)}, true, false},
		"replaced":                       {[]catalog.ViewOp{op(6, catalog.ViewReplace, "w", "y", catalog.OpDone)}, false, false},
		"a replacement elsewhere":        {[]catalog.ViewOp{op(6, catalog.ViewReplace, "w", "z", catalog.OpDone)}, true, false},
		"renamed then deleted":           {[]catalog.ViewOp{op(6, catalog.ViewRename, "y", "z", catalog.OpDone), op(7, catalog.ViewUnlink, "z", "", catalog.OpDone)}, false, true},
		"renamed, its old name deleted":  {[]catalog.ViewOp{op(6, catalog.ViewRename, "y", "z", catalog.OpDone), op(7, catalog.ViewUnlink, "y", "", catalog.OpDone)}, false, false},
		"replaced, that version deleted": {[]catalog.ViewOp{op(6, catalog.ViewReplace, "w", "y", catalog.OpDone), op(7, catalog.ViewUnlink, "y", "", catalog.OpDone)}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			stays, deleted := sinceReplaced(append([]catalog.ViewOp{first}, c.since...), &first)
			if stays != c.stays || deleted != c.deleted {
				t.Errorf("stays %v, deleted %v; want %v, %v", stays, deleted, c.stays, c.deleted)
			}
		})
	}
}

// Only a replacement done, on a disk never read again, is lost with its disk: one still planned may never be made, and
// the rest of its disk's operations replace nothing.
func TestOnlyAReplacementDoneIsLostWithItsDisk(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.scan(true)
	op := func(id int64, kind, disk, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Path: "x", Path2: "y", State: state, Disk: disk, FileKey: "7", OpID: 1, OpKind: catalog.OpTrash, OpDisk: "t1", OpFileKey: strconv.FormatInt(80+id, 10)}
	}
	open := []catalog.ViewOp{
		op(1, catalog.ViewReplace, "t2", catalog.OpPlanned),
		op(2, catalog.ViewRename, "t2", catalog.OpDone),
		op(3, catalog.ViewReplace, "t1", catalog.OpDone),
		op(4, catalog.ViewReplace, "t2", catalog.OpDone),
	}
	left, err := replacementsOf(t.Context(), b.db, open, func(disk string) bool { return disk == "t2" }, func(disk string) bool { return disk == "t2" })
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || !left[4].lost || left[4].holds {
		t.Errorf("replacements left by their disk: %v, want the fourth alone, lost", left)
	}
	if got := standingOps(open, left); len(got) != 3 || got[2].ID != 3 {
		t.Errorf("%d operations stand, want the three others", len(got))
	}
	if got := unreplacedOf(open, left); len(got) != 2 || !got["t1\x0084"] || !got["t1\x00/y"] {
		t.Errorf("copies unreplaced: %v, want t1's, by its inode and by its name", got)
	}
}

// Which copy of a disk went to its trash for an operation of the view: the inode it sent, or the one a row older than the
// operation holds, but the file the replacement put there.
func TestWhatWentToTheTrashForTheView(t *testing.T) {
	v := &catalog.ViewOp{Kind: catalog.ViewUnlink, FileKey: "7", OpID: 1, AtNS: 100}
	at := func(ns int64) sql.NullInt64 { return sql.NullInt64{Int64: ns, Valid: true} }
	for name, c := range map[string]struct {
		mine bool
		key  string
		time sql.NullInt64
		want bool
	}{
		"the inode sent":                             {false, "7", at(200), true},
		"the inode sent, of the file that came":      {true, "7", at(200), true},
		"another, recorded before":                   {false, "8", at(99), true},
		"another, recorded at that instant":          {false, "8", at(100), true},
		"another, of a time the catalog has not got": {false, "8", sql.NullInt64{}, true},
		"another, changed since":                     {false, "8", at(101), false},
		"the file that came, recorded before":        {true, "8", at(99), false},
		"the file that came, its time not recorded":  {true, "8", sql.NullInt64{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := went(v, c.mine, sql.NullString{String: c.key, Valid: true}, c.time); got != c.want {
				t.Errorf("went: %v, want %v", got, c.want)
			}
		})
	}
}

// What a replacement of the view left on a disk never read again, by what the catalog holds of the file it moved: lost
// where no disk of the pool holds that file, which only a name the operations before give tells, and holding the name
// on the disk of its own trash while nothing after it took it from there.
func TestWhatAReplacementLeftOnADiskNeverReadAgain(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "both", "a film")
	b.write("t2", "both", "a film")
	b.write("t2", "alone", "another")
	b.scan(true)
	key := func(path string) string {
		return b.text("SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 't2' AND f.lpath = ?", []byte(path))
	}
	both, alone := key("both"), key("alone")
	replace := func(from, fileKey, trashDisk string) catalog.ViewOp {
		return catalog.ViewOp{ID: 5, Kind: catalog.ViewReplace, Path: from, Path2: "y", State: catalog.OpDone, Disk: "t2", FileKey: fileKey, OpID: 1, OpKind: catalog.OpTrash, OpDisk: trashDisk, OpFileKey: "80"}
	}
	rename := func(id int64, from, to, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Path: from, Path2: to, State: state, Disk: "t2"}
	}
	check := func(name string, lost, holds bool, ops ...catalog.ViewOp) {
		t.Helper()
		left, err := replacementsOf(t.Context(), b.db, ops, func(disk string) bool { return disk == "t2" }, func(disk string) bool { return disk == "t2" })
		if err != nil {
			t.Fatal(err)
		}
		if got := left[5]; got.lost != lost || got.holds != holds {
			t.Errorf("%s: lost %v, holds %v; want %v, %v", name, got.lost, got.holds, lost, holds)
		}
	}
	check("a file that disk held alone", true, false, replace("alone", alone, "t1"))
	check("a file another disk holds", false, false, replace("both", both, "t1"))
	check("its trash on its own disk", false, true, replace("both", both, "t2"))
	check("renamed on since", false, false, replace("both", both, "t2"), rename(9, "y", "z", catalog.OpDone))
	check("no inode journaled", false, false, replace("both", "", "t1"))
	check("renamed before", false, false, rename(3, "both", "x", catalog.OpDone), replace("x", both, "t1"))
	check("its rename before undone", true, false, rename(3, "both", "x", catalog.OpUndone), replace("x", both, "t1"))
	check("an inode the catalog holds at another name", true, false, replace("x", both, "t1"))
	b.exec("UPDATE copies SET state = 'pending' WHERE disk_id = 't1'")
	check("another disk's copy still to make", true, false, replace("both", both, "t1"))
}

// Which copies an operation of the view that sent one to the trash waits for: those the catalog holds at its name that
// went there, and no look finds.
func TestWhichCopyAnOperationOfTheViewWaitsFor(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "y", "a film")
	b.write("t2", "y", "a film")
	b.write("t1", "z", "another")
	b.scan(true)
	key := func(disk, path string) string {
		return b.text("SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = ? AND f.lpath = ?", disk, []byte(path))
	}
	changed := int64(b.count("SELECT ctime_ns FROM copies WHERE disk_id = 't1' AND file_key = ?", key("t1", "y")))
	unlink := func(path, fileKey, state string, at int64) catalog.ViewOp {
		return catalog.ViewOp{ID: 5, Kind: catalog.ViewUnlink, Path: path, State: state, Disk: "t1", FileKey: fileKey, OpID: 1, OpKind: catalog.OpTrash, OpDisk: "t1", AtNS: at}
	}
	replace := unlink("x", key("t2", "y"), catalog.OpDone, changed+1)
	replace.Kind, replace.Path2, replace.Disk, replace.OpFileKey = catalog.ViewReplace, "y", "t2", "1"
	later := catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "w", Path2: "z", State: catalog.OpPlanned, Disk: "t1"}
	for name, c := range map[string]struct {
		ops  []catalog.ViewOp
		want bool
	}{
		"the very copy":                        {[]catalog.ViewOp{unlink("y", key("t1", "y"), catalog.OpDone, changed+1)}, true},
		"an operation undone":                  {[]catalog.ViewOp{unlink("y", key("t1", "y"), catalog.OpUndone, changed+1)}, false},
		"another, recorded before":             {[]catalog.ViewOp{unlink("y", "1", catalog.OpDone, changed+1)}, true},
		"another, changed since":               {[]catalog.ViewOp{unlink("y", "1", catalog.OpDone, changed-1)}, false},
		"the file the replacement put there":   {[]catalog.ViewOp{replace}, false},
		"where a rename planned took the name": {[]catalog.ViewOp{unlink("w", key("t1", "z"), catalog.OpDone, changed+1), later}, true},
	} {
		p := newPass(b.db, b.config, b, true, nil, nil)
		p.viewNow = c.ops
		got, err := p.trashWaits(t.Context(), &c.ops[0])
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: waits %v, want %v", name, got, c.want)
		}
	}
}

// What the view did to a copy of a disk never read again: the one it sent to the trash is gone, and one that came to the
// name since is none of it.
func TestWhatTheViewDidToACopyOfADiskLost(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.neverReadAgain("failed", "t2")
	op := func(kind, disk string) catalog.ViewOp {
		v := catalog.ViewOp{ID: 5, Kind: kind, Path: "y", State: catalog.OpDone, Disk: disk, FileKey: "7", OpID: 1, OpKind: catalog.OpTrash, OpDisk: "t2", AtNS: 100}
		if kind == catalog.ViewReplace {
			v.Path, v.Path2, v.FileKey, v.OpFileKey = "x", "y", "70", "7"
		}
		return v
	}
	for _, v := range []catalog.ViewOp{op(catalog.ViewUnlink, "t2"), op(catalog.ViewReplace, "t2"), op(catalog.ViewReplace, "t1")} {
		for _, holds := range []bool{false, true} {
			p := newPass(b.db, b.config, b, true, nil, nil)
			p.viewOps, p.replacements = []catalog.ViewOp{v}, map[int64]replacement{5: {holds: holds}}
			copyOf := func(key string, ctime int64) *watch.CopySeen {
				f := &catalog.FileRow{ID: 1, Path: "y", Copies: []catalog.CopyRow{{Disk: "t2", FileKey: sql.NullString{String: key, Valid: true}, CtimeNS: sql.NullInt64{Int64: ctime, Valid: true}}}}
				return p.carriedOut(f, &f.Copies[0])
			}
			if s := copyOf("7", 200); s == nil || s.Verdict != solver.VerdictGone {
				t.Errorf("%s on %s: the copy it sent reads %+v, want gone", v.Kind, v.Disk, s)
			} else if want := holds && v.Kind == catalog.ViewReplace && v.Disk == "t2"; s.Overwritten != want {
				t.Errorf("%s on %s: overwritten %v, want %v", v.Kind, v.Disk, s.Overwritten, want)
			}
			if s := copyOf("8", 200); s != nil {
				t.Errorf("%s on %s: one that came since reads %+v, want as its row says", v.Kind, v.Disk, s)
			}
		}
	}
}

// A copy in the trash for a version lost with another disk is known by its inode or by its name there, and a replacement
// lost so deleted nothing.
func TestAReplacementLostDeletedNothing(t *testing.T) {
	p := &pass{unreplacedAt: map[string]bool{"t1\x007": true, "t1\x00/y": true}}
	for _, c := range []struct {
		disk, key, place string
		want             bool
	}{{"t1", "7", "z", true}, {"t1", "", "y", true}, {"t1", "8", "y", true}, {"t1", "8", "z", false}, {"t1", "", "z", false}, {"t2", "7", "y", false}} {
		if got := p.unreplaced(c.disk, c.key, c.place); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	v := catalog.ViewOp{ID: 5, Kind: catalog.ViewReplace, Path: "x", Path2: "y", State: catalog.OpDone, Disk: "t2", FileKey: "70", OpID: 1, OpKind: catalog.OpTrash, OpDisk: "t1", OpFileKey: "7"}
	for _, lost := range []bool{false, true} {
		p := &pass{viewOps: []catalog.ViewOp{v}, replacements: map[int64]replacement{5: {lost: lost}}}
		if got := p.deletedThroughView(&catalog.FileRow{Path: "y"}); got == lost {
			t.Errorf("lost %v: the file it replaced was deleted through the view: %v", lost, got)
		}
	}
	// A file whose copy on another disk has the inode by chance is not the one that came.
	f := &catalog.FileRow{ID: 1, Path: "y", Copies: []catalog.CopyRow{{Disk: "t1", FileKey: sql.NullString{String: "70", Valid: true}, CtimeNS: sql.NullInt64{Int64: 50, Valid: true}}}}
	v.AtNS = 100
	if !wentForFile(&v, f, &f.Copies[0]) {
		t.Error("a copy recorded before the replacement, of another file than the one that came, did not go")
	}
	f.Copies[0].FirstSeenNS = 150
	if wentForFile(&v, f, &f.Copies[0]) {
		t.Error("a copy first seen after the replacement, its change time before it, went to the trash there")
	}
	if v.OpFileKey = "70"; !wentForFile(&v, f, &f.Copies[0]) {
		t.Error("the inode the replacement sent to the trash, first seen after it, did not go")
	}
}

func TestAReplacementLostIsFollowedByAnotherFilmsAlone(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, disk := range []string{"t1", "t2"} {
		b.write(disk, "w.mkv", "film w")
		b.write(disk, "y.mkv", "film y")
		b.write(disk, "z.mkv", "film z")
	}
	b.write("t2", "alone.mkv", "film alone")
	b.scan(true)
	id := func(name string) sql.NullInt64 {
		return sql.NullInt64{Int64: int64(b.count("SELECT id FROM files WHERE lpath = ?", []byte(name))), Valid: true}
	}
	key := func(name, disk string) string {
		return b.text("SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = ? AND c.disk_id = ?", []byte(name), disk)
	}
	save := func(presented sql.NullInt64, sent string) catalog.ViewOp {
		return catalog.ViewOp{ID: 5, Kind: catalog.ViewReplace, Path: "y.save", Path2: "y.mkv", State: catalog.OpDone, Disk: "t2", FileKey: "999999",
			Presented: presented, OpID: 1, OpKind: catalog.OpTrash, OpDisk: "t2", OpFileKey: sent}
	}
	onto := func(disk, name string) catalog.ViewOp {
		return catalog.ViewOp{ID: 6, Kind: catalog.ViewReplace, Path: name, Path2: "y.mkv", State: catalog.OpDone, Disk: disk, FileKey: key(name, disk),
			Presented: id("y.mkv"), OpID: 2, OpKind: catalog.OpTrash, OpDisk: disk, OpFileKey: "999999"}
	}
	lost := func(disk string) bool { return disk == "t2" }
	for name, c := range map[string]struct {
		open    []catalog.ViewOp
		deleted bool
	}{
		"by a film held beside":               {[]catalog.ViewOp{save(id("y.mkv"), key("y.mkv", "t2")), onto("t2", "z.mkv")}, true},
		"on a disk still read":                {[]catalog.ViewOp{save(id("y.mkv"), key("y.mkv", "t2")), onto("t1", "z.mkv")}, false},
		"by a film that went with its disk":   {[]catalog.ViewOp{save(id("y.mkv"), key("y.mkv", "t2")), onto("t2", "alone.mkv")}, false},
		"another film's copy sent away there": {[]catalog.ViewOp{save(id("y.mkv"), key("w.mkv", "t2")), onto("t2", "z.mkv")}, true},
		"by its own film":                     {[]catalog.ViewOp{save(id("z.mkv"), ""), onto("t2", "z.mkv")}, false},
	} {
		left, err := replacementsOf(t.Context(), b.db, c.open, lost, lost)
		if err != nil {
			t.Fatal(err)
		}
		if left[5].deleted != c.deleted {
			t.Errorf("%s: deleted %v, want %v", name, left[5].deleted, c.deleted)
		}
	}
}

func TestASaveIsForTheFilmItsFirstNameLedTo(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "x.mkv", "film x")
	b.write("t2", "x.mkv", "film x")
	b.scan(true)
	b.exec("UPDATE copies SET old_lpath = CAST('late.mkv' AS BLOB) WHERE disk_id = 't1'")
	b.exec(`INSERT INTO view_ops(id, kind, disk_id, lpath, folder, state, at_ns, taken_ns) VALUES
		(1, 'create', 't1', CAST('y.save' AS BLOB), 0, 'done', 1, 2), (2, 'create', 't1', CAST('undone.save' AS BLOB), 0, 'undone', 1, 2),
		(3, 'create', 't2', CAST('other.save' AS BLOB), 0, 'done', 1, 2), (9, 'create', 't1', CAST('later.save' AS BLOB), 0, 'done', 1, 2)`)
	op := func(from string) catalog.ViewOp {
		return catalog.ViewOp{ID: 5, Kind: catalog.ViewReplace, Path: from, Path2: "y.mkv", State: catalog.OpDone, Disk: "t1", FileKey: "999999", Presented: sql.NullInt64{Int64: 7, Valid: true}}
	}
	for from, want := range map[string]int64{"y.save": 7, "x.mkv": 0, "late.mkv": 0, "deleted.mkv": noFile, "undone.save": noFile, "other.save": noFile, "later.save": noFile} {
		saved, err := savedKeysOf(t.Context(), b.db, []catalog.ViewOp{op(from)}, nil, func(string) bool { return false })
		if err != nil {
			t.Fatal(err)
		}
		if got := saved["t1\x00999999"]; got != want {
			t.Errorf("a file renamed from %s is a save for %d, want %d", from, got, want)
		}
	}
}

func TestAVersionLeftGivesWayWhereTheViewPutAnotherFileSince(t *testing.T) {
	op := func(id int64, kind, disk, from, to, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Disk: disk, Path: from, Path2: to, State: state}
	}
	folder := op(7, catalog.ViewRename, "t1", "x", "y", catalog.OpDone)
	folder.Folder = true
	for name, c := range map[string]struct {
		disk string
		lost bool
		ops  []catalog.ViewOp
		want bool
	}{
		"renamed there":               {"t1", true, []catalog.ViewOp{op(7, catalog.ViewRename, "t3", "x", "y", catalog.OpDone)}, true},
		"made there":                  {"t1", true, []catalog.ViewOp{op(7, catalog.ViewCreate, "t3", "y", "", catalog.OpDone)}, true},
		"nothing since":               {"t1", true, nil, false},
		"before it":                   {"t1", true, []catalog.ViewOp{op(4, catalog.ViewRename, "t3", "x", "y", catalog.OpDone)}, false},
		"at another name":             {"t1", true, []catalog.ViewOp{op(7, catalog.ViewRename, "t3", "y", "x", catalog.OpDone), op(8, catalog.ViewCreate, "t3", "x", "", catalog.OpDone)}, false},
		"undone":                      {"t1", true, []catalog.ViewOp{op(7, catalog.ViewRename, "t3", "x", "y", catalog.OpUndone)}, false},
		"a folder":                    {"t1", true, []catalog.ViewOp{folder}, false},
		"on a disk lost":              {"t1", true, []catalog.ViewOp{op(7, catalog.ViewRename, "t2", "x", "y", catalog.OpDone)}, false},
		"a replacement on that disk":  {"t2", true, []catalog.ViewOp{op(7, catalog.ViewRename, "t3", "x", "y", catalog.OpDone)}, false},
		"a replacement that is there": {"t1", false, []catalog.ViewOp{op(7, catalog.ViewRename, "t3", "x", "y", catalog.OpDone)}, false},
	} {
		v := op(5, catalog.ViewReplace, c.disk, "y.save", "y", catalog.OpDone)
		p := &pass{config: &config.Config{Disks: []config.Disk{{ID: "t1"}, {ID: "t2", State: config.DiskFailed}, {ID: "t3"}}},
			viewOps: append([]catalog.ViewOp{v}, c.ops...), replacements: map[int64]replacement{5: {lost: c.lost}}}
		if got := p.retakenBeside(&v); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
