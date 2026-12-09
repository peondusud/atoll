package fsx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// ErrNotARegularFile says that a name no longer leads to a regular file.
var ErrNotARegularFile = errors.New("not a regular file")

// ErrNotALink says that a name no longer leads to a symbolic link.
var ErrNotALink = errors.New("not a symbolic link")

// ErrNotOpened says that SyncEntry could not open what a name leads to, and so synced nothing: why is in
// the error it wraps beside it.
var ErrNotOpened = errors.New("not opened")

// Kind says what a name is.
type Kind int8

// The kinds of file.
const (
	KindFile Kind = iota
	KindDir
	KindSymlink
	KindOther // a FIFO, a socket or a device
)

// Stat is what statx says about a name itself, a symlink included. Times are as the filesystem
// holds them, and nanoseconds count forward, also before the epoch (specs.md §9).
type Stat struct {
	Kind     Kind
	Dev      uint64 // the device of the filesystem that holds it
	Mode     uint32 // the permission bits
	Uid      uint32
	Gid      uint32
	Size     int64
	Ino      uint64
	Nlink    uint32
	MountID  uint64
	Mtime    Time
	Ctime    Time
	Birth    Time
	HasBirth bool // false when the filesystem or driver exposes none (specs.md §7)
}

// Time is a time as a filesystem gives it.
type Time struct {
	Sec  int64
	Nsec int64
}

// OmitTime, given to SetTimes, leaves that time as it is.
var OmitTime = Time{Nsec: unix.UTIME_OMIT}

// TimeOf gives a time in nanoseconds since the epoch as seconds and nanoseconds, the nanoseconds never negative.
func TimeOf(ns int64) Time {
	sec, nsec := ns/1_000_000_000, ns%1_000_000_000
	if nsec < 0 {
		sec, nsec = sec-1, nsec+1_000_000_000
	}
	return Time{Sec: sec, Nsec: nsec}
}

// Dir is a handle on a folder of a disk. Everything below it is reached through handles, never
// through a path from the top, so that a folder renamed during a walk, or a mount that changed,
// cannot lead elsewhere (invariant 3), and a deep tree has no path limit. No method follows a
// symlink.
type Dir interface {
	// Names gives every name in the folder, in no order.
	Names() ([]string, error)
	// Info is the Stat of the folder itself.
	Info() (Stat, error)
	Stat(name string) (Stat, error)
	OpenDir(name string) (Dir, error)
	OpenFile(name string) (File, error)
	ReadLink(name string) (string, error)
	// Mkdir makes a folder with a mode, less the umask, and fails on a name that exists.
	Mkdir(name string, mode uint32) error
	// Adopt gives a folder of this folder the mode and owner of another.
	Adopt(name string, like *Stat) error
	// Rename moves a name to another folder of the same filesystem, and never replaces anything:
	// renameat2 with RENAME_NOREPLACE.
	Rename(name string, to Dir, newName string) error
	// RenamePlain moves a name with a plain rename, which replaces an empty folder at the target: for a
	// folder on a driver that refuses the flag, as a folder has no link (specs.md §15.12).
	RenamePlain(name string, to Dir, newName string) error
	// Exchange swaps two names, of this folder and another of the same filesystem, in one step: renameat2
	// with RENAME_EXCHANGE, which ext4, XFS and btrfs give and the NTFS drivers refuse (specs.md §15.12).
	Exchange(name string, to Dir, newName string) error
	// Link gives a file a second name, in a folder of the same filesystem.
	Link(name string, to Dir, newName string) error
	// Unlink removes the name of a file, and Rmdir an empty folder.
	Unlink(name string) error
	Rmdir(name string) error
	// Sync makes what was done to the names of this folder durable.
	Sync() error
	// SyncFS writes out what the whole filesystem of this folder holds in memory, syncfs(2): what any process wrote
	// there and the kernel has not written yet, as the daemon asks before the UPS's battery runs out (specs.md §20).
	SyncFS() error
	// SyncEntry makes durable what the file or folder a name leads to records of itself, its own names
	// included: on NTFS each keeps them in its own record, which ntfs3 does not write when only the folder
	// is synced, so that a device failing then leaves neither name (measured). A name it cannot open gives
	// ErrNotOpened, and so does one that leads to neither a file nor a folder, which has nothing to sync.
	SyncEntry(name string) error
	// CreateFile makes a regular file with a mode, less the umask, and fails on a name that exists: a
	// copy in progress (specs.md §14.2). Nothing else on a pool disk is ever opened for writing.
	CreateFile(name string, mode uint32) (WritableFile, error)
	// OpenWritable opens a regular file for reading and writing, to resume a copy in progress.
	OpenWritable(name string) (WritableFile, error)
	// SetMtime sets the modification time of the folder itself, and SetMode its permission bits, as fchmod does.
	SetMtime(t Time) error
	SetMode(mode uint32) error
	// SetOwner sets the owner of the folder itself, as fchown does: a change Atoll's own view makes on a user's
	// behalf (specs.md §21.2).
	SetOwner(uid, gid uint32) error
	// Symlink makes a symbolic link with that target, and fails on a name that exists; Lchown gives a name the
	// owner, the symbolic link itself and not what it leads to. Only Atoll's own view makes one, on a user's behalf.
	// LchownIf gives one an owner through a handle on it, once is takes what that handle finds, and says whether it
	// did: never what the name leads to a moment later.
	Symlink(target, name string) error
	Lchown(name string, uid, gid uint32) error
	LchownIf(name string, uid, gid uint32, is func(*Stat) bool) (bool, error)
	// Xattrs gives the extended attributes of a name itself, a symbolic link's included, whose names begin with
	// namespace, with their values: none where its filesystem holds none. SetXattr sets one, with the flags of
	// setxattr(2), and RemoveXattr removes one, as lsetxattr and lremovexattr do: what Atoll's own view writes on a
	// user's behalf (specs.md §21.2).
	Xattrs(name, namespace string) (map[string][]byte, error)
	SetXattr(name, attr string, value []byte, flags int) error
	RemoveXattr(name, attr string) error
	Close() error
}

