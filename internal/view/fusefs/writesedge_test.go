package fusefs

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hanwen/go-fuse/v2/fuse"
)

// asUser is a request's context with an account other than root's, whose thread /proc names root: the view checks it
// as that account alone, with no capability (specs.md §21.2).
func asUser(t *testing.T, uid uint32) context.Context {
	return fuse.NewContext(t.Context(), &fuse.Caller{Owner: fuse.Owner{Uid: uid, Gid: uid}, Pid: uint32(os.Getpid())})
}

// onDisk gives the path of a name of the view on the disk that holds it.
func (b *bench) onDisk(p string) string {
	b.t.Helper()
	for _, id := range []string{"t1", "t2"} {
		at := filepath.Join(b.mount[id], "media", p)
		if _, err := os.Lstat(at); err == nil {
			return at
		}
	}
	b.t.Fatalf("%s is on no disk", p)
	return ""
}

// chmodCopies changes the mode of the file's copies on their disks, so that what the disks hold differs from what the
// view presents, and the view checks the caller again.
func (b *bench) chmodCopies(mode os.FileMode) {
	b.t.Helper()
	for _, id := range []string{"t1", "t2"} {
		must(b.t, os.Chmod(filepath.Join(b.mount[id], "media", "Films", "a.mkv"), mode))
	}
}

// A file or a folder made through the view takes the permissions asked, whatever else the kernel's mode holds.
func TestAFileOrAFolderMadeTakesThePermissionsAsked(t *testing.T) {
	b := newBench(t, true)
	films := b.node("Films")
	var entry fuse.EntryOut
	_, fh, _, errno := films.Create(as(t), "m.mkv", 0, syscall.S_IFREG|0o640, &entry)
	if errno != 0 {
		t.Fatalf("create: %v", errno)
	}
	_ = fh.(*wfile).Release(as(t))
	if entry.Mode&0o7777 != 0o640 {
		t.Errorf("the file made presents %o", entry.Mode&0o7777)
	}
	if info, err := os.Stat(b.onDisk("Films/m.mkv")); err != nil || info.Mode()&(os.ModePerm|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0o640 {
		t.Errorf("the file made holds %v on its disk, %v", info.Mode(), err)
	}
	if _, errno := films.Mkdir(as(t), "D", syscall.S_IFDIR|0o750, &entry); errno != 0 {
		t.Fatalf("mkdir: %v", errno)
	}
	if entry.Mode&0o7777 != 0o750 {
		t.Errorf("the folder made presents %o", entry.Mode&0o7777)
	}
}

// A symbolic link made where a name is answers EEXIST, and gives no node.
func TestASymbolicLinkWhereANameIsAnswersEEXIST(t *testing.T) {
	b := newBench(t, true)
	var entry fuse.EntryOut
	if inode, errno := b.node("Films").Symlink(as(t), "b.mkv", "a.mkv", &entry); errno != syscall.EEXIST || inode != nil {
		t.Errorf("a link where a file is: %v, %v", inode, errno)
	}
}

// A rename replaces what is at the new name, but when RENAME_NOREPLACE asks it not to.
func TestARenameReplacesButWhenAskedNotTo(t *testing.T) {
	b := newBench(t, true)
	films := b.node("Films")
	for name, text := range map[string]string{"x.mkv": "x film", "y.mkv": "y film"} {
		var entry fuse.EntryOut
		_, fh, _, errno := films.Create(as(t), name, 0, 0o644, &entry)
		if errno != 0 {
			t.Fatalf("create %s: %v", name, errno)
		}
		f := fh.(*wfile)
		if _, errno := f.Write(as(t), []byte(text), 0); errno != 0 {
			t.Fatal(errno)
		}
		_ = f.Release(as(t))
	}
	if errno := films.Rename(as(t), "x.mkv", films, "y.mkv", renameNoReplace); errno != syscall.EEXIST {
		t.Errorf("a rename asked not to replace: %v", errno)
	}
	if errno := films.Rename(as(t), "x.mkv", films, "y.mkv", 0); errno != 0 {
		t.Fatalf("a rename that replaces: %v", errno)
	}
	if got, status := b.read("Films/y.mkv"); !status.Ok() || got != "x film" {
		t.Errorf("Films/y.mkv reads %q, %v", got, status)
	}
}

// An extended attribute read into room just its size, a list into room just its size, and one removed then gone.
func TestAnExtendedAttributeInRoomJustItsSizeAndRemoved(t *testing.T) {
	b := newBench(t, true)
	a := b.node("Films/a.mkv")
	errno := a.Setxattr(as(t), "user.comment", []byte("a note"), 0)
	if errno == syscall.ENOTSUP {
		t.Skip("the filesystem of the test keeps no user. attribute")
	}
	if errno != 0 {
		t.Fatalf("setxattr: %v", errno)
	}
	value := make([]byte, len("a note"))
	if n, errno := a.Getxattr(as(t), "user.comment", value); errno != 0 || string(value[:n]) != "a note" {
		t.Errorf("getxattr in room just its size: %q, %v", value[:n], errno)
	}
	list := make([]byte, len("user.comment\x00"))
	if n, errno := a.Listxattr(as(t), list); errno != 0 || string(list[:n]) != "user.comment\x00" {
		t.Errorf("listxattr in room just its size: %q, %v", list[:n], errno)
	}
	if errno := a.Removexattr(as(t), "user.comment"); errno != 0 {
		t.Fatalf("removexattr: %v", errno)
	}
	if _, errno := a.Getxattr(as(t), "user.comment", value); errno != syscall.ENODATA {
		t.Errorf("an attribute removed, read: %v", errno)
	}
}

// Times given ask for the owner; the time now, as touch gives it, for write access alone. A caller that may write a
// file 0666 of root on its disk, presented 0644, may set its times to now and not to a time it gives (specs.md §21.2).
func TestTimesGivenAskForTheOwnerAndTheTimeNowForWriteAccess(t *testing.T) {
	for _, tc := range []struct {
		name  string
		valid uint32
		want  syscall.Errno
	}{
		{"atime given", fuse.FATTR_ATIME, syscall.EPERM},
		{"mtime given", fuse.FATTR_MTIME, syscall.EPERM},
		{"atime now", fuse.FATTR_ATIME | fuse.FATTR_ATIME_NOW, 0},
		{"mtime now", fuse.FATTR_MTIME | fuse.FATTR_MTIME_NOW, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, true)
			a := b.node("Films/a.mkv")
			b.chmodCopies(0o666)
			in := &fuse.SetAttrIn{}
			in.Valid = tc.valid
			in.Atime, in.Mtime = 1500000000, 1500000000
			var attr fuse.AttrOut
			if errno := a.Setattr(asUser(t, 1000), nil, in, &attr); errno != tc.want {
				t.Errorf("setattr: %v, want %v", errno, tc.want)
			}
		})
	}
}

