package watch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/view"
)

// How a disk is watched (specs.md §15.1).
const (
	HowFilesystem = "filesystem" // one fanotify mark on the whole filesystem
	HowFolders    = "folders"    // one fanotify mark per folder, where a filesystem mark is refused
	HowInotify    = "inotify"    // one inotify watch per folder, where fanotify cannot be had
)

// WatcherOptions says what a watcher needs besides the disks.
type WatcherOptions struct {
	// ViewMount is view.mount, whose mergerfs process makes the view's events.
	ViewMount string
	// Accounts are the accounts whose processes may be the view's or Atoll's own: root, the one Atoll runs as and the
	// catalog's owner (specs.md §10, §15.1). Nil takes root and the account this process acts as.
	Accounts []uint32
	// Now gives the time of an event, in Unix nanoseconds.
	Now func() int64
	// Inotify takes inotify on every disk, as where fanotify cannot be had: for tests.
	Inotify bool
	// Opened, when set, is called with the path below the root of each folder that arrives under a watch folder by
	// folder, once the folder is open and before it is marked: for tests, which hold the gap between the two open
	// with it.
	Opened func(path string)
}

// Watcher watches disks and says what changed on them: hints of where to look, never decisions (specs.md
// §15.1). Its methods are safe for concurrent use.
type Watcher struct {
	opt    WatcherOptions
	events chan Event
	self   int
	exe    string

	mu      sync.Mutex
	disks   map[string]*diskWatch
	origins map[int]originSeen
	closed  bool
}

// originSeen is what a process was found to be, and when.
type originSeen struct {
	origin string
	atNS   int64
}

// originKept is how long what a process is stays known by its number: the events of one burst, not the life of the
// daemon. The kernel gives the number of a process that ended to another, and an answer kept for good counted a
// user's changes as Atoll's own once a command of Atoll that wrote to a disk had ended.
const originKept = 10 * time.Second

type diskWatch struct {
	src     source
	stop    chan struct{}
	wake    [2]int // a pipe whose write wakes the reader's poll
	done    chan struct{}
	stopped sync.Once
	// err is what ended the watch by itself, its source's error: written by its reader, and read once done is closed.
	err error
}

// source is one way of watching one disk.
type source interface {
	fd() int
	// drain reads what waits, and gives what it says; an error ends the watch of that disk.
	drain(buf []byte) ([]change, []int32, error)
	// alive says whether the source can still hear its disk: false once what it listens through went, with a
	// filesystem that was unmounted or a root that is another folder now. It is asked from another goroutine than
	// the one that drains, and reads nothing that one writes.
	alive() bool
	close() error
}

// NewWatcher makes a watcher of no disk yet.
func NewWatcher(opt WatcherOptions) *Watcher {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	if opt.Accounts == nil {
		opt.Accounts = []uint32{0, uint32(os.Geteuid())} //nolint:gosec // an account's number, never negative here
	}
	return &Watcher{opt: opt, events: make(chan Event, 4096), self: os.Getpid(), exe: strings.TrimSuffix(exe, exeReplaced), disks: map[string]*diskWatch{}, origins: map[int]originSeen{}}
}

// SetViewMount gives the watcher another view.mount, as a configuration read again does. What each process was
// found to be is forgotten with it: the view's process is told by that path.
func (w *Watcher) SetViewMount(mount string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.opt.ViewMount = mount
	w.origins = map[int]originSeen{}
}

// ViewMount gives the view.mount the watcher tells the view's process by.
func (w *Watcher) ViewMount() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.opt.ViewMount
}

// Events gives what changed. A reader that stops reading lets the kernel's queue fill, and an overflow is a
// rescan of that disk.
func (w *Watcher) Events() <-chan Event {
	return w.events
}

// Watch starts watching a disk that passed its check, below <mount>/<root>, and says how. Watching a disk
// again stops the earlier watch first.
func (w *Watcher) Watch(ctx context.Context, d *config.Disk, limits Limits) (string, error) {
	w.Stop(d.ID)
	root := path.Join(d.Mount, d.Root)
	src, how, err := openSource(ctx, root, w.opt.Inotify, w.opt.Opened, limits)
	if err != nil {
		return "", fmt.Errorf("watch %s: %w", d.ID, err)
	}
	if err := w.arm(d.ID, src); err != nil {
		return "", err
	}
	return how, nil
}