// NoData is what NextData gives past the last data of a file, or past its end.
const NoData int64 = 1<<63 - 1

// File is a regular file open for reading. Its times can be set, which writes nothing to its content.
type File interface {
	io.Reader
	// ReaderAt serves a resume, which reads the source from the first chunk it still needs.
	io.ReaderAt
	// NextData gives where the file's data goes on, at off or past it, as lseek with SEEK_DATA does: what lies between
	// off and it is a hole, which reads as zeros, and NoData past the last data. A filesystem that knows no hole holds
	// data everywhere: off itself. It moves the offset Read reads from. The copy pipeline keeps a source's holes so
	// (specs.md §14).
	NextData(off int64) (int64, error)
	Info() (Stat, error)
	// SetTimes sets the access and modification times, as futimens does, and SetMode the permission bits, as fchmod
	// does: a metadata change applied to a copy (specs.md §15.4). Sync is fsync of the file.
	SetTimes(atime, mtime Time) error
	SetMode(mode uint32) error
	// SetOwner sets the owner, as fchown does: a metadata change applied to a copy (specs.md §15.4).
	SetOwner(uid, gid uint32) error
	Sync() error
	// DropCache asks the kernel to forget the file's clean pages, so that the next read comes from the disk: the
	// scrub's second read of a chunk that did not match (specs.md §16).
	DropCache() error
	// Xattrs, SetXattr and RemoveXattr are the extended attributes of the file, as those of a folder's name are: the
	// user. attributes the copy pipeline reads from a source, and a pass gives a copy (specs.md §14, §21.2).
	Xattrs(namespace string) (map[string][]byte, error)
	SetXattr(attr string, value []byte, flags int) error
	RemoveXattr(attr string) error
	Close() error
}

// WritableFile is a copy in progress, open for reading and writing through its own handle, so that
// nothing done to it can reach another file by a name.
type WritableFile interface {
	io.Writer
	io.WriterAt
	io.ReaderAt
	Info() (Stat, error)
	Truncate(size int64) error
	// Sync is fsync of the file.
	Sync() error
	// SetTimes sets the access and modification times, as futimens does.
	SetTimes(atime, mtime Time) error
	// SetMode and SetOwner set the permission bits and the owner, as fchmod and fchown do.
	SetMode(mode uint32) error
	SetOwner(uid, gid uint32) error
	// DropCache asks the kernel to forget the file's pages, so that the next read comes from the disk,
	// as a verification needs (specs.md §14, step 5). Only clean pages go: sync first.
	DropCache() error
	// Xattrs, SetXattr and RemoveXattr are the extended attributes of the file: those a copy in progress takes from
	// its source (specs.md §14, step 4).
	Xattrs(namespace string) (map[string][]byte, error)
	SetXattr(attr string, value []byte, flags int) error
	RemoveXattr(attr string) error
	Close() error
}

type realDir struct {
	file *os.File
	// listing keeps two Names of one handle from reading the folder at once: each starts it from its start, and a
	// handle may be shared, as a disk's top is by copies at once.
	listing sync.Mutex
}

// OpenDir opens a folder given by a path whose last component is no symlink.
func OpenDir(path string) (Dir, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	return &realDir{file: os.NewFile(uintptr(fd), path)}, nil
}

func (d *realDir) fd() int {
	return int(d.file.Fd())
}

func (d *realDir) Names() ([]string, error) {
	d.listing.Lock()
	defer d.listing.Unlock()
	// From the start of the folder each time, never from where a listing before this one left the handle: a second
	// listing would give nothing. Seek also lets go of what the one before kept of the folder.
	if _, err := d.file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("list %q: %w", d.file.Name(), err)
	}
	names, err := d.file.Readdirnames(-1)
	if err != nil {
		return nil, fmt.Errorf("list %q: %w", d.file.Name(), err)
	}
	return names, nil
}

func (d *realDir) Info() (Stat, error) {
	return statxBirth(d.fd(), d.file.Name())
}

