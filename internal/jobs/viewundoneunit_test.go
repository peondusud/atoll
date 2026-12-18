package jobs

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// Whether a pass reads the view's rename of Shows/D to Shows/E, made on t2, as undone directly on the disks
// (folderUndone; specs.md §21.2; the maintainer's remedies of 2026-12-04 and 2026-12-05, "journal the holders", "wait
// then follow", "made-past", "holder-keys"). It stands while a holder holds the folder at a place the view's renames put
// it, past the old name a rename back leaves it at; once one does, an error at a place or disk read after says nothing.
// It is undone on t2 when the folder there at the old name is another one, which the catalog took in, whatever a disk
// before t2 holds there that is none of it: a folder of a disk that held none of the folder when the view renamed it,
// one its catalog does not record, or one a later operation of the view made there. Not by a file at the old name, nor
// while t2's catalog holds below the old name a copy the folder took along, for a rename journaled with no key.
func TestWhenTheDisksUndoAFoldersRenameOfTheView(t *testing.T) {
	ino := func(b *bench, id, path string) string { return strconv.FormatUint(b.inode(id, path), 10) }
	gone := func(b *bench, id, path string) {
		b.t.Helper()
		if err := os.RemoveAll(filepath.Join(b.dirs[id], "media", path)); err != nil {
			b.t.Fatal(err)
		}
	}
	// t2's folder at the old name another one, which the catalog took in, t3 still holding the folder at the new name.
	another := func(b *bench) string {
		b.rename("t2", "Shows/D", "Shows/E")
		key := ino(b, "t2", "Shows/E")
		// Made before the folder goes, so that it is another inode.
		b.mkdir("t2", "Shows/D")
		gone(b, "t2", "Shows/E")
		b.exec("UPDATE entries SET file_key = ? WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)", ino(b, "t2", "Shows/D"))
		b.rename("t3", "Shows/D", "Shows/E")
		return key
	}
	eio := func(b *bench, id, name string) {
		b.fail[b.dirs[id]] = func(call, at string) error {
			if call == "stat" && at == name {
				return syscall.EIO
			}
			return nil
		}
	}
	rename := func(id int64, from, to, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Disk: "t2", Path: from, Path2: to, Folder: true, State: state,
			Holders: []string{"t2"}}
	}
	// Renamed on t2 and back there: t2 no longer holds the folder at the new name; the rename's key, t2's folder.
	back := func(b *bench) string {
		b.rename("t2", "Shows/D", "Shows/E")
		key := ino(b, "t2", "Shows/E")
		b.rename("t2", "Shows/E", "Shows/D")
		return key
	}
	for _, tc := range []struct {
		name    string
		holders []string
		setup   func(b *bench) (string, []catalog.ViewOp) // the rename's key, and the operations of the view after it
		// keys gives the holders' keys, the rename then journaled at the end of time, so that no folder is born after it.
		keys func(b *bench) map[string]string
		want bool
	}{
		// Flaw 96, the maintainer's remedy of 2026-12-15, "keyed-new": a folder at the new name on a holder the rename
		// keyed, not the one it keyed there, holds nothing of it; nor one on a holder it keyed nothing on while that
		// holder holds at the old name the folder its entry records there.
		{"renamed back on t2, t3 unkeyed, its folder at the old name and a user's at the new", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				b.mkdir("t3", "Shows/E")
				return key, nil
			}, nil, true},
		{"renamed back on t2, t3 unkeyed, holding the folder at the new name", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				b.rename("t3", "Shows/D", "Shows/E")
				return key, nil
			}, func(*bench) map[string]string { return map[string]string{} }, false},
		{"renamed back on t2, t3 unkeyed, another folder at the old name, the folder at the new", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				b.rename("t3", "Shows/D", "Shows/E")
				b.mkdir("t3", "Shows/D")
				return key, nil
			}, nil, false},
		// t3's walk found its copy gone from the old name, moved: what the catalog places there, or may.
		{"renamed back on t2, t3 keyed, the folder it keyed at the new name", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				b.rename("t3", "Shows/D", "Shows/E")
				b.exec("UPDATE copies SET gone_ns = 1, gone_kind = 'moved' WHERE disk_id = 't3'")
				return key, nil
			}, func(b *bench) map[string]string { return map[string]string{"t3": ino(b, "t3", "Shows/E")} }, false},
		// "empty-new" (conformance/models/README.md, flaw 103): t3's copy followed the undoing one by one, into a folder
		// at the old name, and left the folder the rename keyed at the new name, which holds nothing the catalog places
		// there; not while a copy of t3 has a clock running as moved, which may sit there.
		{"renamed back on t2, t3 keyed, the folder it keyed at the new name, which t3's copy left", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				b.rename("t3", "Shows/D", "Shows/E")
				b.mkdir("t3", "Shows/D")
				b.rename("t3", "Shows/E/e1.mkv", "Shows/D/e1.mkv")
				return key, nil
			}, func(b *bench) map[string]string { return map[string]string{"t3": ino(b, "t3", "Shows/E")} }, true},
		{"renamed back on t2, t3 keyed, the folder it keyed at the new name, which t3's copy left, its clock running", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				b.rename("t3", "Shows/D", "Shows/E")
				b.mkdir("t3", "Shows/D")
				b.rename("t3", "Shows/E/e1.mkv", "Shows/D/e1.mkv")
				b.exec("UPDATE copies SET gone_ns = 1, gone_kind = 'moved' WHERE disk_id = 't3'")
				return key, nil
			}, func(b *bench) map[string]string { return map[string]string{"t3": ino(b, "t3", "Shows/E")} }, false},
		{"renamed back on t2, t3 keyed, its folder at the old name and a user's at the new", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				b.mkdir("t3", "Shows/E")
				return key, nil
			}, func(b *bench) map[string]string { return map[string]string{"t3": ino(b, "t3", "Shows/D")} }, true},
		{"renamed back on t2, t3 keyed, its folder gone, a user's at the new name", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				b.mkdir("t3", "Shows/E")
				return key, nil
			}, func(b *bench) map[string]string {
				keys := map[string]string{"t3": ino(b, "t3", "Shows/D")}
				gone(b, "t3", "Shows/D")
				return keys
			}, true},
		{"t2's folder at the old name another, t1 no holder", []string{"t2", "t3"}, func(b *bench) (string, []catalog.ViewOp) {
			return another(b), nil
		}, nil, true},
		{"t2's folder at the old name another, t1 holding a folder there its catalog does not record", []string{"t1", "t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				b.exec("UPDATE entries SET file_key = '1' WHERE disk_id = 't1' AND lpath = CAST('Shows/D' AS BLOB)")
				return another(b), nil
			}, nil, true},
		{"t2's folder at the old name another, t1 holding one the view made there since", []string{"t1", "t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				return another(b), []catalog.ViewOp{{ID: 2, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true,
					State: catalog.OpDone}}
			}, nil, true},
		{"a file at the old name on t2, the catalog's", []string{"t2", "t3"}, func(b *bench) (string, []catalog.ViewOp) {
			b.rename("t2", "Shows/D", "Shows/E")
			key := ino(b, "t2", "Shows/E")
			b.write("t2", "Shows/D", "a file")
			gone(b, "t2", "Shows/E")
			b.exec("UPDATE entries SET file_key = ? WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)", ino(b, "t2", "Shows/D"))
			b.rename("t3", "Shows/D", "Shows/E")
			return key, nil
		}, nil, false},
		{"renamed back on t2, its copy below the old name in the catalog, no key", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				b.rename("t2", "Shows/D", "Shows/E")
				b.rename("t2", "Shows/E", "Shows/D")
				b.rename("t3", "Shows/D", "Shows/E")
				return "", nil
			}, nil, false},
		{"renamed back by the view, then on to Shows/F", []string{"t2"}, func(b *bench) (string, []catalog.ViewOp) {
			b.rename("t2", "Shows/D", "Shows/F")
			return ino(b, "t2", "Shows/F"), []catalog.ViewOp{rename(2, "Shows/E", "Shows/D", catalog.OpDone),
				rename(3, "Shows/D", "Shows/F", catalog.OpDone)}
		}, nil, false},
		// A file at a place of the trail holds nothing of the folder, on a holder the rename keyed nothing on too.
		{"renamed back on t2, t3 unkeyed, its folder gone, a file at the new name", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				key := back(b)
				gone(b, "t3", "Shows/D")
				b.write("t3", "Shows/E", "a file")
				return key, nil
			}, func(*bench) map[string]string { return map[string]string{} }, true},
		// Nor does a file at the old name undo the rename, even one the catalog's entry records there with no creation time.
		{"a file at the old name on t2, the catalog's with no creation time", []string{"t2", "t3"},
			func(b *bench) (string, []catalog.ViewOp) {
				b.rename("t2", "Shows/D", "Shows/E")
				key := ino(b, "t2", "Shows/E")
				b.write("t2", "Shows/D", "a file")
				gone(b, "t2", "Shows/E")
				b.exec("UPDATE entries SET file_key = ?, btime_ns = NULL WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)", ino(b, "t2", "Shows/D"))
				b.rename("t3", "Shows/D", "Shows/E")
				return key, nil
			}, nil, false},
		{"held at the new name, a later name unreadable", []string{"t2"}, func(b *bench) (string, []catalog.ViewOp) {
			b.rename("t2", "Shows/D", "Shows/E")
			eio(b, "t2", "F")
			return ino(b, "t2", "Shows/E"), []catalog.ViewOp{rename(2, "Shows/E", "Shows/F", catalog.OpPlanned)}
		}, nil, false},
		{"held at the new name on t2, t3's unreadable", []string{"t2", "t3"}, func(b *bench) (string, []catalog.ViewOp) {
			b.rename("t2", "Shows/D", "Shows/E")
			b.rename("t3", "Shows/D", "Shows/E")
			eio(b, "t3", "E")
			return ino(b, "t2", "Shows/E"), nil
		}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
			}
			b.scan(true)
			key, later := tc.setup(b)
			v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t2", Path: "Shows/D", Path2: "Shows/E", Folder: true,
				FileKey: key, State: catalog.OpDone, Holders: tc.holders}
			if tc.keys != nil {
				v.HolderKeys, v.AtNS = tc.keys(b), math.MaxInt64
			}
			p := unitPass(t, b, nil)
			p.made = map[int64]map[string]bool{}
			p.viewNow = append([]catalog.ViewOp{v}, later...)
			got, err := p.folderUndone(t.Context(), &p.viewNow[0])
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("undone: %v, want %v", got, tc.want)
			}
		})
	}
}
