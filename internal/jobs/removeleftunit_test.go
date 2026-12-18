package jobs

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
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
// done, keyed on that disk and left, and says whether it went: past removals of other names, and of that name that
// keyed another folder there, one since gone, as the view removes a name, makes it again and removes it again. Not for
// a removal still planned, a make of the view, a removal keyed nothing or another folder, nor while the folder holds
// something. A folder a user put at the name as the removal ran stays, and the removal's own went (the maintainer's
// remedies of 2026-12-07, "left-first", and 2026-12-08, "keyed-left"; flaw 54 of conformance/models/README.md).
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
		{"past a removal of the name that keyed another folder", false, false, func(key string) []catalog.ViewOp {
			return []catalog.ViewOp{op(1, catalog.ViewRmdir, "Shows/A", "1", catalog.OpDone), op(2, catalog.ViewRmdir, "Shows/A", key, catalog.OpDone)}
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

// reusedInodeDir gives a file at a name an inode, with no creation time to read, as a disk that exposes none hands the
// inode of a folder gone from that name out again to a file made there next.
type reusedInodeDir struct {
	fsx.Dir
	name string
	ino  uint64
}

func (d *reusedInodeDir) Unwrap() fsx.Dir { return d.Dir }

func (d *reusedInodeDir) Stat(name string) (fsx.Stat, error) {
	st, err := d.Dir.Stat(name)
	if err == nil && st.Kind == fsx.KindFile && name == d.name {
		st.Ino, st.HasBirth = d.ino, false
	}
	return st, err //nolint:wrapcheck // a test double
}

func (d *reusedInodeDir) OpenDir(name string) (fsx.Dir, error) {
	sub, err := d.Dir.OpenDir(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return &reusedInodeDir{Dir: sub, name: d.name, ino: d.ino}, nil
}

// The folder a removal of the view left went, though a file a user made at its name right after holds its very inode,
// on a disk with no creation time to tell the two apart: what the look finds at the name after the removal is no folder,
// whatever its inode (removeLeftAt).
func TestTheFolderARemovalOfTheViewLeftWentThoughAFileTookItsInode(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/x.mkv", "x")
	}
	b.mkdir("t2", "Shows/A")
	b.scan(true)
	ino := b.inode("t2", "Shows/A")
	at := filepath.Join(b.dirs["t2"], "media", "Shows", "A")
	b.tops[b.dirs["t2"]] = func(top fsx.Dir) fsx.Dir { return &reusedInodeDir{Dir: top, name: "A", ino: ino} }
	removed, made := false, false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		switch {
		case call == "rmdir" && name == "A":
			removed = true
		case call == "stat" && name == "A" && removed && !made:
			made = true
			return os.WriteFile(at, []byte("a user's"), 0o644)
		}
		return nil
	}
	p := unitPass(t, b, nil)
	v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/A", Folder: true, State: catalog.OpDone,
		Holders: []string{"t1", "t2"}, HolderKeys: map[string]string{"t2": strconv.FormatUint(ino, 10)}, AtNS: math.MaxInt64}
	went, err := p.removeLeftAt(t.Context(), &v, "t2")
	if err != nil || !went || !made {
		t.Errorf("went %v (%v), the file made %v", went, err, made)
	}
	if got := b.readMedia("t2", "Shows/A"); got != "a user's" {
		t.Errorf("t2 holds at Shows/A %q", got)
	}
}
