// Package readonly runs atoll mount: Atoll's own view, read only, at a point beside mergerfs, for the media servers,
// until it is stopped (specs.md §21.2). It reads the catalog and the disks, and writes to neither.
package readonly

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/view/fusefs"
	"github.com/peondusud/atoll/internal/view/writer"
	"github.com/peondusud/atoll/internal/watch"
)

// CheckEvery is the time between two checks of the disks' mounts (specs.md §21.2).
const CheckEvery = 30 * time.Second

// Options is what Run needs.
type Options struct {
	Config  *config.Config
	DB      *sql.DB
	Machine disks.Machine
	// Point is where the view is mounted: a folder that exists, apart from view.mount and the disks.
	Point string
	// Every is the time between two checks of the disks' mounts; CheckEvery when zero.
	Every time.Duration
	// Ready, when set, is called once the view is mounted.
	Ready func()
	Log   *slog.Logger
	// Writes says that the view writes on a user's behalf, at view.mount in place of mergerfs, through a handle on each
	// disk its check finds online (specs.md §21.2).
	Writes bool
	// mount serves the view at the point: fusefs.Mount when nil, as in the delivered binary; a unit test's otherwise,
	// where no FUSE device can be opened.
	mount func(tree *view.Tree, point string, w *writer.Writer, numbers *view.Numbers) (served, error)
}

// served is a view being served, as fusefs.Mount gives it.
type served interface {
	Done() <-chan struct{}
	Unmount() error
}

// mountFUSE serves the view through the kernel's FUSE device.
func mountFUSE(tree *view.Tree, point string, w *writer.Writer, numbers *view.Numbers) (served, error) {
	m, err := fusefs.Mount(tree, point, w, numbers)
	if err != nil {
		return nil, err //nolint:wrapcheck // Run says where
	}
	return m, nil
}

// ErrUnmounted says that the view was unmounted by something else than Run.
var ErrUnmounted = errors.New("the view was unmounted by another process")

// staleTries bounds the mounts of the view, one on another, that Run detaches at its start.
const staleTries = 8

// Run mounts the view at the point, then serves it until ctx is done, and unmounts it then. It checks the disks'
// mounts at its start and every Every: the root of a disk its check finds online or readonly is open for reading,
// and a read of a copy on any other fails with EIO. It fails when the view is unmounted by another process.
func Run(ctx context.Context, o Options) error {
	if err := clearPoint(o.Point, o.Log); err != nil {
		return err
	}
	info, err := fsx.StatPath(o.Point)
	switch {
	case fsx.IsAbsent(err):
		return fmt.Errorf("mount point %s: it does not exist, and Atoll makes no folder outside its disks", o.Point)
	case err != nil:
		return fmt.Errorf("mount point: %w", err)
	case !info.IsDir:
		return fmt.Errorf("mount point %s: not a folder", o.Point)
	}
	roots := view.NewDiskRoots()
	defer roots.Close()
	c := &checker{o: o, roots: roots, readable: map[string]bool{}}
	if o.Writes {
		c.handles = writer.NewHandles()
		defer c.handles.Close()
	}
	c.check(ctx)
	tree := view.NewTree(o.DB, roots, view.Owner{UID: uint32(unix.Geteuid()), GID: uint32(unix.Getegid())}, o.Machine.Now())
	// Which copy a file is read from (specs.md §7): read.policy and read.classes, as the configuration says at the start.
	prefer, classes := o.Config.Read()
	tree.WithRead(view.ReadPolicy{PreferSpinning: prefer, Classes: classes})
	// The attributes of the user. namespace from the catalog, for Samba (specs.md §21.2).
	fromCatalog, _ := o.Config.Effective()["view.xattrs_from_catalog"].(bool)
	tree.WithXattrsFromCatalog(fromCatalog)
	// The cache disks are part of Atoll's own view, with view.engine = "atoll" (specs.md §19); with mergerfs, they are
	// not, as its line leaves them out, and the view beside it presents what it does.
	settings, err := o.Config.Cache()
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	tree.WithCache(settings.InView)
	var w *writer.Writer
	if o.Writes {
		if w, err = writer.New(o.DB, o.Config, o.Machine, tree, c.handles, o.Log); err != nil {
			return fmt.Errorf("%w", err)
		}
		c.w = w
		// What a stop left planned is resolved before anything reads through the view (specs.md §21.2).
		if err := w.Reprise(ctx); err != nil {
			return fmt.Errorf("%w", err)
		}
	}
	// The inode numbers, under the key the catalog holds: the same from a mount to the next (specs.md §21.2).
	key, err := catalog.ViewNumberKey(ctx, o.DB)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	numbers, err := view.NewNumbers(key)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	mount := o.mount
	if mount == nil {
		mount = mountFUSE
	}
	m, err := mount(tree, o.Point, w, numbers)
	if err != nil {
		return fmt.Errorf("mount at %s: %w", o.Point, err)
	}
	if o.Writes {
		o.Log.Info("the view is mounted, and writes", "point", o.Point)
	} else {
		o.Log.Info("the view is mounted, read only", "point", o.Point)
	}
	if o.Ready != nil {
		o.Ready()
	}
	every := o.Every
	if every <= 0 {
		every = CheckEvery
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := m.Unmount(); err != nil {
				return fmt.Errorf("unmount %s: %w", o.Point, err)
			}
			letGo(ctx, &o, m, w)
			o.Log.Info("the view is unmounted", "point", o.Point)
			return nil
		case <-m.Done():
			letGo(ctx, &o, m, w)
			return fmt.Errorf("%s: %w", o.Point, ErrUnmounted)
		case <-ticker.C:
			c.check(ctx)
			if w != nil {
				// What a disk lost left planned is resolved once it is there again, not at the next start alone.
				if err := w.Recheck(ctx, c.ready()); err != nil {
					o.Log.Warn("what the view left planned is not resolved now", "error", err)
				}
			}
		}
	}
}