func (d *realDir) Stat(name string) (Stat, error) {
	st, err := statx(d.fd(), name, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil {
		return Stat{}, err
	}
	// ntfs-3g and lowntfs-3g expose none through statx, and hold it in an attribute (specs.md §7).
	if !st.HasBirth && st.Kind != KindSymlink {
		if err := d.readCreationXattr(name, &st); err != nil {
			return Stat{}, err
		}
	}
	return st, nil
}

// readCreationXattr goes through /proc, as a handle on a folder takes no name for this call, and
// so the path stays short however deep the folder is. A file with no such attribute has no
// creation time; any other error says nothing, and is the caller's to judge.
func (d *realDir) readCreationXattr(name string, st *Stat) error {
	path := "/proc/self/fd/" + strconv.Itoa(d.fd()) + "/" + name
	var raw [8]byte
	n, err := unix.Lgetxattr(path, "system.ntfs_crtime", raw[:])
	switch {
	case errors.Is(err, unix.ENODATA), errors.Is(err, unix.ENOTSUP):
		return nil
	case err != nil:
		return fmt.Errorf("creation time of %q: %w", name, err)
	case n != len(raw):
		return nil
	}
	st.Birth, st.HasBirth = FileTime(binary.LittleEndian.Uint64(raw[:])), true
	return nil
}

// statxBirth looks at what a handle leads to, as a look by its name does: where statx gives no creation time, as on
// ntfs-3g and lowntfs-3g, the attribute that holds it (specs.md §7). A handle and a name must give one creation time,
// or a copy's row taken from its part's handle would differ from every later look at its name (found on ntfs-3g by the
// CI's qemu job, 2026-11-19). It goes through /proc, following the descriptor's link to the file, as a handle opened
// with O_PATH takes no call on its attributes.
func statxBirth(fd int, name string) (Stat, error) {
	st, err := statx(fd, "", unix.AT_EMPTY_PATH)
	if err != nil || st.HasBirth || st.Kind == KindSymlink {
		return st, err
	}
	var raw [8]byte
	n, err := unix.Getxattr("/proc/self/fd/"+strconv.Itoa(fd), "system.ntfs_crtime", raw[:])
	switch {
	case errors.Is(err, unix.ENODATA), errors.Is(err, unix.ENOTSUP):
		return st, nil
	case err != nil:
		return Stat{}, fmt.Errorf("creation time of %q: %w", name, err)
	case n != len(raw):
		return st, nil
	}
	st.Birth, st.HasBirth = FileTime(binary.LittleEndian.Uint64(raw[:])), true
	return st, nil
}

// FileTime turns an NTFS FILETIME, 100 ns units since 1601-01-01 UTC, into a time since the Unix
// epoch (specs.md §7).
func FileTime(units uint64) Time {
	const (
		perSecond      = 10_000_000
		toUnixEpochSec = 11644473600
	)
	return Time{
		Sec:  int64(units/perSecond) - toUnixEpochSec,
		Nsec: int64(units%perSecond) * 100,
	}
}

func (d *realDir) OpenDir(name string) (Dir, error) {
	fd, err := unix.Openat(d.fd(), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", name, err)
	}
	return &realDir{file: os.NewFile(uintptr(fd), name)}, nil
}

// noOtherAt refuses a name of a folder that a look, which follows no link, finds to be a FIFO, a socket or a device
// node, before anything opens it: such an open runs the driver's, which may act on its own, and makes a terminal the
// controlling terminal of a process that has none, as the daemon (scrutineer's finding 12, 2026-12-09). A symbolic link
// or a folder is left to the open, which refuses it as before. What the name leads to by the time of the open is
// checked again on the handle, and the open is O_NONBLOCK and O_NOCTTY, so that a name made a FIFO or a terminal in
// between neither hangs it nor becomes the process's.
func (d *realDir) noOtherAt(name string) error {
	st, err := statx(d.fd(), name, unix.AT_SYMLINK_NOFOLLOW)
	switch {
	case err != nil:
		return err
	case st.Kind == KindOther:
		return ErrNotARegularFile
	}
	return nil
}

func (d *realDir) OpenFile(name string) (File, error) {
	if err := d.noOtherAt(name); err != nil {
		return nil, fmt.Errorf("open %q: %w", name, err)
	}
	fd, err := unix.Openat(d.fd(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", name, err)
	}
	f := &realFile{file: os.NewFile(uintptr(fd), name)}
	st, err := f.Info()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if st.Kind != KindFile {
		return nil, errors.Join(fmt.Errorf("open %q: %w", name, ErrNotARegularFile), f.Close())
	}
	return f, nil
}

func (d *realDir) ReadLink(name string) (string, error) {
	for size := 4096; ; size *= 2 {
		buf := make([]byte, size)
		n, err := unix.Readlinkat(d.fd(), name, buf)
		if errors.Is(err, unix.EINVAL) {
			// What readlink says of a name that is no symbolic link: it was one when it was looked at.
			return "", fmt.Errorf("read link %q: %w: %w", name, ErrNotALink, err)
		}
		if err != nil {
			return "", fmt.Errorf("read link %q: %w", name, err)
		}
		if n < size {
			return string(buf[:n]), nil
		}
	}
}

func (d *realDir) Mkdir(name string, mode uint32) error {
	if err := unix.Mkdirat(d.fd(), name, mode); err != nil {
		return fmt.Errorf("make folder %q: %w", name, err)
	}
	return nil
}

// ErrNotNew says that a name no longer holds the folder that was just made there.
var ErrNotNew = errors.New("not the folder just made")

// Adopt sets the owner, then the mode, on the folder itself, opened by its name without following a link. Whoever owns
// its parent can trade the new name for something else between the making and this call: a mode set by name would go
// to whatever a symbolic link names, with its setuid bits, and so give a user of the library any file of the machine;
// and a folder put there in its place would change owner. A folder just made holds nothing, so one that does is not
// it.
func (d *realDir) Adopt(name string, like *Stat) error {
	fd, err := unix.Openat(d.fd(), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("adopt %q: %w", name, err)
	}
	folder := os.NewFile(uintptr(fd), name)
	defer func() { _ = folder.Close() }()
	switch held, err := folder.Readdirnames(1); {
	case len(held) > 0:
		return fmt.Errorf("adopt %q: %w", name, ErrNotNew)
	case err != nil && !errors.Is(err, io.EOF):
		return fmt.Errorf("adopt %q: %w", name, err)
	}
	owner := unix.Fchown(fd, int(like.Uid), int(like.Gid))
	mode := unix.Fchmod(fd, like.Mode)
	if err := errors.Join(owner, mode); err != nil {
		return fmt.Errorf("adopt %q: %w", name, err)
	}
	return nil
}

func (d *realDir) Rename(name string, to Dir, newName string) error {
	target, err := realOf(to)
	if err != nil {
		return err
	}
	if err := unix.Renameat2(d.fd(), name, target.fd(), newName, unix.RENAME_NOREPLACE); err != nil {
		return fmt.Errorf("rename %q: %w", name, err)
	}
	return nil
}

func (d *realDir) RenamePlain(name string, to Dir, newName string) error {
	target, err := realOf(to)
	if err != nil {
		return err
	}
	if err := unix.Renameat(d.fd(), name, target.fd(), newName); err != nil {
		return fmt.Errorf("rename %q: %w", name, err)
	}
	return nil
}

func (d *realDir) Exchange(name string, to Dir, newName string) error {
	target, err := realOf(to)
	if err != nil {
		return err
	}
	if err := unix.Renameat2(d.fd(), name, target.fd(), newName, unix.RENAME_EXCHANGE); err != nil {
		return fmt.Errorf("exchange %q and %q: %w", name, newName, err)
	}
	return nil
}

func (d *realDir) Link(name string, to Dir, newName string) error {
	target, err := realOf(to)
	if err != nil {
		return err
	}
	if err := unix.Linkat(d.fd(), name, target.fd(), newName, 0); err != nil {
		return fmt.Errorf("link %q: %w", name, err)
	}
	return nil
}

func (d *realDir) Unlink(name string) error {
	if err := unix.Unlinkat(d.fd(), name, 0); err != nil {
		return fmt.Errorf("unlink %q: %w", name, err)
	}
	return nil
}

func (d *realDir) Rmdir(name string) error {
	if err := unix.Unlinkat(d.fd(), name, unix.AT_REMOVEDIR); err != nil {
		return fmt.Errorf("remove folder %q: %w", name, err)
	}
	return nil
}

func (d *realDir) Sync() error {
	if err := unix.Fsync(d.fd()); err != nil {
		return fmt.Errorf("fsync %q: %w", d.file.Name(), err)
	}
	return nil
}

func (d *realDir) SyncFS() error {
	if err := unix.Syncfs(d.fd()); err != nil {
		return fmt.Errorf("syncfs %q: %w", d.file.Name(), err)
	}
	return nil
}

func (d *realDir) SetMode(mode uint32) error {
	if err := unix.Fchmod(d.fd(), mode); err != nil {
		return fmt.Errorf("chmod %q: %w", d.file.Name(), err)
	}
	return nil
}

func (d *realDir) SyncEntry(name string) error {
	if err := d.noOtherAt(name); err != nil {
		return fmt.Errorf("open %q: %w: %w", name, ErrNotOpened, err)
	}
	// A folder opens as a file does.
	fd, err := unix.Openat(d.fd(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	switch {
	case errors.Is(err, unix.ENXIO):
		// A socket, or a device node with no device behind it: not what was moved there. Its own error is left
		// out, as a disk that fails answers the same.
		return fmt.Errorf("open %q: %w: %w", name, ErrNotOpened, ErrNotARegularFile)
	case err != nil:
		return fmt.Errorf("open %q: %w: %w", name, ErrNotOpened, err)
	}
	// Only a file or a folder has anything to sync. The fsync of a FIFO fails, as that of a failing disk does:
	// whoever can write in this folder would lose the disk at will by putting one at the name.
	if st, err := statx(fd, "", unix.AT_EMPTY_PATH); err != nil || (st.Kind != KindFile && st.Kind != KindDir) {
		closed := unix.Close(fd)
		if err != nil {
			return errors.Join(err, closed)
		}
		return fmt.Errorf("open %q: %w: %w", name, ErrNotOpened, ErrNotARegularFile)
	}
	synced := unix.Fsync(fd)
	closed := unix.Close(fd)
	switch {
	case synced != nil:
		return fmt.Errorf("fsync %q: %w", name, synced)
	case closed != nil:
		return fmt.Errorf("close %q: %w", name, closed)
	}
	return nil
}

func (d *realDir) CreateFile(name string, mode uint32) (WritableFile, error) {
	fd, err := unix.Openat(d.fd(), name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	if err != nil {
		return nil, fmt.Errorf("create %q: %w", name, err)
	}
	return &realWritable{file: os.NewFile(uintptr(fd), name)}, nil
}

func (d *realDir) OpenWritable(name string) (WritableFile, error) {
	if err := d.noOtherAt(name); err != nil {
		return nil, fmt.Errorf("open %q: %w", name, err)
	}
	// O_NONBLOCK changes nothing for a regular file.
	fd, err := unix.Openat(d.fd(), name, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", name, err)
	}
	f := &realWritable{file: os.NewFile(uintptr(fd), name)}
	st, err := f.Info()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if st.Kind != KindFile {
		return nil, errors.Join(fmt.Errorf("open %q: %w", name, ErrNotARegularFile), f.Close())
	}
	return f, nil
}

func (d *realDir) SetOwner(uid, gid uint32) error {
	if err := unix.Fchown(d.fd(), int(uid), int(gid)); err != nil {
		return fmt.Errorf("chown %q: %w", d.file.Name(), err)
	}
	return nil
}

func (d *realDir) Symlink(target, name string) error {
	if err := unix.Symlinkat(target, d.fd(), name); err != nil {
		return fmt.Errorf("symlink %q: %w", name, err)
	}
	return nil
}

func (d *realDir) Lchown(name string, uid, gid uint32) error {
	if err := unix.Fchownat(d.fd(), name, int(uid), int(gid), unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return fmt.Errorf("chown %q: %w", name, err)
	}
	return nil
}

func (d *realDir) SetMtime(t Time) error {
	times := []unix.Timespec{{Nsec: unix.UTIME_OMIT}, {Sec: t.Sec, Nsec: t.Nsec}}
	if err := unix.UtimesNanoAt(d.fd(), ".", times, 0); err != nil {
		return fmt.Errorf("set the time of %q: %w", d.file.Name(), err)
	}
	return nil
}

// realOf finds the folder below any wrapping, as a system call takes only a real one.
// Descriptor gives the descriptor of a folder of a disk, for what the kernel asks of a folder itself, as a
// watch on it (specs.md §15.1). It stays the folder's: the caller never closes it, and stops using it once
// the folder is closed.
func Descriptor(d Dir) (int, error) {
	r, err := realOf(d)
	if err != nil {
		return -1, err
	}
	return r.fd(), nil
}

func realOf(d Dir) (*realDir, error) {
	for {
		switch v := d.(type) {
		case *realDir:
			return v, nil
		case interface{ Unwrap() Dir }:
			d = v.Unwrap()
		default:
			return nil, fmt.Errorf("not a folder of a disk: %T", d)
		}
	}
}

func (d *realDir) Close() error {
	if err := d.file.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	return nil
}

type realFile struct {
	file *os.File
}

func (f *realFile) Read(p []byte) (int, error) {
	return f.file.Read(p) // not wrapped: io.EOF must stay as it is
}

func (f *realFile) ReadAt(p []byte, off int64) (int, error) {
	return f.file.ReadAt(p, off) // not wrapped: io.EOF must stay as it is
}

func (f *realFile) NextData(off int64) (int64, error) {
	next, err := unix.Seek(int(f.file.Fd()), off, unix.SEEK_DATA)
	switch {
	case errors.Is(err, unix.ENXIO):
		// Only a hole past off, or off past the end.
		return NoData, nil
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.ENOSYS):
		// A kernel or a filesystem that knows no hole: data everywhere.
		return off, nil
	case err != nil:
		return 0, fmt.Errorf("seek data in %q: %w", f.file.Name(), err)
	}
	return next, nil
}

func (f *realFile) Info() (Stat, error) {
	return statxBirth(int(f.file.Fd()), f.file.Name())
}

// SetTimes goes through /proc, as a writable file's does: the file is open for reading only.
func (f *realFile) SetTimes(atime, mtime Time) error {
	times := []unix.Timespec{{Sec: atime.Sec, Nsec: atime.Nsec}, {Sec: mtime.Sec, Nsec: mtime.Nsec}}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, "/proc/self/fd/"+strconv.Itoa(int(f.file.Fd())), times, 0); err != nil {
		return fmt.Errorf("set the times of %q: %w", f.file.Name(), err)
	}
	return nil
}

// SetMode needs no /proc: fchmod asks only that the file be its caller's, whatever it is open for.
func (f *realFile) SetMode(mode uint32) error {
	if err := unix.Fchmod(int(f.file.Fd()), mode); err != nil {
		return fmt.Errorf("chmod %q: %w", f.file.Name(), err)
	}
	return nil
}

func (f *realFile) SetOwner(uid, gid uint32) error {
	if err := unix.Fchown(int(f.file.Fd()), int(uid), int(gid)); err != nil {
		return fmt.Errorf("chown %q: %w", f.file.Name(), err)
	}
	return nil
}

func (f *realFile) Sync() error {
	if err := unix.Fsync(int(f.file.Fd())); err != nil {
		return fmt.Errorf("fsync %q: %w", f.file.Name(), err)
	}
	return nil
}

func (f *realFile) DropCache() error {
	if err := unix.Fadvise(int(f.file.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
		return fmt.Errorf("fadvise %q: %w", f.file.Name(), err)
	}
	return nil
}

type realWritable struct {
	file *os.File
}

func (f *realWritable) fd() int {
	return int(f.file.Fd())
}

func (f *realWritable) Write(p []byte) (int, error) {
	n, err := f.file.Write(p)
	if err != nil {
		return n, fmt.Errorf("write %q: %w", f.file.Name(), err)
	}
	return n, nil
}

func (f *realWritable) WriteAt(p []byte, off int64) (int, error) {
	n, err := f.file.WriteAt(p, off)
	if err != nil {
		return n, fmt.Errorf("write %q: %w", f.file.Name(), err)
	}
	return n, nil
}

func (f *realWritable) ReadAt(p []byte, off int64) (int, error) {
	return f.file.ReadAt(p, off) // not wrapped: io.EOF must stay as it is
}

func (f *realWritable) Info() (Stat, error) {
	return statxBirth(f.fd(), f.file.Name())
}

func (f *realWritable) Truncate(size int64) error {
	if err := unix.Ftruncate(f.fd(), size); err != nil {
		return fmt.Errorf("truncate %q: %w", f.file.Name(), err)
	}
	return nil
}

func (f *realWritable) Sync() error {
	if err := unix.Fsync(f.fd()); err != nil {
		return fmt.Errorf("fsync %q: %w", f.file.Name(), err)
	}
	return nil
}

// SetTimes goes through /proc, as utimensat takes no empty name for a handle: the name there is the
// handle's own, so nothing else can be reached by it.
func (f *realWritable) SetTimes(atime, mtime Time) error {
	times := []unix.Timespec{{Sec: atime.Sec, Nsec: atime.Nsec}, {Sec: mtime.Sec, Nsec: mtime.Nsec}}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, "/proc/self/fd/"+strconv.Itoa(f.fd()), times, 0); err != nil {
		return fmt.Errorf("set the times of %q: %w", f.file.Name(), err)
	}
	return nil
}

func (f *realWritable) SetMode(mode uint32) error {
	if err := unix.Fchmod(f.fd(), mode); err != nil {
		return fmt.Errorf("chmod %q: %w", f.file.Name(), err)
	}
	return nil
}

func (f *realWritable) SetOwner(uid, gid uint32) error {
	if err := unix.Fchown(f.fd(), int(uid), int(gid)); err != nil {
		return fmt.Errorf("chown %q: %w", f.file.Name(), err)
	}
	return nil
}

func (f *realWritable) DropCache() error {
	if err := unix.Fadvise(f.fd(), 0, 0, unix.FADV_DONTNEED); err != nil {
		return fmt.Errorf("drop the cache of %q: %w", f.file.Name(), err)
	}
	return nil
}

func (f *realWritable) Close() error {
	if err := f.file.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	return nil
}

func (f *realFile) Close() error {
	if err := f.file.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	return nil
}

func statx(fd int, name string, flags int) (Stat, error) {
	var st unix.Statx_t
	mask := unix.STATX_BASIC_STATS | unix.STATX_BTIME | unix.STATX_MNT_ID
	if err := unix.Statx(fd, name, flags, mask, &st); err != nil {
		return Stat{}, fmt.Errorf("statx %q: %w", name, err)
	}
	if st.Mask&unix.STATX_MNT_ID == 0 {
		return Stat{}, fmt.Errorf("statx %q: this kernel gives no mount id: Atoll needs Linux 5.8 or later", name)
	}
	out := Stat{
		Dev:      unix.Mkdev(st.Dev_major, st.Dev_minor),
		Mode:     uint32(st.Mode) &^ unix.S_IFMT,
		Uid:      st.Uid,
		Gid:      st.Gid,
		Size:     int64(st.Size),
		Ino:      st.Ino,
		Nlink:    st.Nlink,
		MountID:  st.Mnt_id,
		Mtime:    Time{st.Mtime.Sec, int64(st.Mtime.Nsec)},
		Ctime:    Time{st.Ctime.Sec, int64(st.Ctime.Nsec)},
		Birth:    Time{st.Btime.Sec, int64(st.Btime.Nsec)},
		HasBirth: st.Mask&unix.STATX_BTIME != 0,
	}
	switch uint32(st.Mode) & unix.S_IFMT {
	case unix.S_IFREG:
		out.Kind = KindFile
	case unix.S_IFDIR:
		out.Kind = KindDir
	case unix.S_IFLNK:
		out.Kind = KindSymlink
	default:
		out.Kind = KindOther
	}
	return out, nil
}

// OpenFileAt opens a regular file given by its path below a folder, one component at a time, so
// that no symlink is followed on the way. It holds one folder at a time, however deep the path.
func OpenFileAt(root Dir, path string) (File, error) {
	folders, name := splitPath(path)
	dir := root
	defer func() {
		if dir != root {
			_ = dir.Close()
		}
	}()
	for _, folder := range folders {
		next, err := dir.OpenDir(folder)
		if err != nil {
			return nil, fmt.Errorf("open %q: %w", path, err)
		}
		if dir != root {
			_ = dir.Close()
		}
		dir = next
	}
	f, err := dir.OpenFile(name)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	return f, nil
}

// ReadStart reads up to n bytes from the start of a regular file of a folder, and gives its size: what reads a file of a
// disk that must write nothing there, as the mount check's look at hiberfil.sys (specs.md §10). No symlink is followed,
// and the file is opened without changing its access time where the process may, O_NOATIME, which takes the file's
// owner or CAP_FOWNER; elsewhere the read may change it, as any read does. A file that ends first gives fewer bytes.
// Through Fault, the call is named readstart.
func ReadStart(d Dir, name string, n int) (size int64, start []byte, err error) {
	if f, ok := d.(*faultDir); ok {
		if err := f.fail("readstart", name); err != nil {
			return 0, nil, err
		}
		return ReadStart(f.Dir, name, n)
	}
	r, err := realOf(d)
	if err != nil {
		return 0, nil, err
	}
	if err := r.noOtherAt(name); err != nil {
		return 0, nil, fmt.Errorf("open %q: %w", name, err)
	}
	const flags = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_NOCTTY | unix.O_CLOEXEC
	fd, err := unix.Openat(r.fd(), name, flags|unix.O_NOATIME, 0)
	if errors.Is(err, unix.EPERM) {
		fd, err = unix.Openat(r.fd(), name, flags, 0)
	}
	if err != nil {
		return 0, nil, fmt.Errorf("open %q: %w", name, err)
	}
	f := &realFile{file: os.NewFile(uintptr(fd), name)}
	defer func() { _ = f.Close() }()
	st, err := f.Info()
	if err != nil {
		return 0, nil, err
	}
	if st.Kind != KindFile {
		return 0, nil, fmt.Errorf("open %q: %w", name, ErrNotARegularFile)
	}
	buf := make([]byte, n)
	got, err := io.ReadFull(io.NewSectionReader(f, 0, int64(n)), buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, nil, fmt.Errorf("read %q: %w", name, err)
	}
	return st.Size, buf[:got], nil
}

func splitPath(path string) (folders []string, name string) {
	parts := strings.Split(path, "/")
	return parts[:len(parts)-1], parts[len(parts)-1]
}

// IsUnreadableName says whether an error about a listed name means that it cannot be reached by
// that name: gone since it was listed, a name the driver cannot read, or no longer what it was.
// It says nothing about the disk (specs.md §15.10).
func IsUnreadableName(err error) bool {
	return errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) ||
		errors.Is(err, ErrNotARegularFile) || errors.Is(err, ErrNotALink)
}

// IsNoFile says whether an error of an open means that the name holds something other than a regular file: a symbolic
// link, which O_NOFOLLOW refuses, or a folder, a FIFO, a device or a socket, which an open that is to be a file's
// refuses.
func IsNoFile(err error) bool {
	return errors.Is(err, unix.ELOOP) || errors.Is(err, ErrNotARegularFile)
}

// IsAccessRefused says whether an error means that a name refuses the account that asks: the mount of another user
// below a root, which answers so whatever the rights of who asks, a rule of the system's, or a command run without
// Atoll's rights. It says nothing about the disk (specs.md §15.10).
func IsAccessRefused(err error) bool {
	return errors.Is(err, unix.EACCES)
}

// IsDiskLost says whether an error means that the disk cannot be relied on any more (invariant 4).
// EROFS is here because ext4 gives it once a device has failed, and ESTALE because ntfs3 gives it for a
// name and a record that writes lost with the device left disagreeing (measured). What it gives for a
// folder in that state, EINVAL, leaves the operation planned too, with the disk as it is.
func IsDiskLost(err error) bool {
	return errors.Is(err, unix.EIO) || errors.Is(err, unix.ENOTCONN) || errors.Is(err, unix.ENODEV) ||
		errors.Is(err, unix.ENXIO) || errors.Is(err, unix.EROFS) || errors.Is(err, unix.ESTALE)
}

// IsOutOfFiles says whether an error means that the process, or the system, can open no more files. It says nothing
// about the disk, nor about the file: nothing else opens until some are closed (specs.md §15.10).
func IsOutOfFiles(err error) bool {
	return errors.Is(err, unix.EMFILE) || errors.Is(err, unix.ENFILE)
}

// IsNoRoom says whether a write found its filesystem full: no block, or no inode, left for it.
func IsNoRoom(err error) bool {
	return errors.Is(err, unix.ENOSPC)
}

// IsFlagRefused says whether renameat2 may have refused its flag rather than the move: ntfs-3g and
// lowntfs-3g give EINVAL whatever the name (measured). Only link can tell.
func IsFlagRefused(err error) bool {
	return errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS)
}

// IsNameRefused says whether link refused the name it was given: a driver's own rule (measured with
// windows_names, on ntfs3, ntfs-3g and lowntfs-3g).
func IsNameRefused(err error) bool {
	return errors.Is(err, unix.EINVAL)
}

// IsDenied says whether the process may not do what it asked: a permission, which says nothing about the
// disk.
func IsDenied(err error) bool {
	return errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM)
}