// arm starts reading a source for a disk, and closes it if it cannot.
func (w *Watcher) arm(id string, src source) error {
	dw := &diskWatch{src: src, stop: make(chan struct{}), done: make(chan struct{})}
	if err := unix.Pipe2(dw.wake[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		_ = src.close()
		return fmt.Errorf("watch %s: %w", id, err)
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		_ = src.close()
		closePipe(dw.wake)
		return fmt.Errorf("watch %s: the watcher is closed", id)
	}
	w.disks[id] = dw
	w.mu.Unlock()
	go w.run(id, src, dw)
	return nil
}

// Alive says whether a disk is watched and its watch still hears it (specs.md §15.1). A watch ends by itself when
// its source fails, which it tells with an overflow. And it goes deaf without a word when its disk is unmounted: the
// kernel drops the marks with the filesystem, and a disk mounted there again is another filesystem to it, which
// nothing listens to. Whoever keeps a disk watched asks, and watches it again.
func (w *Watcher) Alive(id string) bool {
	w.mu.Lock()
	dw := w.disks[id]
	w.mu.Unlock()
	if dw == nil {
		return false
	}
	select {
	case <-dw.done:
		return false
	default:
	}
	return dw.src.alive()
}

// Ended gives what ended the watch of a disk by itself, the error of its source, as a folder it could not mark; nil for
// a disk that is not watched, for a watch that still reads, and for one that went deaf without a word (Alive).
func (w *Watcher) Ended(id string) error {
	w.mu.Lock()
	dw := w.disks[id]
	w.mu.Unlock()
	if dw == nil {
		return nil
	}
	select {
	case <-dw.done:
		return dw.err
	default:
		return nil
	}
}

// marked says whether a fanotify group still holds a mark, from the head of what the kernel lists of it. It says
// true when that cannot be read: nothing then says that the marks went.
func marked(group int) bool {
	fd, err := unix.Open("/proc/self/fdinfo/"+strconv.Itoa(group), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return true
	}
	defer func() { _ = unix.Close(fd) }()
	// The descriptor's own lines, the group's, then one line a mark: the first mark is within the first lines,
	// however many follow.
	head, err := readHead(fd, 4096)
	if err != nil {
		return true
	}
	return hasMarks(head)
}

// readHead gives the first bytes a descriptor reads, size of them at most.
func readHead(fd, size int) ([]byte, error) {
	buf := make([]byte, size)
	n := 0
	for n < len(buf) {
		got, err := unix.Read(fd, buf[n:])
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case err != nil:
			return nil, err
		}
		if got <= 0 {
			break
		}
		n += got
	}
	return buf[:n], nil
}

// hasMarks says whether what /proc/self/fdinfo lists of a fanotify group names a mark: a line of fanotify's that is
// not the group's own, "fanotify flags:". A mark on an inode, a mount or a filesystem each has such a line.
func hasMarks(fdinfo []byte) bool {
	for line := range bytes.SplitSeq(fdinfo, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("fanotify ")) && !bytes.HasPrefix(line, []byte("fanotify flags:")) {
			return true
		}
	}
	return false
}

// openBelow opens the folder at a logical path below a root, one name at a time and following no symbolic link, and
// gives it only when it is on the mount the root was watched on. A folder that appears is opened some time after its
// event: by its path, with a folder above it traded for a link meanwhile, it would be a folder anywhere on the
// machine, watched and listed as one of the library's (specs.md §15.1).
func openBelow(root, at string, mountID uint64) (fsx.Dir, error) {
	dir, err := fsx.OpenDir(root)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	for name := range strings.SplitSeq(at, "/") {
		sub, err := dir.OpenDir(name)
		_ = dir.Close()
		if err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		dir = sub
	}
	info, err := dir.Info()
	if err != nil {
		_ = dir.Close()
		return nil, fmt.Errorf("%w", err)
	}
	if info.MountID != mountID {
		_ = dir.Close()
		return nil, fmt.Errorf("%q is on another mount than its root", at)
	}
	return dir, nil
}