func letGo(ctx context.Context, o *Options, m served, w *writer.Writer) {
	if w == nil {
		return
	}
	select {
	case <-m.Done():
	default:
		return
	}
	if err := catalog.ReleaseViewOps(context.WithoutCancel(ctx), o.DB); err != nil {
		o.Log.Warn("what the view held open is let go of at its next start", "error", err)
	}
}

// clearPoint detaches what a view whose process stopped short left mounted at the point, which the kernel answers
// ENOTCONN or ECONNREFUSED for until it is unmounted (fsx.IsNotConnected). Anything else mounted at the point, a view
// a process still serves included, is refused.
func clearPoint(point string, log *slog.Logger) error {
	for range staleTries {
		data, err := fsx.ReadMountTable()
		if err != nil {
			return fmt.Errorf("mount point: %w", err)
		}
		var top *disks.MountEntry
		table := disks.ParseMountInfo(data)
		for i := range table.Entries {
			if table.Entries[i].MountPoint == point {
				top = &table.Entries[i]
			}
		}
		if top == nil {
			return nil
		}
		if top.FSType != fusefs.Type {
			return fmt.Errorf("mount point %s: %s is mounted there", point, top.FSType)
		}
		if !gone(point) {
			return fmt.Errorf("mount point %s: another process serves the view there", point)
		}
		log.Warn("a view whose process stopped short is detached", "point", point)
		if err := fsx.DetachMount(point); err != nil {
			return fmt.Errorf("mount point %s: the view left there: %w", point, err)
		}
	}
	return fmt.Errorf("mount point %s: still mounted after %d views detached", point, staleTries)
}

// gone says whether no process serves the FUSE mount at a point any more. Opening its root asks the process, where a
// stat may not: the kernel keeps the root's attributes for a second (measured).
func gone(point string) bool {
	dir, err := fsx.OpenDir(point)
	if err == nil {
		_ = dir.Close()
		return false
	}
	return fsx.IsNotConnected(err)
}

// letGoer lets go of what a view holds open on a disk found lost: its writer.
type letGoer interface{ LetGo(disk string) }

// checker keeps the root of each disk as its last mount check found it, and for a view that writes a handle on the top
// of each disk it found online.
type checker struct {
	o       Options
	roots   *view.DiskRoots
	handles *writer.Handles
	// w is the writer of a view that writes, which lets go of the files open to write on a disk found lost.
	w letGoer
	// readable says which disks the last check gave a root, to log a change only.
	readable map[string]bool
	// seen is which disks' own marker the catalog recorded seen, as the check read it last (specs.md §10).
	seen disks.Seen
	// mounts is the mount each disk was on at the last check that found it there, and since when; a disk its check
	// found with nothing mounted at its path has none: whatever is mounted there next is another mount, even where the
	// kernel gives it the same id, as the per-mount readings of §10 take it.
	mounts map[string]diskMount
	// started says that a check ran: the mounts the first finds are where the view started, not mounts of their own.
	started bool
	// named is what the names of a disk's trash and of its links told of the catalog, on the mount they were read on
	// (specs.md §9): read once for each mount of a disk the view would write to, as its own marker is, so that the
	// check of every 30 s lists no trash.
	named map[string]namesRead
}

