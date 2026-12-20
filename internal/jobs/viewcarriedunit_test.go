package jobs

import (
	"math"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
)

// What the view's operations done on a disk failed since, which no pass took in, did to a copy there (carriedOut;
// "carried out on the other disks", flaws 81 and 83): a folder's rename held on that disk carries the copy below it
// along; one not held there, or of another folder, does nothing to it; an operation of another disk, or of a folder,
// before the deletion of the copy's file there leaves that deletion to say it is gone; a rename there and back leaves
// the copy where it was, and one still planned does nothing; on a disk that is not failed, nothing.
func TestWhatTheViewDidToACopyOnADiskFailedSince(t *testing.T) {
	done := func(v catalog.ViewOp) catalog.ViewOp { v.State = catalog.OpDone; return v }
	folder := func(from, to string, holders ...string) catalog.ViewOp {
		return done(catalog.ViewOp{Kind: catalog.ViewRename, Disk: "t2", Path: from, Path2: to, Folder: true, Holders: holders})
	}
	file := func(kind, disk, from, to string) catalog.ViewOp {
		return done(catalog.ViewOp{Kind: kind, Disk: disk, Path: from, Path2: to})
	}
	planned := func(v catalog.ViewOp) catalog.ViewOp { v.State = catalog.OpPlanned; return v }
	for _, tc := range []struct {
		name   string
		failed bool
		ops    []catalog.ViewOp
		want   string
	}{
		{"a folder's rename held there", true, []catalog.ViewOp{folder("D", "E", "t1", "t2")}, "moved E/x"},
		{"a folder's rename not held there", true, []catalog.ViewOp{folder("D", "E", "t2")}, "none"},
		{"another folder's rename", true, []catalog.ViewOp{folder("F", "G", "t1", "t2")}, "none"},
		{"a folder's rename, then a deletion", true, []catalog.ViewOp{folder("F", "G", "t1", "t2"), file(catalog.ViewUnlink, "t1", "D/x", "")}, "gone"},
		{"another disk's rename, then a deletion", true, []catalog.ViewOp{file(catalog.ViewRename, "t2", "D/x", "D/y"), file(catalog.ViewUnlink, "t1", "D/x", "")}, "gone"},
		{"a rename there and back", true, []catalog.ViewOp{file(catalog.ViewRename, "t1", "D/x", "D/y"), file(catalog.ViewRename, "t1", "D/y", "D/x")}, "none"},
		{"a rename still planned, then a folder's rename held there", true, []catalog.ViewOp{planned(file(catalog.ViewRename, "t1", "D/x", "D/z")), folder("D", "E", "t1", "t2")}, "moved E/x"},
		{"a rename, on a disk not failed", false, []catalog.ViewOp{file(catalog.ViewRename, "t1", "D/x", "D/y")}, "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			if tc.failed {
				b.takeOut("t1", "failed")
			}
			p := unitPass(t, b, nil)
			p.viewOps = tc.ops
			f := &catalog.FileRow{ID: 1, Path: "D/x", Copies: []catalog.CopyRow{{Disk: "t1"}, {Disk: "t2"}}}
			got := "none"
			if s := p.carriedOut(f, &f.Copies[0]); s != nil {
				got = string(s.Verdict)
				if s.Verdict == solver.VerdictMoved {
					got += " " + s.Target
				}
			}
			if got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
		})
	}
}