// IsExisting says whether a name was already taken.
func IsExisting(err error) bool {
	return errors.Is(err, unix.EEXIST)
}

// IsOwnerRefused says that a driver, or the lack of the right to give a file away, refused an owner: the file keeps
// its own (specs.md §15.4).
func IsOwnerRefused(err error) bool {
	return errors.Is(err, unix.EPERM) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP)
}

// ErrBusy says that another process holds a lock.
var ErrBusy = errors.New("another command holds it")

// LockFile takes an exclusive lock on a file that exists, without waiting, and creates nothing. The
// kernel lets go of it when the process ends, however it ends. The caller must keep the lock until
// it has closed every other use of that file: closing a descriptor of a file drops the POSIX locks a
// process holds on it, which is how SQLite locks its own.
func LockFile(path string) (release func(), err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("lock %q: %w", path, err)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("lock %q: %w", path, ErrBusy)
		}
		return nil, fmt.Errorf("lock %q: %w", path, err)
	}
	return func() { _ = file.Close() }, nil
}

// LockShared takes a shared lock on a file or a folder that exists, without waiting, and creates nothing: others may
// hold it shared too, none exclusive meanwhile, which LockFile takes. ErrBusy says that one holds it exclusive. The
// kernel lets go of it when the process ends, however it ends.
func LockShared(path string) (release func(), err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("lock %q: %w", path, err)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("lock %q: %w", path, ErrBusy)
		}
		return nil, fmt.Errorf("lock %q: %w", path, err)
	}
	return func() { _ = file.Close() }, nil
}

