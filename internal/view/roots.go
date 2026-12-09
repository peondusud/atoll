package view

import (
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/peondusud/atoll/internal/fsx"
)

// Roots gives the root folder of a disk, `<mount>/<root>`, as a mount check confirmed it in this session, for the time
// a use of it takes, and ErrUnreadable for a disk that cannot be read now (specs.md §10, §21.2). Open opens a copy
// through it, which it lets go of once the disk's check finds it lost.
type Roots interface {
	Root(disk string, use func(fsx.Dir) error) error
	Open(disk string, open func(fsx.Dir) (fsx.File, error)) (fsx.File, error)
}

// ErrLetGo says that a copy open through the view was let go of: its disk's check found it lost (specs.md §21.2).
var ErrLetGo = fmt.Errorf("its disk was lost, and the view let go of the copy: %w", syscall.EIO)

// DiskRoots holds the root of each disk a mount check confirmed. A root is replaced or dropped only once no use of it
// is under way, so that a descriptor is never closed, and its number given to another file, while a read opens a copy
// through it. Each disk has a lock of its own: an open that hangs on a disk in trouble holds back that disk's
// replacement, never the reads of the others.
type DiskRoots struct {
	mu    sync.Mutex
	disks map[string]*diskRoot
}

// diskRoot is the root of one disk, nil when it has none, and the copies open through it, under filesMu.
type diskRoot struct {
	mu      sync.RWMutex
	root    fsx.Dir
	filesMu sync.Mutex
	files   map[*keptFile]struct{}
}

// NewDiskRoots makes an empty set of roots.
func NewDiskRoots() *DiskRoots {
	return &DiskRoots{disks: map[string]*diskRoot{}}
}

// slot gives the root of a disk, made empty when the disk has none yet.
func (r *DiskRoots) slot(disk string) *diskRoot {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.disks[disk]
	if !ok {
		d = &diskRoot{files: map[*keptFile]struct{}{}}
		r.disks[disk] = d
	}
	return d
}

// Root runs use with the root of a disk.
func (r *DiskRoots) Root(disk string, use func(fsx.Dir) error) error {
	d := r.slot(disk)
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.root == nil {
		return ErrUnreadable
	}
	return use(d.root)
}

// Open runs open with the root of a disk, and keeps the copy it opens, which Drop lets go of.
func (r *DiskRoots) Open(disk string, open func(fsx.Dir) (fsx.File, error)) (fsx.File, error) {
	d := r.slot(disk)
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.root == nil {
		return nil, ErrUnreadable
	}
	f, err := open(d.root)
	if err != nil {
		return nil, err
	}
	// Kept while the root is held: a Drop, which waits for that, finds it.
	k := &keptFile{File: f, slot: d}
	d.filesMu.Lock()
	d.files[k] = struct{}{}
	d.filesMu.Unlock()
	return k, nil
}

// Set gives a disk the root its last check confirmed, and closes the one it had.
func (r *DiskRoots) Set(disk string, root fsx.Dir) {
	r.slot(disk).replace(root)
}

// Drop takes the root of a disk its check did not confirm, and closes it, and lets go of the copies open through it:
// what reaches them fails with EIO from then on, as a read of a disk lost does, and each is closed once no call on it
// is under way, so that nothing the view holds keeps that disk's mount alive. ntfs-3g mounted again while its old
// mount is held mounts the dead superblock until nothing holds it (specs.md §21.2, §22; the maintainer, 2026-12-05).
func (r *DiskRoots) Drop(disk string) {
	d := r.slot(disk)
	d.replace(nil)
	d.letGo()
}

// Close drops every root.
func (r *DiskRoots) Close() {
	r.mu.Lock()
	list := make([]*diskRoot, 0, len(r.disks))
	for _, d := range r.disks {
		list = append(list, d)
	}
	r.mu.Unlock()
	for _, d := range list {
		d.replace(nil)
		d.letGo()
	}
}