// sameRoot says whether the folder at a root's path is still the one a source put its first watch on. A root
// removed and made again, or renamed away for another, leaves the watches on the folder that went.
func sameRoot(root string, dev, ino uint64) bool {
	dir, err := fsx.OpenDir(root)
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Info()
	return err == nil && info.Dev == dev && info.Ino == ino
}

// Stop stops watching a disk, if it was watched.
func (w *Watcher) Stop(id string) {
	w.mu.Lock()
	dw := w.disks[id]
	delete(w.disks, id)
	w.mu.Unlock()
	if dw != nil {
		dw.halt()
	}
}

// Close stops every watch. Events stops being written to, and is never closed.
func (w *Watcher) Close() {
	w.mu.Lock()
	w.closed = true
	all := w.disks
	w.disks = map[string]*diskWatch{}
	w.mu.Unlock()
	for _, dw := range all {
		dw.halt()
	}
}

func (dw *diskWatch) halt() {
	dw.stopped.Do(func() {
		close(dw.stop)
		_, _ = unix.Write(dw.wake[1], []byte{0})
	})
	<-dw.done
}

func closePipe(p [2]int) {
	_ = unix.Close(p[0])
	_ = unix.Close(p[1])
}

// run reads a disk's events until it is stopped. An error of the source is an overflow: the disk is looked at
// whole, and its watch ends.
func (w *Watcher) run(disk string, src source, dw *diskWatch) {
	defer close(dw.done)
	defer closePipe(dw.wake)
	defer func() { _ = src.close() }()
	buf := make([]byte, 64<<10)
	fds := []unix.PollFd{{Fd: int32(src.fd()), Events: unix.POLLIN}, {Fd: int32(dw.wake[0]), Events: unix.POLLIN}}
	for {
		if _, err := unix.Poll(fds, -1); errors.Is(err, unix.EINTR) {
			// A signal interrupted the wait, not the source: wait again, asking the source nothing.
			continue
		} else if err != nil {
			dw.err = fmt.Errorf("poll: %w", err)
			w.send(dw, Event{Disk: disk, Kind: KindOverflow, Origin: OriginUnknown, AtNS: w.now()})
			return
		}
		select {
		case <-dw.stop:
			return
		default:
		}
		changes, pids, err := src.drain(buf)
		for i, c := range changes {
			e := Event{Disk: disk, Path: c.path, Folder: c.folder, Kind: c.kind, Origin: OriginUnknown, AtNS: w.now()}
			if c.kind != KindOverflow && pids != nil {
				e.Origin = w.origin(int(pids[i]))
			}
			if !w.send(dw, e) {
				return
			}
		}
		if err != nil {
			dw.err = err
			w.send(dw, Event{Disk: disk, Kind: KindOverflow, Origin: OriginUnknown, AtNS: w.now()})
			return
		}
	}
}

func (w *Watcher) send(dw *diskWatch, e Event) bool {
	select {
	case w.events <- e:
		return true
	case <-dw.stop:
		return false
	}
}

func (w *Watcher) now() int64 {
	return w.opt.Now()
}

