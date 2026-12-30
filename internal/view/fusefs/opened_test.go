package fusefs

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hanwen/go-fuse/v2/fuse"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/view/writer"
)

func (b *bench) ok(status fuse.Status) {
	b.t.Helper()
	if !status.Ok() {
		b.t.Fatal(status)
	}
}

func (b *bench) onlyOnT2() {
	b.t.Helper()
	b.exec(`DELETE FROM copies WHERE disk_id = 't1'`)
	must(b.t, os.Remove(filepath.Join(b.mount["t1"], "media", "Films", "a.mkv")))
	var st syscall.Stat_t
	must(b.t, syscall.Stat(filepath.Join(b.mount["t2"], "media", "Films", "a.mkv"), &st))
	b.exec(fmt.Sprintf(`UPDATE copies SET file_key = '%d'`, st.Ino))
}

func (b *bench) films() uint64 {
	b.t.Helper()
	id, status := b.lookup(fuse.FUSE_ROOT_ID, "Films")
	b.ok(status)
	return id
}

func (b *bench) opens(id uint64, flags uint32) uint64 {
	b.t.Helper()
	var out fuse.OpenOut
	b.ok(b.raw.Open(nil, &fuse.OpenIn{InHeader: header(id), Flags: flags}, &out))
	return out.Fh
}

func (b *bench) closes(id, fh uint64) {
	b.raw.Release(nil, &fuse.ReleaseIn{InHeader: header(id), Fh: fh})
}

func (b *bench) puts(folder uint64, name, text string) {
	b.t.Helper()
	var out fuse.CreateOut
	b.ok(b.raw.Create(nil, &fuse.CreateIn{InHeader: header(folder), Flags: syscall.O_RDWR, Mode: 0o644}, name, &out))
	_, status := b.raw.Write(nil, &fuse.WriteIn{InHeader: header(out.NodeId), Fh: out.Fh}, []byte(text))
	b.ok(status)
	b.closes(out.NodeId, out.Fh)
}

func (b *bench) renames(folder uint64, from, to string) {
	b.t.Helper()
	b.ok(b.raw.Rename(nil, &fuse.RenameIn{InHeader: header(folder), Newdir: folder}, from, to))
}

func (b *bench) deletes(folder uint64, name string) {
	b.t.Helper()
	h := header(folder)
	b.ok(b.raw.Unlink(nil, &h, name))
}

func (b *bench) statOpen(id, fh uint64) (fuse.AttrOut, fuse.Status) {
	b.t.Helper()
	var out fuse.AttrOut
	in := fuse.GetAttrIn{InHeader: header(id), Flags_: fuse.FUSE_GETATTR_FH, Fh_: fh}
	status := b.raw.GetAttr(nil, &in, &out)
	return out, status
}

func (b *bench) sets(id uint64, set func(*fuse.SetAttrIn)) (fuse.AttrOut, fuse.Status) {
	b.t.Helper()
	var out fuse.AttrOut
	in := &fuse.SetAttrIn{}
	in.InHeader = header(id)
	set(in)
	status := b.raw.SetAttr(nil, in, &out)
	return out, status
}

func (b *bench) holds(name string) string {
	b.t.Helper()
	for _, id := range []string{"t1", "t2"} {
		if text, err := os.ReadFile(filepath.Join(b.mount[id], "media", "Films", name)); err == nil {
			return string(text)
		}
	}
	return ""
}