// The copies whose clock startTakenOut starts on a disk failed since the view's operations done there (flaw 79,
// "carried out on the other disks"): the copy of the disk the operation names, whichever copy of its file comes first;
// the file a replacement sent to the trash, whether its rename's old name holds no file of the catalog or one an earlier
// rename of the chain already took there.
func TestTheClocksTheViewsOperationsStartOnADiskFailedSince(t *testing.T) {
	done := func(kind, from, to string) catalog.ViewOp {
		return catalog.ViewOp{Kind: kind, Disk: "t2", Path: from, Path2: to, State: catalog.OpDone}
	}
	for _, tc := range []struct {
		name string
		ops  []catalog.ViewOp
		want string
	}{
		{"a deletion", []catalog.ViewOp{done(catalog.ViewUnlink, "a", "")}, "a:gone"},
		{"a replacement from a name the catalog holds no file at", []catalog.ViewOp{done(catalog.ViewReplace, "n", "y")}, "y:gone"},
		{"a rename, then a replacement from its new name", []catalog.ViewOp{done(catalog.ViewRename, "w", "x"), done(catalog.ViewReplace, "x", "y")}, "w:moved y:gone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				for _, name := range []string{"a", "w", "y"} {
					b.write(id, name, name)
				}
			}
			b.scan(true)
			b.takeOut("t2", "failed")
			p := unitPass(t, b, nil)
			p.viewOps = tc.ops
			for i := range p.viewOps {
				// Journaled after what the bench wrote, as the view journals what it does to a file that is there.
				p.viewOps[i].ID, p.viewOps[i].AtNS = int64(i+1), math.MaxInt64
			}
			if err := p.startTakenOut(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := b.text("SELECT coalesce(group_concat(p || ':' || k, ' '), '') FROM (SELECT CAST(f.lpath AS TEXT) AS p, c.gone_kind AS k FROM copies c JOIN files f ON f.id = c.file_id WHERE c.gone_kind IS NOT NULL ORDER BY f.lpath, c.disk_id)")
			if got != tc.want {
				t.Errorf("clocks %q, want %q", got, tc.want)
			}
			if n := b.text("SELECT count(*) FROM copies WHERE disk_id = 't1' AND gone_ns IS NOT NULL"); n != "0" {
				t.Errorf("%s copies of t1 clocked", n)
			}
		})
	}
}

// The places whose copies startTakenOut reads on a disk failed since: those of the view's operations of files done there
// that move or remove a file, a rename, a replacement or a deletion, and each one after an operation that does neither.
// An operation still planned, or one of another kind, starts no clock of a copy at its names, even one below a folder
// the view renamed there, when that disk's entry at the folder's old name is not the folder the journal keyed:
// carryFolders leaves that folder's copies where they are, and no operation of the view moved that one.
func TestTheViewsOperationsAClockOnADiskFailedSinceStartsFrom(t *testing.T) {
	op := func(kind, from, to, state string) catalog.ViewOp {
		return catalog.ViewOp{Kind: kind, Disk: "t2", Path: from, Path2: to, State: state}
	}
	for _, tc := range []struct {
		name string
		ops  []catalog.ViewOp
		want string
	}{
		{"an attribute's change, then a deletion", []catalog.ViewOp{op(catalog.ViewXattr, "w", "", catalog.OpDone), op(catalog.ViewUnlink, "a", "", catalog.OpDone)}, "a:gone"},
		{"a deletion still planned below a folder renamed", []catalog.ViewOp{op(catalog.ViewUnlink, "D/x", "", catalog.OpPlanned)}, ""},
		{"an attribute's change below a folder renamed", []catalog.ViewOp{op(catalog.ViewXattr, "D/x", "", catalog.OpDone)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				for _, name := range []string{"a", "w", "D/x"} {
					b.write(id, name, name)
				}
			}
			b.scan(true)
			b.takeOut("t2", "failed")
			p := unitPass(t, b, nil)
			p.viewOps = append(tc.ops, catalog.ViewOp{Kind: catalog.ViewRename, Disk: "t1", Path: "D", Path2: "E", Folder: true,
				State: catalog.OpDone, Holders: []string{"t1", "t2"}, HolderKeys: map[string]string{"t2": "1"}})
			for i := range p.viewOps {
				// Journaled after what the bench wrote, as the view journals what it does to a file that is there.
				p.viewOps[i].ID, p.viewOps[i].AtNS = int64(i+1), math.MaxInt64
			}
			if err := p.startTakenOut(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := b.text("SELECT coalesce(group_concat(p || ':' || k, ' '), '') FROM (SELECT CAST(f.lpath AS TEXT) AS p, c.gone_kind AS k FROM copies c JOIN files f ON f.id = c.file_id WHERE c.gone_kind IS NOT NULL ORDER BY f.lpath, c.disk_id)")
			if got != tc.want {
				t.Errorf("clocks %q, want %q", got, tc.want)
			}
		})
	}
}