// origin tells who made an event, from the process behind it (specs.md §15.1). What a process is changes only
// when its number is used again, so the answer is kept for originKept.
func (w *Watcher) origin(pid int) string {
	if pid <= 0 {
		return OriginUnknown
	}
	if pid == w.self {
		return OriginAtoll
	}
	now := w.now()
	w.mu.Lock()
	known, ok := w.origins[pid]
	viewMount := w.opt.ViewMount
	w.mu.Unlock()
	if ok && now-known.atNS < originKept.Nanoseconds() && now >= known.atNS {
		return known.origin
	}
	// What /proc says of the process: the account it runs as, which only a process that may change accounts changes,
	// then its executable, where /proc lets this process read it. A process gone before it is read, as a user's command,
	// a mv or a cp, mostly is by then, is a user's: that reading loses nothing, as a user's change wakes a pass.
	o := OriginUser
	if w.ofAtollsAccounts(pid) {
		exe, readable := procExe(pid)
		switch {
		case readable && w.exe != "" && exe == w.exe && servesAtollView(pid):
			// Atoll's own view writes on a user's behalf: what it does is a user's change, as through mergerfs (specs.md
			// §15.1, §21.2).
			o = OriginView
		case readable && w.exe != "" && exe == w.exe:
			o = OriginAtoll
		case viewMount != "" && procName(pid, exe, readable) == "mergerfs" && servesView(pid, viewMount):
			o = OriginView
		}
	}
	w.mu.Lock()
	if len(w.origins) > 1024 {
		w.origins = map[int]originSeen{}
	}
	w.origins[pid] = originSeen{origin: o, atNS: now}
	w.mu.Unlock()
	return o
}

// exeReplaced is what the kernel adds to the name of an executable removed or replaced on disk since the process that
// runs it started, as an upgrade leaves the daemon's and the view's.
const exeReplaced = " (deleted)"

// procExe gives the path of the executable a process runs, as /proc names it, whether or not that file was replaced
// since. readable is false when it cannot be read: the process is gone, or another account's, whose executable only a
// process that may trace it reads (ptrace(2), PTRACE_MODE_READ), as the daemon, of the account atoll, does not read
// root's mergerfs.
func procExe(pid int) (exe string, readable bool) {
	target, err := fsx.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return "", false
	}
	return strings.TrimSuffix(target, exeReplaced), true
}

// procName gives the name of the program a process runs: its executable's, when it could be read, and otherwise the
// name it gives itself, its comm, which every account may read, for a process /proc does not let this one trace: of
// an account the caller already took as one of Atoll's, root's or its own. "" when neither can be read.
func procName(pid int, exe string, readable bool) string {
	if readable {
		return path.Base(exe)
	}
	comm, err := fsx.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(comm))
}

// ofAtollsAccounts says whether a process runs as one of the accounts that may be the view's or Atoll's own: its real
// account, which a process changes only with CAP_SETUID, and which mergerfs keeps while a thread of its acts as its
// caller (conformance/vectors/proc_status.json). No when /proc cannot say.
func (w *Watcher) ofAtollsAccounts(pid int) bool {
	data, err := fsx.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return false
	}
	st, err := view.ParseProcStatus(data)
	return err == nil && slices.Contains(w.opt.Accounts, st.UID)
}

// servesView says whether a process is mergerfs with the view's mount point among its arguments.
// servesAtollView says whether a process of Atoll's own executable is atoll mount, which serves Atoll's own view.
func servesAtollView(pid int) bool {
	cmdline, err := fsx.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return false
	}
	return IsMountCommand(cmdline)
}

// IsMountCommand says whether a command line, as /proc gives it, runs atoll mount: its command after --config, if any.
func IsMountCommand(cmdline []byte) bool {
	args := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
	if len(args) < 2 {
		return false
	}
	args = args[1:]
	switch {
	case args[0] == "--config" && len(args) > 2:
		args = args[2:]
	case strings.HasPrefix(args[0], "--config="):
		args = args[1:]
	}
	return len(args) > 0 && args[0] == "mount"
}

func servesView(pid int, mount string) bool {
	cmdline, err := fsx.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return false
	}
	mount = path.Clean(mount)
	for _, arg := range bytes.Split(cmdline, []byte{0}) {
		if a := string(arg); a != "" && path.Clean(a) == mount {
			return true
		}
	}
	return false
}

// openSource watches a disk's root the first way that works: a filesystem mark, a mark per folder, inotify.
func openSource(ctx context.Context, root string, inotifyOnly bool, opened func(string), limits Limits) (source, string, error) {
	if !inotifyOnly {
		src, err := openFilesystem(root)
		if err == nil {
			return src, HowFilesystem, nil
		}
		folders, err := openFolders(ctx, root, limits)
		if err == nil {
			folders.opened = opened
			return folders, HowFolders, nil
		}
	}
	src, err := openInotify(ctx, root, limits)
	if err != nil {
		return nil, "", err
	}
	src.opened = opened
	return src, HowInotify, nil
}