// lockRetry is how often WaitLockFile tries again: often enough that a command starts as soon as a pass ends,
// rarely enough to cost nothing while it waits.
const lockRetry = 200 * time.Millisecond

// WaitLockFile takes the lock of LockFile, waiting while another process holds it (specs.md §25): waiting is
// called once, then the lock is tried again until it is free or ctx is done. Trying again, rather than
// blocking in the kernel, lets a cancel end the wait.
func WaitLockFile(ctx context.Context, path string, waiting func()) (release func(), err error) {
	release, err = LockFile(path)
	if !errors.Is(err, ErrBusy) {
		return release, err
	}
	if waiting != nil {
		waiting()
	}
	tick := time.NewTicker(lockRetry)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("lock %q: %w", path, ctx.Err())
		case <-tick.C:
		}
		release, err = LockFile(path)
		if !errors.Is(err, ErrBusy) {
			return release, err
		}
	}
}

// Space is what statfs says about a disk: all of it, and what a program may fill.
func Space(path string) (capacity, free int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, fmt.Errorf("statfs %q: %w", path, err)
	}
	return int64(st.Blocks) * st.Bsize, int64(st.Bavail) * st.Bsize, nil
}

// Exists says whether a path exists, and fails when it cannot be told.
func Exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("stat: %w", err)
	}
}