// namesRead is whether what a disk names tells a catalog older than that disk, and the mount it was read on.
type namesRead struct {
	mount diskMount
	older bool
}

// diskMount is the mount a disk is on, as a check found it: the id of the mount table, the device, and the unique id
// of Linux 6.8 and later, 0 before; since is the time of the check that first found it there, 0 for a mount the view
// started on.
type diskMount struct {
	id           uint64
	major, minor uint32
	unique       uint64
	since        int64
}

func (m diskMount) same(o diskMount) bool {
	return m.id == o.id && m.major == o.major && m.minor == o.minor && m.unique == o.unique
}

// check runs the mount check of every disk, with the question of its marker, which the machine reads once per mount
// (specs.md §10). Each disk found online or readonly gets its root opened again, so that a disk mounted again, after a
// USB reset, is read from its new mount; any other has none: a disk whose own marker went is missing, and nothing it
// holds is presented.
func (c *checker) check(ctx context.Context) {
	seen, err := catalog.MarkersSeen(ctx, c.o.DB)
	if err != nil {
		c.o.Log.Warn("which disks' own marker was seen is not read now: the check takes what it read last", "error", err)
	} else {
		c.seen = disks.Seen(seen)
	}
	now := c.o.Machine.Now()
	defer func() { c.started = true }()
	// What each disk the view would write to names is asked before any is opened to write: while one that is there
	// tells a catalog older than it, the view writes to none (specs.md §9, §21.2).
	found := make([]diskFound, len(c.o.Config.Disks))
	older := false
	for i := range c.o.Config.Disks {
		d, f := &c.o.Config.Disks[i], &found[i]
		f.v = disks.CheckKnown(c.o.Machine, d, c.o.Config.PoolID, c.seen.Of(d))
		f.root, f.why = c.rootOf(d, f.v)
		if c.handles == nil {
			continue
		}
		// A disk the view would not open to write is not read: one with no root, a failed disk's included (rootOf), and
		// one not online, readonly by another's marker included.
		if f.root == nil || f.v.State != disks.Online {
			delete(c.named, d.ID)
			continue
		}
		told, read := c.namesOlder(ctx, d)
		f.writable = read
		older = older || told
	}
	for i := range c.o.Config.Disks {
		d := &c.o.Config.Disks[i]
		v, root, why := found[i].v, found[i].root, found[i].why
		if c.handles != nil {
			c.handleOf(d, found[i].writable && !older)
		}
		c.follow(d, v, root != nil, now)
		if root == nil {
			// The copies the view holds open there are let go of with the root, read or written: nothing it holds keeps
			// that disk's mount alive (specs.md §21.2, §22; the maintainer, 2026-12-05).
			c.roots.Drop(d.ID)
			if c.w != nil {
				c.w.LetGo(d.ID)
			}
			if was, seen := c.readable[d.ID]; was || !seen {
				c.o.Log.Warn("a disk cannot be read: what the view presents there fails with EIO", "disk", d.ID, "reason", why)
			}
			c.readable[d.ID] = false
			continue
		}
		c.roots.Set(d.ID, root)
		if was, seen := c.readable[d.ID]; seen && !was {
			c.o.Log.Info("a disk can be read again", "disk", d.ID)
		}
		c.readable[d.ID] = true
	}
}

// follow keeps the mount a disk is on: a disk found with nothing mounted at its path has none; one found there on a
// mount other than the one it had, or than none, is on a mount of its own since this check, but at the view's start.
func (c *checker) follow(d *config.Disk, v disks.Verdict, there bool, now int64) {
	if v.State == disks.Missing && v.Reason == disks.NotMounted {
		delete(c.mounts, d.ID)
		return
	}
	if !there {
		return
	}
	seen, ok := c.mountOf(d)
	if !ok {
		return
	}
	if was, had := c.mounts[d.ID]; had && was.same(seen) {
		return
	}
	if c.started {
		seen.since = now
	}
	if c.mounts == nil {
		c.mounts = map[string]diskMount{}
	}
	c.mounts[d.ID] = seen
}

// mountOf tells the mount at a disk's path, false where it cannot be told now.
func (c *checker) mountOf(d *config.Disk) (diskMount, bool) {
	seen := c.o.Machine.Mount(d.Mount)
	if seen.Entry == nil {
		return diskMount{}, false
	}
	unique, ok, err := fsx.UniqueMountID(d.Mount)
	if err != nil {
		return diskMount{}, false
	}
	if !ok {
		unique = 0
	}
	return diskMount{id: seen.Entry.ID, major: seen.Entry.Major, minor: seen.Entry.Minor, unique: unique}, true
}

