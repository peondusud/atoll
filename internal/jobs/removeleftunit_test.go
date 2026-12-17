package jobs

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// What removeLeftAt does at a removal's name on a disk where a file now holds the inode the removal keyed there, given
// out again once the folder went, on a disk that gives no creation time to tell the two apart: nothing, as it takes
// away only a folder; no operation of its own is journaled, and the file stays.
func TestARemovalOfTheViewLeavesAFileWithItsFoldersInode(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "N", "x")
	b.scan(true)
	key := b.text("SELECT file_key FROM copies WHERE disk_id = 't2'")
	p := unitPass(t, b, nil)
	v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRmdir, Disk: "t2", Path: "N", Folder: true, State: catalog.OpDone,
		Holders: []string{"t2"}, HolderKeys: map[string]string{"t2": key}, AtNS: math.MaxInt64}
	went, err := p.removeLeftAt(t.Context(), &v, "t2")
	if err != nil || went {
		t.Errorf("went %v, %v", went, err)
	}
	if n := b.text("SELECT count(*) FROM ops"); n != "0" {
		t.Errorf("%s operations journaled", n)
	}
	if got := b.readMedia("t2", "N"); got != "x" {
		t.Errorf("t2 holds at N %q", got)
	}
}

// Two folders removed through the view, each left on a disk the view held no handle on and keyed there: the first pass
// that looks at that disk takes both away, each removal on its own, and takes both in.
func TestTheFoldersTwoRemovalsOfTheViewLeftGoInOnePass(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/x.mkv", "x")
		b.mkdir(id, "Shows/A")
		b.mkdir(id, "Shows/B")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, handles := b.viewAndHandles()
	handles.Drop("t2")
	for _, name := range []string{"Shows/A", "Shows/B"} {
		if err := w.Rmdir(t.Context(), name, viewer); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.text("SELECT count(*) FROM view_holders WHERE disk_id = 't2' AND folder_key <> ''"); got != "2" {
		t.Fatalf("the removals keyed %s folders on t2", got)
	}
	b.pass()
	for _, name := range []string{"Shows/A", "Shows/B"} {
		if b.exists("t2", "media/"+name) {
			t.Errorf("the pass left %s on t2", name)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Before a folder's job takes a name on a disk, leftGoesFirst takes away the folder there that a removal of the view,
// done, keyed on that disk and left, and says whether it went: past removals of other names. Not for a removal still
// planned, a make of the view, a removal keyed nothing or another folder, nor while the folder holds something. A folder
// a user put at the name as the removal ran stays, and the removal's own went (the maintainer's remedies of 2026-12-07,
// "left-first", and 2026-12-08, "keyed-left"; flaw 54 of conformance/models/README.md).
func TestTheFolderARemovalOfTheViewLeftGoesBeforeAJobTakesItsName(t *testing.T) {
	op := func(id int64, kind, path, key, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Disk: "t1", Path: path, Folder: true, State: state, AtNS: math.MaxInt64,
			Holders: []string{"t1", "t2"}, HolderKeys: map[string]string{"t2": key}}
	}
	for _, tc := range []struct {
		name     string
		full     bool
		replaced bool
		ops      func(key string) []catalog.ViewOp
		want     bool
	}{
		{"the removal", false, false, func(key string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewRmdir, "Shows/A", key, catalog.OpDone)}
		}, true},
		{"past a removal of another name", false, false, func(key string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewRmdir, "Shows/B", key, catalog.OpDone), op(2, catalog.ViewRmdir, "Shows/A", key, catalog.OpDone)}
		}, true},
		{"a removal still planned", false, false, func(key string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewRmdir, "Shows/A", key, catalog.OpPlanned)}
		}, false},
		{"a make of the view", false, false, func(key string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewMkdir, "Shows/A", key, catalog.OpDone)}
		}, false},
		{"a removal keyed nothing", false, false, func(string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewRmdir, "Shows/A", "", catalog.OpDone)}
		}, false},
		{"a removal keyed another folder", false, false, func(string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewRmdir, "Shows/A", "1", catalog.OpDone)}
		}, false},
		{"the folder holding something", true, false, func(key string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewRmdir, "Shows/A", key, catalog.OpDone)}
		}, false},
		{"a user's folder put at the name as it ran", false, true, func(key string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewRmdir, "Shows/A", key, catalog.OpDone)}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/x.mkv", "x")
			}
			b.mkdir("t2", "Shows/A")
			if tc.full {
				b.write("t2", "Shows/A/y.mkv", "y")
			}
			b.scan(true)
			key := strconv.FormatUint(b.inode("t2", "Shows/A"), 10)
			shows := filepath.Join(b.dirs["t2"], "media", "Shows")
			if tc.replaced {
				b.fail[b.dirs["t2"]] = func(call, name string) error {
					if call == "rmdir" && name == "A" {
						b.fail[b.dirs["t2"]] = nil
						if err := os.Rename(filepath.Join(shows, "A"), filepath.Join(shows, "Z")); err != nil {
							return err
						}
						if err := os.Mkdir(filepath.Join(shows, "A"), 0o755); err != nil {
							return err
						}
						return os.WriteFile(filepath.Join(shows, "A", "u.mkv"), []byte("u"), 0o644)
					}
					return nil
				}
			}
			p := unitPass(t, b, nil)
			p.viewOps = tc.ops(key)
			st := b.statOf("t2", "Shows/A")
			went, err := p.leftGoesFirst(t.Context(), "t2", "Shows/A", &st)
			if err != nil || went != tc.want {
				t.Errorf("went %v (%v), want %v", went, err, tc.want)
			}
			if there := b.exists("t2", "media/Shows/A"); there != (!tc.want || tc.replaced) {
				t.Errorf("t2 holds Shows/A: %v", there)
			}
		})
	}
}