// filesystemSource is one fanotify mark on the filesystem that holds the root, which reports every name with
// its folder's handle. It holds no descriptor of the disk between two events: one would keep the disk from
// being unmounted.
type filesystemSource struct {
	group int
	root  string
	// openHandle stands in for open_by_handle_at, which needs a privilege a test has not; nil for the kernel's.
	openHandle func(mountFD int, handle unix.FileHandle, flags int) (int, error)
}

func openFilesystem(root string) (*filesystemSource, error) {
	group, err := unix.FanotifyInit(fanCloexec|fanNonblock|fanReportDFIDName|fanReportFID|fanReportTargetFID, unix.O_RDONLY|unix.O_LARGEFILE|unix.O_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("fanotify: %w", err)
	}
	if err := unix.FanotifyMark(group, fanMarkAdd|fanMarkFilesystem, fsMask, unix.AT_FDCWD, root); err != nil {
		_ = unix.Close(group)
		return nil, fmt.Errorf("fanotify mark %s: %w", root, err)
	}
	return &filesystemSource{group: group, root: path.Clean(root)}, nil
}

func (s *filesystemSource) fd() int { return s.group }

// alive: the mark is on the filesystem, and goes with it when it is unmounted.
func (s *filesystemSource) alive() bool { return marked(s.group) }

func (s *filesystemSource) close() error {
	return unix.Close(s.group)
}

func (s *filesystemSource) drain(buf []byte) ([]change, []int32, error) {
	var out []change
	var pids []int32
	for {
		records, err := readFanotify(s.group, buf)
		if errors.Is(err, unix.EAGAIN) {
			return out, pids, nil
		}
		for i := range records {
			for _, c := range fanChanges(&records[i], s.resolve) {
				out, pids = append(out, c), append(pids, records[i].pid)
			}
		}
		if err != nil {
			return out, pids, err
		}
	}
}

// resolve finds where a handle leads now, through the folder's handle, opening the root for that alone. A root
// that is now another filesystem's opens no handle of this one.
func (s *filesystemSource) resolve(info *fanInfo) (string, place) {
	// Not O_PATH: open_by_handle_at refuses one as the descriptor of the filesystem.
	mountFD, err := unix.Open(s.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", unknown
	}
	open := s.openHandle
	if open == nil {
		open = unix.OpenByHandleAt
	}
	fd, err := open(mountFD, unix.NewFileHandle(info.handleType, info.handle), unix.O_PATH|unix.O_CLOEXEC)
	_ = unix.Close(mountFD)
	if err != nil {
		return "", unknown
	}
	defer func() { _ = unix.Close(fd) }()
	dir, err := fsx.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil || strings.HasSuffix(dir, " (deleted)") {
		return "", unknown
	}
	return below(s.root, dir, info.name)
}

// readFanotify reads once, closes the descriptors events carry, and gives the records. EAGAIN says nothing
// waits.
func readFanotify(group int, buf []byte) ([]fanRecord, error) {
	n, err := unix.Read(group, buf)
	switch {
	case errors.Is(err, unix.EINTR):
		return nil, nil
	case err != nil:
		return nil, err
	case n <= 0:
		return nil, unix.EAGAIN
	}
	records, err := parseFanotify(buf[:n])
	for i := range records {
		if records[i].fd >= 0 {
			_ = unix.Close(int(records[i].fd))
		}
	}
	if err != nil {
		// What could not be read is lost: the disk is looked at whole.
		records = append(records, fanRecord{mask: fanQOverflow})
	}
	return records, nil
}

// foldersSource is one fanotify mark per folder below the root, for a filesystem that refuses a filesystem
// mark: ntfs-3g and lowntfs-3g, whose fsid is 0 (docs/research/watcher.md).
type foldersSource struct {
	group   int
	root    string
	mountID uint64
	// rootDev and rootIno are the root's folder as it was marked.
	rootDev, rootIno uint64
	tree             *folderTree[string]
	// opened is WatcherOptions.Opened.
	opened func(path string)
	// marker marks the folders below one, as far as the disk's walks go (specs.md §15.8).
	marker *treeMarker[string]
	// failed is what kept a folder that arrived, or one below it, from being marked: the watch ends (unwatched).
	failed error
}