// replace puts a root in place of the one the disk had, once no use of it is under way, and closes that one.
func (d *diskRoot) replace(root fsx.Dir) {
	d.mu.Lock()
	old := d.root
	d.root = root
	d.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

// letGo lets go of every copy open through the disk's roots. A call on one under way ends first, without holding back
// the check that lets go of it: the close waits for it apart.
func (d *diskRoot) letGo() {
	d.filesMu.Lock()
	list := make([]*keptFile, 0, len(d.files))
	for f := range d.files {
		list = append(list, f)
	}
	clear(d.files)
	d.filesMu.Unlock()
	for _, f := range list {
		f.gone.Store(true)
		// The disk was found lost, or its roots dropped: what its close says changes nothing for the reader, whose
		// calls fail with ErrLetGo from now on.
		go func() { _ = f.shut() }()
	}
}

// forget takes a copy closed by its reader out of those its disk lets go of.
func (d *diskRoot) forget(f *keptFile) {
	d.filesMu.Lock()
	delete(d.files, f)
	d.filesMu.Unlock()
}

// keptFile is a copy open for reading through a disk's root. Once let go of, what reaches it fails with ErrLetGo; mu,
// shared by each call and taken alone by its close, keeps its descriptor open while a call uses it.
type keptFile struct {
	fsx.File
	slot   *diskRoot
	gone   atomic.Bool
	mu     sync.RWMutex
	closed bool
}

// use runs a call on the copy, unless it was let go of.
func (f *keptFile) use(call func() error) error {
	if f.gone.Load() {
		return ErrLetGo
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.closed {
		return ErrLetGo
	}
	return call()
}

// shut closes the descriptor once no call on it is under way.
func (f *keptFile) shut() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	f.closed = true
	return f.File.Close() //nolint:wrapcheck // fsx says what failed
}

// Close closes the copy for its reader, once, whether or not it was let go of.
func (f *keptFile) Close() error {
	f.slot.forget(f)
	return f.shut()
}

func (f *keptFile) Read(p []byte) (int, error) {
	var n int
	err := f.use(func() error {
		var err error
		n, err = f.File.Read(p)
		return err //nolint:wrapcheck // fsx says what failed, io.EOF as it is
	})
	return n, err
}

func (f *keptFile) ReadAt(p []byte, off int64) (int, error) {
	var n int
	err := f.use(func() error {
		var err error
		n, err = f.File.ReadAt(p, off)
		return err //nolint:wrapcheck // fsx says what failed, io.EOF as it is
	})
	return n, err
}

func (f *keptFile) NextData(off int64) (int64, error) {
	var next int64
	err := f.use(func() error {
		var err error
		next, err = f.File.NextData(off)
		return err //nolint:wrapcheck // fsx says what failed
	})
	return next, err
}

func (f *keptFile) Info() (fsx.Stat, error) {
	var st fsx.Stat
	err := f.use(func() error {
		var err error
		st, err = f.File.Info()
		return err //nolint:wrapcheck // fsx says what failed
	})
	return st, err
}

func (f *keptFile) SetTimes(atime, mtime fsx.Time) error {
	return f.use(func() error { return f.File.SetTimes(atime, mtime) }) //nolint:wrapcheck // fsx says what failed
}

func (f *keptFile) SetMode(mode uint32) error {
	return f.use(func() error { return f.File.SetMode(mode) }) //nolint:wrapcheck // fsx says what failed
}

func (f *keptFile) SetOwner(uid, gid uint32) error {
	return f.use(func() error { return f.File.SetOwner(uid, gid) }) //nolint:wrapcheck // fsx says what failed
}

func (f *keptFile) Sync() error {
	return f.use(f.File.Sync) //nolint:wrapcheck // fsx says what failed
}

func (f *keptFile) DropCache() error {
	return f.use(f.File.DropCache) //nolint:wrapcheck // fsx says what failed
}

func (f *keptFile) Xattrs(namespace string) (map[string][]byte, error) {
	var attrs map[string][]byte
	err := f.use(func() error {
		var err error
		attrs, err = f.File.Xattrs(namespace)
		return err //nolint:wrapcheck // fsx says what failed
	})
	return attrs, err
}

func (f *keptFile) SetXattr(attr string, value []byte, flags int) error {
	return f.use(func() error { return f.File.SetXattr(attr, value, flags) }) //nolint:wrapcheck // fsx says what failed
}

func (f *keptFile) RemoveXattr(attr string) error {
	return f.use(func() error { return f.File.RemoveXattr(attr) }) //nolint:wrapcheck // fsx says what failed
}