// A truncation asks for write access, but through a file open for writing, as ftruncate, which needs nothing more: a
// caller that may not write a file 0640 of root on its disk, presented 0644, truncates it only through such a file.
func TestATruncationAsksForWriteAccessButThroughAFileOpen(t *testing.T) {
	for _, tc := range []struct {
		name string
		open bool
		want syscall.Errno
	}{
		{"by its path", false, syscall.EACCES},
		{"through a file open", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, true)
			a := b.node("Films/a.mkv")
			var fh any
			if tc.open {
				opened, _, errno := a.Open(as(t), syscall.O_WRONLY)
				if errno != 0 {
					t.Fatal(errno)
				}
				defer func() { _ = opened.(*wfile).Release(as(t)) }()
				fh = opened
			}
			b.chmodCopies(0o640)
			in := &fuse.SetAttrIn{}
			in.Valid = fuse.FATTR_SIZE
			in.Size = 3
			var attr fuse.AttrOut
			if errno := a.Setattr(asUser(t, 1000), fh, in, &attr); errno != tc.want {
				t.Errorf("setattr: %v, want %v", errno, tc.want)
			}
		})
	}
}

// A file opened to write without O_TRUNC keeps the bytes not written over.
func TestAFileOpenedToWriteWithoutTruncKeepsItsBytes(t *testing.T) {
	b := newBench(t, true)
	before, status := b.read("Films/a.mkv")
	if !status.Ok() {
		t.Fatal(status)
	}
	fh, _, errno := b.node("Films/a.mkv").Open(as(t), syscall.O_WRONLY)
	if errno != 0 {
		t.Fatalf("open to write: %v", errno)
	}
	f := fh.(*wfile)
	if _, errno := f.Write(as(t), []byte("X"), 0); errno != 0 {
		t.Fatal(errno)
	}
	_ = f.Release(as(t))
	if got, _ := b.read("Films/a.mkv"); got != "X"+before[1:] {
		t.Errorf("Films/a.mkv reads %q, want %q", got, "X"+before[1:])
	}
}