func openFolders(ctx context.Context, root string, limits Limits) (*foldersSource, error) {
	group, err := unix.FanotifyInit(fanCloexec|fanNonblock|fanUnlimitedMarks|fanReportDFIDName|fanReportFID, unix.O_RDONLY|unix.O_LARGEFILE|unix.O_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("fanotify: %w", err)
	}
	s := &foldersSource{group: group, root: path.Clean(root)}
	dir, err := fsx.OpenDir(root)
	if err != nil {
		_ = unix.Close(group)
		return nil, fmt.Errorf("%w", err)
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Info()
	if err != nil {
		_ = unix.Close(group)
		return nil, fmt.Errorf("%w", err)
	}
	s.mountID, s.rootDev, s.rootIno = info.MountID, info.Dev, info.Ino
	key, err := s.mark(dir)
	if err != nil {
		_ = unix.Close(group)
		return nil, err
	}
	s.tree = newFolderTree(key)
	s.marker = &treeMarker[string]{root: s.root, mountID: s.mountID, limits: limits, tree: s.tree, mark: s.mark}
	if err := s.marker.all(ctx, dir, s.tree.root, "", nil); err != nil {
		_ = unix.Close(group)
		return nil, err
	}
	return s, nil
}

// mark puts a mark on a folder, and gives its handle's key.
func (s *foldersSource) mark(dir fsx.Dir) (string, error) {
	fd, err := fsx.Descriptor(dir)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	if err := unix.FanotifyMark(s.group, fanMarkAdd, foldersMask, fd, ""); err != nil {
		return "", fmt.Errorf("fanotify mark: %w", err)
	}
	h, _, err := unix.NameToHandleAt(fd, "", unix.AT_EMPTY_PATH)
	if err != nil {
		return "", fmt.Errorf("handle: %w", err)
	}
	return handleKey(h.Type(), h.Bytes()), nil
}

// treeMarker marks, or watches, every folder below one, but those of another mount, for a watch folder by folder, and
// with found also lists what it finds there, at paths below prefix. It goes no further than the disk's walks: a folder
// whose path is past limits is not marked, as no walk reads it (specs.md §15.8). It holds two descriptors for each
// level it is below; with limits.MaxOpen, it holds them for half that many levels at most, and marks what is deeper
// once those above are let go, opening each such folder again from the root, one name at a time.
type treeMarker[K comparable] struct {
	root    string
	mountID uint64
	limits  Limits
	tree    *folderTree[K]
	// mark puts the mark or the watch on a folder, and gives the key the kernel names it with.
	mark  func(fsx.Dir) (K, error)
	later []laterFolder[K]
}

// laterFolder is a folder a treeMarker marks once those above it are let go.
type laterFolder[K comparable] struct {
	parent     *folderNode[K]
	name, path string
}

// all marks every folder below one, and then those it left for later.
func (m *treeMarker[K]) all(ctx context.Context, dir fsx.Dir, node *folderNode[K], prefix string, found *[]change) error {
	if err := m.below(ctx, dir, node, prefix, found, 0); err != nil {
		m.later = nil
		return err
	}
	for len(m.later) > 0 {
		l := m.later[len(m.later)-1]
		m.later = m.later[:len(m.later)-1]
		sub, err := openBelow(m.root, l.path, m.mountID)
		if err != nil {
			// Gone, or no longer a folder of the root's mount: nothing to mark there.
			continue
		}
		key, err := m.mark(sub)
		if err == nil {
			err = m.below(ctx, sub, m.tree.add(l.parent, l.name, key), l.path, found, 0)
		}
		_ = sub.Close()
		if err != nil {
			m.later = nil
			return err
		}
	}
	return nil
}

// arrive marks a folder that arrived at a path, which its caller holds open, with everything below it, and gives what
// it holds, as it may have been filled before its mark. Its error is what ends the watch (unwatched).
func (m *treeMarker[K]) arrive(sub fsx.Dir, parent *folderNode[K], name, at string) ([]change, error) {
	key, err := m.mark(sub)
	if err != nil {
		return nil, unwatched(at, err)
	}
	var found []change
	err = m.all(context.Background(), sub, m.tree.add(parent, name, key), at, &found)
	return found, unwatched(at, err)
}

// unwatched gives what ends a watch folder by folder for a folder that arrived at a path and could not be marked or
// watched, itself or one below it, as when the kernel has no watch left to give (ENOSPC of
// fs.inotify.max_user_watches), no descriptor (EMFILE), or the disk fails: nothing would hear what happens there,
// while its disk counts as watched. It is an error of the watcher, which ends the watch with an overflow (specs.md
// §15.1; the review of 2026-12-09): the daemon watches the disk again at its next mount check, or finds that it
// cannot, says so, and leaves the disk to the passes. Nil for a folder that went in the meantime, of which there is
// nothing to hear: listed once it is gone, a folder answers ENOENT, or ESTALE through FUSE.
func unwatched(at string, err error) error {
	if err == nil || errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ESTALE) {
		return nil
	}
	return fmt.Errorf("the folder %q is not watched: %w", at, err)
}