// Reachable says whether a path leads somewhere, through its symbolic links, as a device's name under /dev/disk/ does
// once udev made it: a link whose target is gone leads nowhere. It fails when that cannot be told.
func Reachable(path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("stat: %w", err)
	}
}

// MkdirAll makes a folder and its parents, for what is not on a pool disk: the configuration.
func MkdirAll(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("make folder: %w", err)
	}
	return nil
}

// Closed modes, whatever the umask, of what lists the library and is no pool disk's, the catalog and its backups: its
// account's, and its group's to read, as the unit's StateDirectoryMode=0750 has /var/lib/atoll, so that a member of the
// group atoll reads them and no other account does (specs.md §26).
const (
	closedFolder = 0o750
	closedFile   = 0o640
)

// MkdirAllClosed makes a folder and its missing parents, for the catalog and its backups: each folder it makes is
// 0750, whatever the umask, given its mode through a handle on it, a link put in its place left alone; one that
// exists, a link to one included, is left as it is, as it may hold more than the catalog.
func MkdirAllClosed(path string) error {
	var missing []string
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		_, err := os.Lstat(p)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("make folder: %w", err)
		}
		missing = append(missing, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	for i := len(missing) - 1; i >= 0; i-- {
		err := unix.Mkdir(missing[i], closedFolder)
		switch {
		case errors.Is(err, unix.EEXIST):
			// Made meanwhile, by another: its own.
			continue
		case err != nil:
			return fmt.Errorf("make folder %q: %w", missing[i], err)
		}
		fd, err := unix.Open(missing[i], unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return fmt.Errorf("make folder %q: %w", missing[i], err)
		}
		err = unix.Fchmod(fd, closedFolder)
		_ = unix.Close(fd)
		if err != nil {
			return fmt.Errorf("make folder %q: %w", missing[i], err)
		}
	}
	return nil
}