// What carryFolders reads of a folder's operation of the view done on disks failed since (flaw 81, "carried out,
// folders too"): a disk with no entry at the old name, or one whose entry records another folder than the journal
// keyed there, gets nothing, and the next disk is read all the same; one whose entry records the folder the journal
// keyed there, or that the journal did not key, gets the rename as a move of its own, or the removal, its entry gone,
// on each such disk.
func TestWhatAFolderOperationOfTheViewCarriesOutOnDisksFailedSince(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		keys       map[string]string
		noEntry    string // a disk whose entry at the old name is gone
		want       string
	}{
		{"a rename, t1 without an entry, t2 not keyed", catalog.ViewRename, nil, "t1", "moves t2; entries t1:- t2:D t3:D"},
		{"a rename, t1 keyed with another folder, t2 keyed with its own", catalog.ViewRename, map[string]string{"t1": "1", "t2": "own"}, "", "moves t2; entries t1:D t2:D t3:D"},
		{"a removal on t1 and t2, keyed by neither", catalog.ViewRmdir, nil, "", "moves ; entries t3:D"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				b.write(id, "D/x", "x")
			}
			b.scan(true)
			if tc.noEntry != "" {
				b.exec("DELETE FROM entries WHERE disk_id = ? AND lpath = ?", tc.noEntry, []byte("D"))
			}
			keys := map[string]string{}
			for disk, key := range tc.keys {
				if key == "own" {
					key = b.text("SELECT file_key FROM entries WHERE disk_id = ? AND lpath = ?", disk, []byte("D"))
				}
				keys[disk] = key
			}
			b.takeOut("t1", "failed")
			b.takeOut("t2", "failed")
			p := unitPass(t, b, nil)
			v := catalog.ViewOp{ID: 1, Kind: tc.kind, Disk: "t1", Path: "D", Folder: true, State: catalog.OpDone,
				Holders: []string{"t1", "t2", "t3"}, HolderKeys: keys}
			if tc.kind == catalog.ViewRename {
				v.Path2 = "E"
			}
			p.viewOps = []catalog.ViewOp{v}
			if err := p.carryFolders(t.Context(), func(string, *catalog.FileRow, int) {}); err != nil {
				t.Fatal(err)
			}
			var moved []string
			for _, disk := range []string{"t1", "t2", "t3"} {
				if len(p.moves[disk]) > 0 {
					moved = append(moved, disk)
				}
			}
			got := "moves " + strings.Join(moved, " ") + "; entries " + b.text("SELECT coalesce(group_concat(d, ' '), '') FROM (SELECT disk_id || ':' || CAST(lpath AS TEXT) AS d FROM entries WHERE lpath = ? ORDER BY disk_id)", []byte("D"))
			if tc.noEntry != "" {
				got = strings.Replace(got, "entries ", "entries "+tc.noEntry+":- ", 1)
			}
			if got != tc.want {
				t.Errorf("%q, want %q", got, tc.want)
			}
		})
	}
}

// The operations carryFolders carries out: a folder's rename or removal done; not one still planned, and not a file's
// rename, which comes first and leaves the folder's rename after it to be carried out all the same.
func TestTheFolderOperationsOfTheViewCarriedOutOnADiskFailedSince(t *testing.T) {
	folder := func(state string) catalog.ViewOp {
		return catalog.ViewOp{Kind: catalog.ViewRename, Disk: "t1", Path: "D", Path2: "E", Folder: true, State: state, Holders: []string{"t1", "t2"}}
	}
	for _, tc := range []struct {
		name string
		ops  []catalog.ViewOp
		want int
	}{
		{"a folder's rename still planned", []catalog.ViewOp{folder(catalog.OpPlanned)}, 0},
		{"a file's rename, then a folder's", []catalog.ViewOp{{Kind: catalog.ViewRename, Disk: "t2", Path: "a", Path2: "b", State: catalog.OpDone}, folder(catalog.OpDone)}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "D/x", "x")
				b.write(id, "a", "a")
			}
			b.scan(true)
			b.takeOut("t2", "failed")
			p := unitPass(t, b, nil)
			p.viewOps = tc.ops
			for i := range p.viewOps {
				// Journaled after what the bench wrote, as the view journals what it does to a file that is there.
				p.viewOps[i].ID, p.viewOps[i].AtNS = int64(i+1), math.MaxInt64
			}
			carried := 0
			if err := p.carryFolders(t.Context(), func(string, *catalog.FileRow, int) { carried++ }); err != nil {
				t.Fatal(err)
			}
			if len(p.moves["t2"]) != tc.want || carried != tc.want {
				t.Errorf("moves on t2 %+v and %d copies carried, want %d", p.moves["t2"], carried, tc.want)
			}
		})
	}
}