// errOverflowed is what ends a watch folder by folder whose queue overflowed, or lost a record another way: a folder
// made meanwhile has no mark or watch, and nothing tells its source of it, the walk the overflow asks for recording
// it in the catalog alone. What is written into it later would be heard by nothing while its disk counts as
// watched, until the next whole walk, maintenance.rescan_every later. So the watch ends, as for a folder it could
// not mark (unwatched), and the daemon watches the disk again at its next mount check, every folder marked from
// the root (specs.md §15.1; the maintainer, 2026-12-10). A filesystem mark has no folder to mark, and goes on.
var errOverflowed = errors.New("its queue overflowed, and a folder made meanwhile is not watched")

// overflowed gives what ends a watch folder by folder once its queue overflowed: failed, with errOverflowed once.
func overflowed(failed error) error {
	if errors.Is(failed, errOverflowed) {
		return failed
	}
	return errors.Join(failed, errOverflowed)
}

// below marks the folders below one it holds open, depth levels below the last folder it opened from the root.
func (m *treeMarker[K]) below(ctx context.Context, dir fsx.Dir, node *folderNode[K], prefix string, found *[]change, depth int) error {
	return eachEntry(ctx, dir, m.mountID, prefix, found, m.limits, func(listing fsx.Dir, name, path string) error {
		if m.limits.MaxOpen > 0 && 2*(depth+1) >= m.limits.MaxOpen {
			m.later = append(m.later, laterFolder[K]{parent: node, name: name, path: path})
			return nil
		}
		sub, err := listing.OpenDir(name)
		if err != nil {
			return nil //nolint:nilerr // gone in the meantime, as a name that cannot be looked at is
		}
		defer func() { _ = sub.Close() }()
		key, err := m.mark(sub)
		if err != nil {
			return err
		}
		return m.below(ctx, sub, m.tree.add(node, name, key), path, found, depth+1)
	})
}

// eachEntry calls fn on each folder of a folder its caller marked, with the descriptor it lists it through, but those
// of another mount and those past limits, and, with found, lists every name there as created: what a folder held
// before its mark came is known only so (specs.md §15.1). A name that went in the meantime is skipped.
func eachEntry(ctx context.Context, marked fsx.Dir, mountID uint64, prefix string, found *[]change, limits Limits,
	fn func(listing fsx.Dir, name, path string) error,
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("watch: %w", err)
	}
	// The folder is listed through a descriptor opened once it is marked, never through the one the mark went on:
	// btrfs lists a folder as it was when the descriptor was opened, so a file made between that open and the mark
	// came neither in the listing nor as an event.
	dir, err := marked.OpenDir(".")
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Names()
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	for _, name := range names {
		st, err := dir.Stat(name)
		if err != nil {
			continue
		}
		path := join(prefix, name)
		if found != nil {
			*found = append(*found, change{path: path, folder: st.Kind == fsx.KindDir, kind: KindCreated})
		}
		if st.Kind != fsx.KindDir || st.MountID != mountID || !limits.Fits(path) {
			continue
		}
		if err := fn(dir, name, path); err != nil {
			return err
		}
	}
	return nil
}