// CreateClosed makes an empty file of mode 0640 whatever the umask, never over one, for the catalog: SQLite then gives
// its write-ahead log and its shared memory the mode of the database, and VACUUM INTO writes a backup into an empty
// file as it finds it. A file there already is ErrExist's.
func CreateClosed(path string) error {
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, closedFile)
	if err != nil {
		return fmt.Errorf("create %q: %w", path, err)
	}
	err = unix.Fchmod(fd, closedFile)
	if cerr := unix.Close(fd); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("create %q: %w", path, err)
	}
	return nil
}

// WriteNew writes a new file that is not on a pool disk, whole or not at all, and never over one
// that exists.
func WriteNew(path string, data []byte) (err error) {
	temp, err := os.CreateTemp(pathDir(path), "atoll-new-")
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}
	defer func() { err = errors.Join(err, removeIfThere(temp.Name())) }()
	if _, err := temp.Write(data); err != nil {
		return errors.Join(fmt.Errorf("write: %w", err), temp.Close())
	}
	// For its owner and its group, whatever the mask: the configuration may hold what others must not read, as the
	// topic of a ntfy server, and the catalog's folder is closed to them as well.
	if err := temp.Chmod(0o640); err != nil {
		return errors.Join(fmt.Errorf("write: %w", err), temp.Close())
	}
	if err := temp.Sync(); err != nil {
		return errors.Join(fmt.Errorf("write: %w", err), temp.Close())
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	// link, and not rename, which would replace a file that appeared meanwhile.
	if err := os.Link(temp.Name(), path); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

func pathDir(path string) string {
	at := strings.LastIndexByte(path, '/')
	switch at {
	case -1:
		return "."
	case 0:
		return "/"
	default:
		return path[:at]
	}
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove: %w", err)
	}
	return nil
}

// SumSizes adds up the size of every regular file below a folder. It serves a conformance build,
// whose folders have no capacity of their own.
func SumSizes(root Dir) (int64, error) {
	return sumSizes(root, map[uint64]bool{})
}

// sumSizes counts each file once, by inode, however many names it has: a filesystem holds a hard link's data once.
func sumSizes(root Dir, seen map[uint64]bool) (int64, error) {
	names, err := root.Names()
	if err != nil {
		return 0, err
	}
	var total int64
	for _, name := range names {
		st, err := root.Stat(name)
		if err != nil {
			return 0, err
		}
		switch st.Kind {
		case KindFile:
			if !seen[st.Ino] {
				seen[st.Ino] = true
				total += st.Size
			}
		case KindDir:
			below, err := root.OpenDir(name)
			if err != nil {
				return 0, err
			}
			sum, err := sumSizes(below, seen)
			if err := errors.Join(err, below.Close()); err != nil {
				return 0, err
			}
			total += sum
		case KindSymlink, KindOther:
		}
	}
	return total, nil
}