// ready gives the writer's recheck what it may resolve of each disk while the view runs (specs.md §21.2; the
// maintainer, 2026-11-23): what was journaled before the mount the disk is on now, once that is a mount of its own,
// the disk lost since the view started and there again, and once the disk is confirmed past the page cache, as a
// session of the daemon confirms a disk (§10), so that a disk whose device fails while it stays mounted, its answers
// from the cache, is never taken for there. A disk that does not confirm resolves nothing now.
func (c *checker) ready() writer.Ready {
	return func(id string) (int64, bool) {
		m, had := c.mounts[id]
		if !had || m.since == 0 {
			return 0, false
		}
		d := c.disk(id)
		if d == nil {
			return 0, false
		}
		if v := disks.Confirm(c.o.Machine, d); v.State == disks.Missing {
			c.o.Log.Warn("what the view left planned on a disk stays planned: it does not confirm", "disk", id, "reason", v.Message)
			return 0, false
		}
		return m.since, true
	}
}

func (c *checker) disk(id string) *config.Disk {
	for i := range c.o.Config.Disks {
		if c.o.Config.Disks[i].ID == id {
			return &c.o.Config.Disks[i]
		}
	}
	return nil
}

// diskFound is what a check found of a disk: the verdict of its mount check, its root open to read or why it has
// none, and whether the view may open it to write.
type diskFound struct {
	v        disks.Verdict
	root     fsx.Dir
	why      string
	writable bool
}

// namesOlder says whether a disk the view would write to names an operation or a file past those the catalog ever
// gave: the catalog is then older than what that disk holds, as a backup put back is, and its next ids would be ones
// the disk already names (specs.md §9; the maintainer, 2026-12-09 and 2026-12-10). The names of its trash and of its
// links are read as a command that writes reads them (watch.CatalogOlder), once for each mount the disk is found on,
// and again on a mount that cannot be told; read is false when nothing could say, the names or the catalog unread:
// the disk is not written to now, and is asked again at the next check.
func (c *checker) namesOlder(ctx context.Context, d *config.Disk) (older, read bool) {
	at, known := c.mountOf(d)
	if was, had := c.named[d.ID]; had && known && was.mount.same(at) {
		return was.older, true
	}
	delete(c.named, d.ID)
	err := watch.CatalogOlder(ctx, c.o.DB, c.o.Machine, d, nil)
	switch {
	case errors.Is(err, watch.ErrCatalogOlder):
		c.o.Log.Error("the catalog is older than what a disk holds: the view writes to no disk while that disk is there", "disk", d.ID, "error", err)
		older = true
	case err != nil:
		c.o.Log.Warn("what a disk's trash and links name is not read now: the view does not write to it", "disk", d.ID, "error", err)
		return false, false
	}
	if known {
		if c.named == nil {
			c.named = map[string]namesRead{}
		}
		c.named[d.ID] = namesRead{mount: at, older: older}
	}
	return older, true
}

// handleOf opens a handle on the top of a disk its check found online, and confirms it there (invariant 3); a disk the
// view cannot write to has none, readonly by another's marker included, and what the view writes there fails with
// EROFS. So has every disk while one that is there tells a catalog older than it, and a disk whose names could not be
// read (namesOlder).
func (c *checker) handleOf(d *config.Disk, writable bool) {
	if !writable {
		c.handles.Drop(d.ID)
		return
	}
	h, err := ops.Open(c.o.Machine, d, 0)
	if err == nil {
		if err = h.Verify(); err != nil {
			h.Close()
		}
	}
	if err != nil {
		c.o.Log.Warn("the view cannot write to a disk", "disk", d.ID, "error", err)
		c.handles.Drop(d.ID)
		return
	}
	c.handles.Set(d.ID, h)
}

// rootOf opens the root of a disk its check finds online or readonly, or says why it does not.
func (c *checker) rootOf(d *config.Disk, v disks.Verdict) (fsx.Dir, string) {
	if d.State == config.DiskFailed {
		return nil, "failed"
	}
	if v.State != disks.Online && v.State != disks.Readonly {
		return nil, v.Message
	}
	root, err := c.o.Machine.OpenRoot(d.Mount, d.Root)
	if err != nil {
		return nil, err.Error()
	}
	return root, ""
}