func (s *foldersSource) fd() int { return s.group }

// alive: the marks are on the folders, and go with their filesystem when it is unmounted; and the root is still the
// folder that was marked first.
func (s *foldersSource) alive() bool {
	return marked(s.group) && sameRoot(s.root, s.rootDev, s.rootIno)
}

func (s *foldersSource) close() error { return unix.Close(s.group) }

func (s *foldersSource) drain(buf []byte) ([]change, []int32, error) {
	var out []change
	var pids []int32
	for {
		records, err := readFanotify(s.group, buf)
		if errors.Is(err, unix.EAGAIN) {
			return out, pids, s.failed
		}
		for i := range records {
			r := &records[i]
			if r.mask&fanQOverflow != 0 {
				s.failed = overflowed(s.failed)
			}
			for _, c := range fanChanges(r, s.resolve) {
				out, pids = append(out, c), append(pids, r.pid)
			}
			// What a listing found has no process.
			for _, c := range s.follow(r) {
				out, pids = append(out, c), append(pids, 0)
			}
		}
		if err != nil {
			return out, pids, err
		}
	}
}

// resolve finds a name's path from the folder its handle names, as the tree knows it.
func (s *foldersSource) resolve(info *fanInfo) (string, place) {
	node := s.tree.nodes[handleKey(info.handleType, info.handle)]
	if node == nil {
		return "", unknown
	}
	dir, ok := node.path()
	if !ok {
		return "", outside
	}
	return join(dir, info.name), inside
}

// follow keeps the tree as the folders move: one that leaves is detached, one that arrives is attached again
// or, new, marked with everything below it, which it lists, as it may have been filled before its mark.
func (s *foldersSource) follow(r *fanRecord) []change {
	if r.mask&fanOnDir == 0 {
		return nil
	}
	var found []change
	for i := range r.infos {
		info := &r.infos[i]
		if info.kind != infoDFIDName || info.name == "" || info.name == "." {
			continue
		}
		parent := s.tree.nodes[handleKey(info.handleType, info.handle)]
		if parent == nil {
			continue
		}
		switch {
		case r.mask&(fanMovedFrom|fanDelete) != 0:
			if n := s.tree.detach(parent, info.name); n != nil && r.mask&fanDelete != 0 {
				s.tree.remove(n)
			}
		case r.mask&(fanMovedTo|fanCreate) != 0:
			found = append(found, s.arrive(parent, info.name)...)
		}
	}
	return found
}

// arrive takes a folder that appeared below a marked one, and gives what it holds.
func (s *foldersSource) arrive(parent *folderNode[string], name string) []change {
	dirPath, ok := parent.path()
	if !ok {
		return nil
	}
	at := join(dirPath, name)
	if !s.marker.limits.Fits(at) {
		// Past what the disk's walks read: nothing to mark there (specs.md §15.8).
		return nil
	}
	sub, err := openBelow(s.root, at, s.mountID)
	if err != nil {
		return nil
	}
	defer func() { _ = sub.Close() }()
	if s.opened != nil {
		s.opened(at)
	}
	fd, err := fsx.Descriptor(sub)
	if err != nil {
		s.failed = errors.Join(s.failed, unwatched(at, err))
		return nil
	}
	h, _, err := unix.NameToHandleAt(fd, "", unix.AT_EMPTY_PATH)
	if err != nil {
		s.failed = errors.Join(s.failed, unwatched(at, err))
		return nil
	}
	if n := s.tree.nodes[handleKey(h.Type(), h.Bytes())]; n != nil {
		s.tree.attach(n, parent, name)
		return nil
	}
	found, err := s.marker.arrive(sub, parent, name, at)
	s.failed = errors.Join(s.failed, err)
	return found
}