func TestAFileOpenThroughTheViewAnswersForItself(t *testing.T) {
	const text = "a longer text, of another file"
	for name, act := range map[string]func(b *bench, films uint64){
		"replaced": func(b *bench, films uint64) {
			b.puts(films, "a.tmp", text)
			b.renames(films, "a.tmp", "a.mkv")
		},
		"deleted, its name taken by a rename": func(b *bench, films uint64) {
			b.deletes(films, "a.mkv")
			b.puts(films, "a.tmp", text)
			b.renames(films, "a.tmp", "a.mkv")
		},
		"deleted, its name taken by a new file": func(b *bench, films uint64) {
			b.deletes(films, "a.mkv")
			b.puts(films, "a.mkv", text)
		},
		"renamed, its name taken, both looked up": func(b *bench, films uint64) {
			b.renames(films, "a.mkv", "b.mkv")
			b.puts(films, "a.tmp", text)
			b.renames(films, "a.tmp", "a.mkv")
			_, status := b.lookup(films, "b.mkv")
			b.ok(status)
		},
	} {
		t.Run(name, func(t *testing.T) {
			renamed := name == "renamed, its name taken, both looked up"
			b := newBench(t, true)
			b.onlyOnT2()
			films := b.films()
			id, status := b.lookup(films, "a.mkv")
			b.ok(status)
			fh := b.opens(id, syscall.O_RDWR)
			act(b, films)

			now, status := b.entry(films, "a.mkv")
			if !status.Ok() || now.NodeId == id || now.Ino != b.numbers.Path("Films/a.mkv") || now.Size != uint64(len(text)) {
				t.Errorf("the file at the name now: %v, node %d, the open one's %d, number %d, %d bytes", status, now.NodeId, id, now.Ino, now.Size)
			}
			if got, status := b.statOpen(id, fh); !status.Ok() || got.Size != 7 {
				t.Errorf("fstat: %v, %d bytes, want 7", status, got.Size)
			}
			if got, status := b.stat(id); !status.Ok() || got.Size != 7 {
				t.Errorf("a stat of its node: %v, %d bytes, want 7", status, got.Size)
			}
			got, status := b.sets(id, func(in *fuse.SetAttrIn) {
				in.Valid, in.Size, in.Fh = fuse.FATTR_SIZE|fuse.FATTR_FH, 3, fh
			})
			if !status.Ok() || got.Size != 3 {
				t.Errorf("ftruncate: %v, %d bytes, want 3", status, got.Size)
			}
			got, status = b.sets(id, func(in *fuse.SetAttrIn) { in.Valid, in.Mode = fuse.FATTR_MODE, 0o600 })
			if !status.Ok() || got.Mode&0o7777 != 0o600 {
				t.Errorf("fchmod: %v, mode %o, want 600", status, got.Mode&0o7777)
			}
			if held := b.holds("a.mkv"); held != text {
				t.Errorf("the file that took the name holds %q, want %q", held, text)
			}
			if now, status := b.entry(films, "a.mkv"); !status.Ok() || now.Mode&0o7777 != 0o644 {
				t.Errorf("the file that took the name: %v, mode %o, want 644", status, now.Mode&0o7777)
			}

			b.closes(id, fh)
			if renamed {
				if held := b.holds("b.mkv"); held != "fro" {
					t.Errorf("the open file holds %q at its new name, want what was left of it", held)
				}
				return
			}
			if _, status := b.stat(id); status != fuse.ENOENT {
				t.Errorf("a stat of its node once closed: %v, want ENOENT", status)
			}
			if _, status := b.sets(id, func(in *fuse.SetAttrIn) { in.Valid, in.Mode = fuse.FATTR_MODE, 0o600 }); status != fuse.ENOENT {
				t.Errorf("a chmod of its node once closed: %v, want ENOENT", status)
			}
		})
	}
}

func TestAChangeAskedOfANodeWhosePathPresentsAnotherFileIsAskedAgain(t *testing.T) {
	b := newBench(t, true)
	b.onlyOnT2()
	films := b.films()
	id, status := b.lookup(films, "a.mkv")
	b.ok(status)
	fh := b.opens(id, syscall.O_RDWR)
	mode := func(in *fuse.SetAttrIn) { in.Valid, in.Mode = fuse.FATTR_MODE, 0o600 }
	h := header(id)
	attr := &fuse.SetXAttrIn{InHeader: h, Size: 1}
	b.renames(films, "a.mkv", "b.mkv")
	_, status = b.lookup(films, "b.mkv")
	b.ok(status)
	if _, status := b.sets(id, mode); !status.Ok() {
		t.Errorf("fchmod of a file renamed: %v", status)
	}
	b.puts(films, "b.tmp", "another file")
	b.renames(films, "b.tmp", "b.mkv")
	if _, status := b.sets(id, mode); status != fuse.Status(syscall.ESTALE) {
		t.Errorf("fchmod once another file has its name: %v, want ESTALE", status)
	}
	if status := b.raw.SetXAttr(nil, attr, "user.a", []byte("1")); status != fuse.Status(syscall.ESTALE) {
		t.Errorf("fsetxattr: %v, want ESTALE", status)
	}
	if status := b.raw.RemoveXAttr(nil, &h, "user.a"); status != fuse.Status(syscall.ESTALE) {
		t.Errorf("fremovexattr: %v, want ESTALE", status)
	}
	got, status := b.sets(id, func(in *fuse.SetAttrIn) { in.Valid, in.Size, in.Fh = fuse.FATTR_SIZE|fuse.FATTR_FH, 3, fh })
	if !status.Ok() || got.Size != 3 {
		t.Errorf("ftruncate: %v, %d bytes, want 3", status, got.Size)
	}
	if now, status := b.entry(films, "b.mkv"); !status.Ok() || now.Size != 12 || now.Mode&0o7777 != 0o644 {
		t.Errorf("the file that took its name: %v, %d bytes, mode %o", status, now.Size, now.Mode&0o7777)
	}
	b.closes(id, fh)
}