// A file open to write closes cleanly, with nothing in the log; read or written once closed, it answers an error; and
// open, it gives its modification time as its disk holds it, to the nanosecond.
func TestAFileOpenToWriteAsItIsOnItsDisk(t *testing.T) {
	b := newBench(t, true)
	var entry fuse.EntryOut
	_, fh, _, errno := b.node("Films").Create(as(t), "n.mkv", 0, 0o644, &entry)
	if errno != 0 {
		t.Fatalf("create: %v", errno)
	}
	f := fh.(*wfile)
	if _, errno := f.Write(as(t), []byte("new"), 0); errno != 0 {
		t.Fatal(errno)
	}
	at := time.Unix(1500000000, 123456789)
	must(t, os.Chtimes(b.onDisk("Films/n.mkv"), at, at))
	var attr fuse.AttrOut
	if errno := f.Getattr(as(t), &attr); errno != 0 || attr.Mtime != 1500000000 || attr.Mtimensec != 123456789 {
		t.Errorf("an open file's modification time: %d.%09d, %v", attr.Mtime, attr.Mtimensec, errno)
	}
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(old)
	if errno := f.Release(as(t)); errno != 0 || strings.Contains(logged.String(), "did not close cleanly") {
		t.Errorf("release: %v, logged %s", errno, logged.String())
	}
	if _, errno := f.Read(as(t), make([]byte, 8), 0); errno == 0 {
		t.Error("a read once closed answered no error")
	}
	if _, errno := f.Write(as(t), []byte("more"), 3); errno == 0 {
		t.Error("a write once closed answered no error")
	}
}

// A file's owner and group set through the view are what the copy it presents, t2's, holds after on its disk, and what
// the view presents; a pass takes them to the other copies (Setattr; specs.md §21.2).
func TestTheOwnerAndGroupOfAFileAreSetThroughTheView(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("chown needs root")
	}
	b := newBench(t, true)
	a := b.node("Films/a.mkv")
	for _, tc := range []struct {
		name     string
		valid    uint32
		uid, gid uint32
	}{
		{"the owner", fuse.FATTR_UID, 1000, 0},
		{"the group", fuse.FATTR_GID, 1000, 100},
	} {
		in := &fuse.SetAttrIn{}
		in.Valid = tc.valid
		in.Uid, in.Gid = 1000, 100
		var attr fuse.AttrOut
		if errno := a.Setattr(as(t), nil, in, &attr); errno != 0 {
			t.Fatalf("%s: setattr: %v", tc.name, errno)
		}
		info, err := os.Lstat(filepath.Join(b.mount["t2"], "media", "Films", "a.mkv"))
		if err != nil {
			t.Fatal(err)
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != tc.uid || st.Gid != tc.gid || attr.Uid != tc.uid || attr.Gid != tc.gid {
			t.Errorf("%s: the disk holds %d:%d, the view presents %d:%d, want %d:%d", tc.name, st.Uid, st.Gid, attr.Uid, attr.Gid, tc.uid, tc.gid)
		}
	}
}

// A hard link made through the view at a name that holds something answers what the disk answered, EEXIST, and leaves
// that name as it was (Link; specs.md §21.2).
func TestAHardLinkAtANameTakenAnswersEEXIST(t *testing.T) {
	b := newBench(t, true)
	films := b.node("Films")
	var entry fuse.EntryOut
	if _, _, _, errno := films.Create(as(t), "b.mkv", 0, syscall.S_IFREG|0o644, &entry); errno != 0 {
		t.Fatalf("create: %v", errno)
	}
	if _, errno := films.Link(as(t), b.node("Films/a.mkv"), "b.mkv", &entry); errno != syscall.EEXIST {
		t.Errorf("a link at a name taken: %v, want EEXIST", errno)
	}
}