func TestAFileOpenToReadIsReadToItsOwnEnd(t *testing.T) {
	b := newBench(t, false)
	films := b.films()
	id, status := b.lookup(films, "a.mkv")
	b.ok(status)
	fh := b.opens(id, syscall.O_RDONLY)
	size := func(want uint64) {
		t.Helper()
		if got, status := b.statOpen(id, fh); !status.Ok() || got.Size != want {
			t.Errorf("fstat: %v, %d bytes, want %d", status, got.Size, want)
		}
	}
	size(7)
	b.exec(`UPDATE copies SET size = 99, file_key = '1'`)
	b.exec(`UPDATE files SET size = 99`)
	size(7)
	if now, status := b.entry(films, "a.mkv"); !status.Ok() || now.Size != 99 || now.NodeId == id {
		t.Errorf("the path: %v, %d bytes, node %d, the open one's %d", status, now.Size, now.NodeId, id)
	}
	b.exec(`DELETE FROM copies`)
	b.exec(`DELETE FROM files`)
	size(7)
	b.closes(id, fh)
	if _, status := b.stat(id); status != fuse.ENOENT {
		t.Errorf("a stat of its node once closed: %v, want ENOENT", status)
	}
}

func TestAFileOpenToReadAloneTakesNoChangeOnceItsNameIsGone(t *testing.T) {
	b := newBench(t, true)
	films := b.films()
	id, status := b.lookup(films, "a.mkv")
	b.ok(status)
	fh := b.opens(id, syscall.O_RDONLY)
	b.deletes(films, "a.mkv")
	if _, status := b.sets(id, func(in *fuse.SetAttrIn) { in.Valid, in.Mode = fuse.FATTR_MODE, 0o600 }); status != fuse.ENOENT {
		t.Errorf("fchmod: %v, want ENOENT", status)
	}
	b.closes(id, fh)
}

func TestAFolderOrALinkMadeAgainHasANodeOfItsOwn(t *testing.T) {
	folder := func(b *bench, name string) uint64 {
		var out fuse.EntryOut
		b.ok(b.raw.Mkdir(nil, &fuse.MkdirIn{InHeader: header(fuse.FUSE_ROOT_ID), Mode: 0o755}, name, &out))
		return out.NodeId
	}
	link := func(b *bench, name string) uint64 {
		var out fuse.EntryOut
		h := header(fuse.FUSE_ROOT_ID)
		b.ok(b.raw.Symlink(nil, &h, "somewhere", name, &out))
		return out.NodeId
	}
	for name, twice := range map[string]func(b *bench) (uint64, uint64){
		"a folder renamed": func(b *bench) (uint64, uint64) {
			first := b.films()
			b.renames(fuse.FUSE_ROOT_ID, "Films", "Old")
			return first, folder(b, "Films")
		},
		"a folder removed": func(b *bench) (uint64, uint64) {
			first := folder(b, "New")
			h := header(fuse.FUSE_ROOT_ID)
			b.ok(b.raw.Rmdir(nil, &h, "New"))
			return first, folder(b, "New")
		},
		"a link renamed": func(b *bench) (uint64, uint64) {
			first := link(b, "l")
			b.renames(fuse.FUSE_ROOT_ID, "l", "m")
			return first, link(b, "l")
		},
		"a link renamed over another": func(b *bench) (uint64, uint64) {
			first := link(b, "l")
			link(b, "m")
			b.renames(fuse.FUSE_ROOT_ID, "m", "l")
			second, status := b.lookup(fuse.FUSE_ROOT_ID, "l")
			b.ok(status)
			return first, second
		},
		"a link deleted": func(b *bench) (uint64, uint64) {
			first := link(b, "l")
			b.deletes(fuse.FUSE_ROOT_ID, "l")
			return first, link(b, "l")
		},
		"a link deleted, then another renamed there": func(b *bench) (uint64, uint64) {
			first := link(b, "l")
			link(b, "m")
			b.deletes(fuse.FUSE_ROOT_ID, "l")
			b.renames(fuse.FUSE_ROOT_ID, "m", "l")
			second, status := b.lookup(fuse.FUSE_ROOT_ID, "l")
			b.ok(status)
			return first, second
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, true)
			first, second := twice(b)
			if first == second {
				t.Errorf("both have the node %d", first)
			}
		})
	}
}

func TestAFolderRemovedLeavesItsNameBehindAndAFileDoesNot(t *testing.T) {
	b := newBench(t, true)
	films := b.films()
	b.puts(films, "n.mkv", "a film")
	b.deletes(films, "n.mkv")
	if got := b.root.names.since("Films/n.mkv"); got != 0 {
		t.Errorf("the name of a file counts: %d", got)
	}
	var out fuse.EntryOut
	b.ok(b.raw.Mkdir(nil, &fuse.MkdirIn{InHeader: header(fuse.FUSE_ROOT_ID), Mode: 0o755}, "New", &out))
	h := header(fuse.FUSE_ROOT_ID)
	b.ok(b.raw.Rmdir(nil, &h, "New"))
	if got := b.root.names.since("New"); got != 1 {
		t.Errorf("the name of a folder removed: %d, want 1", got)
	}
}

func TestNamesLeftCountForWhatIsBelowThem(t *testing.T) {
	var l leftNames
	if got := l.since("A/B/c"); got != 0 {
		t.Errorf("before anything: %d", got)
	}
	l.left("A/B")
	l.left("D")
	for p, want := range map[string]uint64{"A": 0, "A/B": 1, "A/B/c": 1, "A/B/c/d": 1, "A/Bc": 0, "D": 2, "D/e": 2, "": 0} {
		if got := l.since(p); got != want {
			t.Errorf("%q: %d, want %d", p, got, want)
		}
	}
	l.left("A")
	if got := l.since("A/B/c"); got != 3 {
		t.Errorf("below two names left: %d, want 3", got)
	}
}

type unknown struct {
	fsx.WritableFile
}

func (unknown) Info() (fsx.Stat, error) { return fsx.Stat{}, syscall.EIO }

type known struct {
	fsx.WritableFile
}

func (known) Info() (fsx.Stat, error) { return fsx.Stat{Kind: fsx.KindFile, Ino: 7}, nil }

func TestACopyOpenToWriteIsHeld(t *testing.T) {
	opened := func(f fsx.WritableFile) *writers {
		w := &writers{}
		w.add(&wfile{f: &writer.File{WritableFile: f, Disk: "t1", Path: "Films/a.mkv"}})
		return w
	}
	for _, tc := range []struct {
		name string
		w    *writers
		key  string
		want bool
	}{
		{"open", opened(known{}), "7", true},
		{"another one open", opened(known{}), "8", false},
		{"one open that says nothing", opened(unknown{}), "7", false},
		{"none open", &writers{}, "7", false},
	} {
		if got := tc.w.anyHolds(&view.Node{Kind: view.NodeFile, Disk: "t1", FileKey: tc.key}); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAnOpenFileThatSaysNothingIsNeverTakenForItsPath(t *testing.T) {
	f := &wfile{f: &writer.File{WritableFile: unknown{}, Disk: "t1", Path: "Films/a.mkv"}}
	v := &view.Node{Kind: view.NodeFile, Disk: "t1", FileKey: "7"}
	n := &node{}
	if got := readsAnother(f, v); got != nil {
		t.Errorf("its attributes: %+v, want its path's", got)
	}
	if got := n.changesAnother(f, v); got != f {
		t.Errorf("a change through it goes to %v, want the open file", got)
	}
	if got := n.changesAnother(nil, v); got != nil {
		t.Errorf("a change by its path goes to %v", got)
	}
}

func TestTheCopyAnOpenFileHoldsIsKnownByItsDiskAndItsKey(t *testing.T) {
	own := &view.Node{Kind: view.NodeFile, Disk: "t1", FileKey: "7"}
	for _, tc := range []struct {
		name string
		at   view.Node
		want bool
	}{
		{"the same copy", view.Node{Kind: view.NodeFile, Disk: "t1", FileKey: "7"}, true},
		{"another inode", view.Node{Kind: view.NodeFile, Disk: "t1", FileKey: "8"}, false},
		{"another disk", view.Node{Kind: view.NodeFile, Disk: "t2", FileKey: "7"}, false},
		{"a key the catalog lacks", view.Node{Kind: view.NodeFile, Disk: "t1"}, true},
		{"a folder", view.Node{Kind: view.NodeDir, Disk: "t1"}, false},
	} {
		if got := sameCopy(own, &tc.at); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
