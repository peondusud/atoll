package ops

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// What can become of a write to a disk (specs.md §17.1).
var (
	// ErrDiskLost says that the disk cannot be relied on any more, and that the operation stays
	// planned: only a reprise can tell where the file is (invariant 4).
	ErrDiskLost = errors.New("the disk cannot be relied on")
	// ErrNameRefused says that the driver refuses the name, and that nothing moved.
	ErrNameRefused = errors.New("the driver refuses this name")
	// ErrPathTaken says that something is at the target, and that nothing moved.
	ErrPathTaken = errors.New("the path is taken")
	// ErrGone says that the name no longer holds the file it held, and that nothing moved.
	ErrGone = errors.New("the name no longer holds that file")
	// ErrOtherMount says that a folder on the way is another mount, which no check confirmed.
	ErrOtherMount = errors.New("another mount on the way")
	// ErrNotItsPart says that the file at the name of a part a copy would resume cannot be told from one another account
	// put there, and that nothing was written to it (specs.md §14).
	ErrNotItsPart = errors.New("the file at the part's name may not be the part")
	// ErrNamesDisagree says that a name leads to a file whose record no longer holds it, so that unlink
	// cannot remove it: only a repair of the volume can say which name is the file's (specs.md §17.2).
	ErrNamesDisagree = errors.New("a name and its file's record disagree: the volume needs a repair")
	// ErrExchangedBack says that an exchange of two names took a file that is no copy of it, and that the two names
	// were exchanged back and synced, each holding again what it held before: neither rename happened (specs.md §15.12).
	// A swap through tmp/ says it too once it put back what a user's change between its steps left (SwapThroughTmp).
	ErrExchangedBack = errors.New("the exchange took a file that is no copy of it, and was exchanged back")
)

// Disk is a disk open for writing, through a handle on its top, which a mount check found to be the
// disk it should be (invariant 3).
type Disk struct {
	ID      string
	config  *config.Disk
	machine disks.Machine
	top     fsx.Dir
	mountID uint64
	dev     uint64
	ino     uint64
	// precision is how finely the disk holds a time (specs.md §9), 0 when unknown, which compares exactly.
	precision int64
	// own holds, by inode, the files whose link of the guard leads to it, nil until the links folder is read
	// (specs.md §17). Copies at once share a handle, so ownMu guards it (§14).
	own   map[uint64][]int64
	ownMu sync.Mutex
	// driver is the type the mount table gives an NTFS disk's mount when it was opened, "" for another disk or when
	// the table has no entry: it says what EINVAL from a rename means (specs.md §17.1), and whether a link moves its
	// file's modification time (§17, §22).
	driver string
	putBy  func(path, fileKey string) bool
}

func (d *Disk) LeaveWhatIsPutBy(by func(path, fileKey string) bool) {
	d.putBy = by
}

func (d *Disk) isPutBy(path string, at fsx.Dir, name string) bool {
	if d.putBy == nil {
		return false
	}
	st, err := at.Stat(name)
	return err == nil && st.Kind == fsx.KindFile && d.putBy(path, strconv.FormatUint(st.Ino, 10))
}

// Open opens the top of a disk, which holds a time to precisionNS. The caller confirms it afterwards, then calls
// Verify, so that what was confirmed is what the handle leads to (specs.md §10). An NTFS disk also has its mount's type
// read, as two of its drivers answer a rename and a link otherwise (§17.1).
func Open(m disks.Machine, d *config.Disk, precisionNS int64) (*Disk, error) {
	top, err := m.OpenTop(d.Mount)
	if err != nil {
		return nil, fmt.Errorf("disk %q: %w", d.ID, err)
	}
	info, err := top.Info()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("disk %q: %w", d.ID, err), top.Close())
	}
	driver := ""
	if d.FS == names.NTFS {
		if seen := m.Mount(d.Mount); seen.Entry != nil {
			driver = seen.Entry.FSType
		}
	}
	return &Disk{ID: d.ID, config: d, machine: m, top: top, mountID: info.MountID, dev: info.Dev, ino: info.Ino, precision: precisionNS,
		driver: driver}, nil
}

// LinkMovesTimes says whether a link made on the disk sets every time of its file to now, its modification time
// included, as the type ntfs does, measured (specs.md §22): ntfs3 and the others move the change time alone.
func (d *Disk) LinkMovesTimes() bool {
	return disks.LinkMovesTimes(d.driver)
}

// Leaves says whether a path of the disk, below its root or in its trash, is one Atoll leaves as it is: the disk was
// mounted with the type ntfs when it was opened, and a component of the path holds a wildcard character, which that
// driver cannot take out of its folder, by a rename or an unlink, without setting its whole volume read-only (measured,
// specs.md §15.8, §22). Such a copy is never moved, sent to the trash or written to; it may be read, the source of a
// copy to a disk that takes its name.
func (d *Disk) Leaves(path string) bool {
	return disks.LeavesWildcards(d.driver) && names.HoldsWildcard(path)
}

// refuseLeft refuses an operation that would move or remove a name the disk leaves as it is, before anything is asked
// of the disk: the name refused, and nothing moved.
func (d *Disk) refuseLeft(paths ...string) error {
	for _, path := range paths {
		if d.Leaves(path) {
			return fmt.Errorf("%w: %q holds a wildcard character, which the type ntfs cannot move or remove without setting its volume read-only", ErrNameRefused, path)
		}
	}
	return nil
}

// lacksNoReplace says whether the disk was mounted, when it was opened, by a driver that refuses renameat2 with
// RENAME_NOREPLACE whatever the name, as ntfs-3g and lowntfs-3g (specs.md §17.1).
func (d *Disk) lacksNoReplace() bool {
	return disks.LacksNoReplace(d.driver)
}

// renameTells says whether EINVAL from renameat2 with RENAME_NOREPLACE is a name the driver refuses, so that neither
// link nor a plain rename is tried (specs.md §17.1).
func (d *Disk) renameTells(err error) bool {
	return disks.RenameTellsNames(d.driver) && fsx.IsNameRefused(err)
}

// Close lets go of the disk.
func (d *Disk) Close() {
	// A folder whose close failing says nothing: what must be durable was synced.
	_ = d.top.Close()
}

// Verify checks that the mount path leads to this handle's mount, device and folder (specs.md §10).
// It asks the cache, so it wakes nothing.
func (d *Disk) Verify() error {
	info, err := fsx.StatPath(d.config.Mount)
	if err != nil {
		return lost(err)
	}
	if info.MountID != d.mountID || info.Dev != d.dev || info.Ino != d.ino {
		return fmt.Errorf("%w: another mount is at %q", ErrDiskLost, d.config.Mount)
	}
	return nil
}

func lost(err error) error {
	return fmt.Errorf("%w: %w", ErrDiskLost, err)
}

// syncEntry makes durable what a file or folder that was moved records of its own names, before its folder
// is synced: on NTFS it holds them in its own record, which ntfs3 leaves unwritten when only the folder is
// synced (measured, specs.md §17.1). A failed fsync is a disk lost, as any is. A name that no longer leads
// to it has nothing of this operation's to sync, and one Atoll may not open keeps its folder's sync alone.
func syncEntry(dir fsx.Dir, name string) error {
	err := dir.SyncEntry(name)
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, fsx.ErrNotOpened):
		return lost(err)
	case fsx.IsUnreadableName(err):
		return nil
	case fsx.IsDenied(err):
		slog.Warn("a moved file cannot be opened to sync it: only its folder is synced", "name", name, "error", err)
		return nil
	default:
		return classify(err)
	}
}

// classify keeps what says the disk is gone apart from what says only this write failed.
func classify(err error) error {
	if fsx.IsDiskLost(err) {
		return lost(err)
	}
	return err
}

func components(paths ...string) []string {
	var out []string
	for _, p := range paths {
		out = append(out, strings.Split(p, "/")...)
	}
	return out
}

func (d *Disk) rootPlace(logical string) []string {
	return components(d.config.Root, logical)
}

func (d *Disk) trashPlace(trashPath string) []string {
	return components(d.config.Workdir, layout.TrashFolder, trashPath)
}

// folder is an open folder, with what it took to reach it.
type folder struct {
	fsx.Dir
	opened []fsx.Dir
	// made says that the walk to it made it, where the disk lacked it: a user's walk alone says so (userParent).
	made bool
}

func (f *folder) close() {
	for _, d := range f.opened {
		// A folder whose close failing says nothing: what must be durable was synced.
		_ = d.Close()
	}
}

// sameMount refuses a folder on another mount, as a walk does not enter one (specs.md §15.10): no
// check confirmed it, and what it holds is on another disk.
func (d *Disk) sameMount(dir fsx.Dir) error {
	info, err := dir.Info()
	if err != nil {
		return classify(err)
	}
	if info.MountID != d.mountID {
		return ErrOtherMount
	}
	return nil
}

// open reaches a folder through handles, so that no symlink is followed on the way.
func (d *Disk) open(path []string) (*folder, error) {
	f := &folder{Dir: d.top}
	for _, name := range path {
		next, err := f.OpenDir(name)
		if err != nil {
			f.close()
			return nil, fmt.Errorf("open %q: %w", name, err)
		}
		f.opened = append(f.opened, next)
		f.Dir = next
		if err := d.sameMount(next); err != nil {
			f.close()
			return nil, err
		}
	}
	return f, nil
}

// standIn is what a folder Atoll makes in the trash takes of the folder it stands for, as a look at that one gave it
// (specs.md §17.1, step 3): its mode and owner, and, when dated, its modification time, once what goes in it is in
// place. A folder made up for one that went, or one that stands for no folder, has no time to take.
type standIn struct {
	fsx.Stat
	dated bool
}

// makeFolders reaches a folder of the trash, creating what is missing on the way, each with the
// mode and owner like gives for its level (specs.md §17.1). Each is durable before anything goes
// through it, and the folder it is made in takes the time like gives for that level then, as it
// holds what it was made for. It is never given a path below the root, whose folders are
// operations of their own.
func (d *Disk) makeFolders(path []string, like map[int]standIn) (*folder, error) {
	f := &folder{Dir: d.top}
	for i, name := range path {
		parent := f.Dir
		next, err := parent.OpenDir(name)
		if fsx.IsAbsent(err) {
			if err := d.makeFolder(parent, name, like, i); err != nil {
				f.close()
				return nil, err
			}
			next, err = parent.OpenDir(name)
		}
		if err != nil {
			f.close()
			return nil, classify(fmt.Errorf("open %q: %w", name, err))
		}
		f.opened = append(f.opened, next)
		f.Dir = next
		if err := d.sameMount(next); err != nil {
			f.close()
			return nil, err
		}
	}
	return f, nil
}

func (d *Disk) makeFolder(parent fsx.Dir, name string, like map[int]standIn, level int) error {
	st, known := like[level]
	var mode *fsx.Stat
	if known {
		mode = &st.Stat
	}
	err := parent.Mkdir(name, modeLike(mode))
	switch {
	case fsx.IsExisting(err):
		return nil
	case fsx.IsNameRefused(err):
		return fmt.Errorf("%w: %w", ErrNameRefused, err)
	case err != nil:
		return classify(err)
	}
	if known {
		if err := adopt(parent, name, &st.Stat); err != nil {
			return err
		}
	}
	// The new folder first: its own record holds its name, as a moved file's does (measured on ntfs3).
	if err := syncEntry(parent, name); err != nil {
		return err
	}
	// The folder it was made in holds what it was made for now, which moved its time: it takes that of the folder
	// it stands for, which the sync below makes durable (specs.md §17.1, step 3).
	if above, ok := like[level-1]; ok && above.dated {
		if err := restoreTime(parent, above.Mtime); err != nil {
			return err
		}
	}
	if err := parent.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// modeLike is the mode a new folder is made with: already the one it stands in for, so that a crash
// before adopt, or a driver that refuses adopt, leaves it private rather than open.
func modeLike(like *fsx.Stat) uint32 {
	if like != nil {
		return like.Mode
	}
	return FolderMode
}

// FolderMode is the mode of a folder made below the root that stands for none: open to read and to enter, as the
// library is, whatever the umask of the process that makes it (specs.md §15.12, step 3, §17.4). Atoll's own folders
// below the work folder are made with it too, less the umask, as they are not the library (§17.1, step 3).
const FolderMode = 0o755

// openUp gives a folder just made below the root that stands for none the permission bits of mode, through a handle
// on it: mkdir took off what the umask holds, and the units' 0027 left it 0750, closed to a media server running under
// another account, whose library lost what landed below it with nothing said (the maintainer, 2026-11-20). The setgid
// bit a parent passes on stays, as mkdir gives it whatever the umask, and so does the owner mkdir gave. As adopt does,
// it reaches the folder by its name without following a link, and leaves one that holds anything, as a folder just
// made holds nothing; a driver that refuses only leaves the folder as mkdir made it, and only a disk that is gone makes
// this matter.
func openUp(parent fsx.Dir, name string, mode uint32) error {
	err := setPerm(parent, name, mode)
	switch {
	case err == nil:
		return nil
	case fsx.IsDiskLost(err):
		return lost(err)
	default:
		slog.Warn("a new folder keeps the mode the umask left it", "name", name, "error", err)
		return nil
	}
}

// setPerm sets the permission bits of a folder just made, through a handle on it, and leaves the other bits as they
// are.
func setPerm(parent fsx.Dir, name string, mode uint32) error {
	dir, err := parent.OpenDir(name)
	if err != nil {
		return fmt.Errorf("open %q: %w", name, err)
	}
	defer func() { _ = dir.Close() }()
	held, err := dir.Names()
	switch {
	case err != nil:
		return fmt.Errorf("list %q: %w", name, err)
	case len(held) > 0:
		return fmt.Errorf("%q: %w", name, fsx.ErrNotNew)
	}
	st, err := dir.Info()
	if err != nil {
		return fmt.Errorf("look at %q: %w", name, err)
	}
	if st.Mode&0o777 == mode&0o777 {
		return nil
	}
	if err := dir.SetMode(st.Mode&^0o777 | mode&0o777); err != nil {
		return fmt.Errorf("give %q its mode: %w", name, err)
	}
	return nil
}

// adopt gives a new folder the mode and owner it stands in for, where the driver allows it. A driver
// that refuses only leaves a folder as Mkdir made it, and only a disk that is gone makes this matter.
func adopt(parent fsx.Dir, name string, like *fsx.Stat) error {
	err := parent.Adopt(name, like)
	switch {
	case err == nil:
		return nil
	case fsx.IsDiskLost(err):
		return lost(err)
	default:
		slog.Warn("a new folder keeps the default mode or owner", "name", name, "error", err)
		return nil
	}
}

// holds says whether a name holds the file an operation is about, by what is known of that file, and
// gives what it saw.
func holds(dir fsx.Dir, name string, is func(*fsx.Stat) bool) (fsx.Stat, error) {
	return holdsKind(dir, name, fsx.KindFile, is)
}

// holdsKind is holds for an entry of a kind: a symbolic link, which the view renames as it does a file (specs.md
// §21.2).
func holdsKind(dir fsx.Dir, name string, kind fsx.Kind, is func(*fsx.Stat) bool) (fsx.Stat, error) {
	st, err := dir.Stat(name)
	switch {
	case fsx.IsAbsent(err):
		return st, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return st, classify(err)
	case st.Kind != kind || !is(&st):
		return st, ErrGone
	}
	return st, nil
}

// byKey knows a file by its inode alone: Atoll's own names, or a file its caller looked at right before.
func byKey(fileKey string) func(*fsx.Stat) bool {
	return func(st *fsx.Stat) bool { return keyOf(st) == fileKey }
}

// byEntry knows the file of an entry of the trash, for a restore or a purge, by its inode, and by its size and its
// modification time where the entry records them (migration 0031), as the move to the trash knew it (specs.md §17.2).
func byEntry(op *Op) func(*fsx.Stat) bool {
	return func(st *fsx.Stat) bool {
		return keyOf(st) == op.FileKey && !entryChanged(op.EntrySize, op.EntryMtimeNS, st)
	}
}

// entryChanged says whether a file with an entry's inode has another size or modification time than the entry records,
// compared exactly, as both are its own disk's: a file that took the inode number of the entry gone, or the entry
// written since, which is not the entry (specs.md §17.2). An entry that records no modification time, from before
// migration 0031, of a link of the link guard or of the chunks of a repair, says nothing of it: by its inode alone.
func entryChanged(size, mtime sql.NullInt64, st *fsx.Stat) bool {
	if !mtime.Valid {
		return false
	}
	found := timeOf(st.Mtime)
	return !found.Valid || found.Int64 != mtime.Int64 || (size.Valid && st.Size != size.Int64)
}

// untouched knows a copy as a scan does, by what its row says (specs.md §15.10).
func untouched(row *catalog.KnownCopy) func(*fsx.Stat) bool {
	return func(st *fsx.Stat) bool {
		found, err := watch.FileFrom(row.Path, st)
		return err == nil && watch.Unchanged(&found, row)
	}
}

// linked knows a copy once link has moved its change time, so that only its inode, size and
// modification time can tell.
func linked(row *catalog.KnownCopy) func(*fsx.Stat) bool {
	return func(st *fsx.Stat) bool {
		found, err := watch.FileFrom(row.Path, st)
		if err != nil {
			return false
		}
		known := *row
		known.CtimeNS = sql.NullInt64{Int64: found.CtimeNS, Valid: true}
		return watch.Unchanged(&found, &known)
	}
}

// IsSameFile says whether a look is of the file a row speaks of (specs.md §15.1).
func IsSameFile(row *catalog.KnownCopy, st *fsx.Stat) bool {
	return st.Kind == fsx.KindFile && isSameAsRow(row, st)
}

// IsUntouched says whether a look found what a row says (specs.md §15.10).
func IsUntouched(row *catalog.KnownCopy, st *fsx.Stat) bool {
	return untouched(row)(st)
}

// TimeOf gives a change time as the catalog holds it, with nothing valid in it if it cannot.
func TimeOf(t fsx.Time) sql.NullInt64 {
	return timeOf(t)
}

// timeOf gives a change time as the catalog holds it, with nothing valid in it if it cannot.
func timeOf(t fsx.Time) sql.NullInt64 {
	ns, err := solver.TimeNS(t.Sec, t.Nsec)
	return sql.NullInt64{Int64: ns, Valid: err == nil}
}

func keyOf(st *fsx.Stat) string {
	return strconv.FormatUint(st.Ino, 10)
}

// stat looks at a name, and says whether it is there. Only an error that says it is not there means
// that: any other says nothing about it (invariant 4).
func (d *Disk) stat(path []string) (fsx.Stat, bool, error) {
	st, _, found, err := d.look(path, func(parent fsx.Dir, name string) (fsx.Stat, string, error) {
		st, err := parent.Stat(name)
		return st, "", err //nolint:wrapcheck // look classifies it
	})
	return st, found, err
}

// look looks at a path through at, given the folder that holds it and its last name.
func (d *Disk) look(path []string, at func(parent fsx.Dir, name string) (fsx.Stat, string, error)) (fsx.Stat, string, bool, error) {
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsAbsent(err):
		return fsx.Stat{}, "", false, nil
	case err != nil:
		return fsx.Stat{}, "", false, classify(err)
	}
	defer parent.close()
	st, target, err := at(parent, path[len(path)-1])
	switch {
	case fsx.IsAbsent(err):
		return fsx.Stat{}, "", false, nil
	case err != nil:
		return fsx.Stat{}, "", false, classify(err)
	}
	if err := d.withoutOwn(&st); err != nil {
		return fsx.Stat{}, "", false, err
	}
	return st, target, true, nil
}

// StatRoot looks at a logical path on this disk.
func (d *Disk) StatRoot(logical string) (fsx.Stat, bool, error) {
	return d.stat(d.rootPlace(logical))
}

// LookAt says what stands in the way of a logical path: whether something is there or a parent of
// it is not a folder, and which of its parent folders are missing, from the top (specs.md §17.4). On an NTFS disk, a
// name on the way that collides with another of its folder, or that is the short name of another entry, is refused
// before anything is written: ErrNameCollides, or ErrNameRefused (specs.md §15.7, §15.8). from is the path a rename to
// it leaves, "" for none: a case-only rename does not collide with its own old name.
func (d *Disk) LookAt(logical, from string) (taken bool, missing []string, err error) {
	parts := strings.Split(logical, "/")
	dir, err := d.open(components(d.config.Root))
	if err != nil {
		return false, nil, classify(err)
	}
	defer dir.close()
	for i, name := range parts {
		but := ""
		if i == len(parts)-1 {
			but = leftBy(from, logical, lastName(from))
		}
		if err := d.lookThrough(dir.Dir, name, but); err != nil {
			return false, nil, err
		}
		st, err := dir.Stat(name)
		switch {
		case fsx.IsAbsent(err):
			for j := i; j < len(parts)-1; j++ {
				missing = append(missing, strings.Join(parts[:j+1], "/"))
			}
			return false, missing, nil
		case err != nil:
			return false, nil, classify(err)
		case i == len(parts)-1 || st.Kind != fsx.KindDir:
			return true, nil, nil
		}
		next, err := dir.OpenDir(name)
		if err != nil {
			return false, nil, classify(err)
		}
		dir.opened = append(dir.opened, next)
		dir.Dir = next
		if err := d.sameMount(next); err != nil {
			return false, nil, err
		}
	}
	return false, nil, nil
}

// MakeRootFolder makes one folder below the root, for a restore, a copy or a rename, and keeps the time of the folder
// it lands in (specs.md §6.1, item 8). like is the folder it stands for, when there is one, whose mode and owner it
// takes; with none, it takes the mode FolderMode, whatever the umask, and keeps the owner mkdir gives it (§17.4). It
// says what it made. The root itself is never made: its absence is an error (invariant 3). keyed journals the folder's
// inode, right after the mkdir and before anything is given to it, so that a reprise can tell it from a folder someone
// else made at that name (specs.md §17.2, §17.4).
func (d *Disk) MakeRootFolder(logical string, like *fsx.Stat, keyed func(key string) error) (fsx.Stat, error) {
	d.machine.Checkpoint("mkdir-journaled")
	if err := d.Verify(); err != nil {
		return fsx.Stat{}, err
	}
	path := d.rootPlace(logical)
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsNotAFolder(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrPathTaken, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	defer parent.close()
	before, err := parent.Info()
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	name := path[len(path)-1]
	if err := d.refuseColliding(parent.Dir, name, ""); err != nil {
		return fsx.Stat{}, err
	}
	err = parent.Mkdir(name, modeLike(like))
	switch {
	case fsx.IsExisting(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrPathTaken, err)
	case fsx.IsNameRefused(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrNameRefused, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	d.machine.Checkpoint("mkdir-unkeyed")
	made, err := parent.Stat(name)
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	if err := keyed(keyOf(&made)); err != nil {
		return fsx.Stat{}, err
	}
	d.machine.Checkpoint("mkdir-made")
	if like != nil {
		err = adopt(parent, name, like)
	} else {
		err = openUp(parent, name, FolderMode)
	}
	if err != nil {
		return fsx.Stat{}, err
	}
	d.machine.Checkpoint("folder-made")
	if err := syncEntry(parent.Dir, name); err != nil {
		return fsx.Stat{}, err
	}
	if err := restoreTime(parent, before.Mtime); err != nil {
		return fsx.Stat{}, err
	}
	if err := parent.Sync(); err != nil {
		return fsx.Stat{}, lost(err)
	}
	st, err := parent.Stat(name)
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	return st, nil
}

// TrashFolderInfo looks at a folder of the trash, to make one like it.
func (d *Disk) TrashFolderInfo(trashPath string) (*fsx.Stat, error) {
	st, there, err := d.stat(d.trashPlace(trashPath))
	if err != nil {
		return nil, err
	}
	if !there || st.Kind != fsx.KindDir {
		return nil, nil //nolint:nilnil // no folder to be like is an answer
	}
	return &st, nil
}

// leaving says how a move lets go of its source's name on a disk whose driver has no RENAME_NOREPLACE, as ntfs-3g and
// lowntfs-3g (specs.md §17.1). The zero value, byLink, is a link, its syncs, a look at the source's name and an unlink of
// it: for a source of Atoll's own, in <workdir>/tmp/, trash/ or links/, where nothing else writes.
type leaving struct {
	// through is the id of the operation whose name in <workdir>/tmp/, <id>.part, the move goes through, for a source
	// below the root: a file a program saves at the source's name between a look and an unlink of that name would be
	// removed by it (moveThroughTmp).
	through int64
	// plain says that the target is a name of Atoll's own that only the operation names, as the one a swap parks a copy
	// at: a look that finds it free, then a plain rename, which takes what the source's name holds in one step.
	plain bool
	// stays says that the move puts back what a rename brought to its target that is not the copy (putBack). A move
	// through tmp/ brings nothing but the copy it looked at there: what its target holds instead was saved at that name
	// since, by someone else, and stays there, errStays.
	stays bool
	// kind is the kind of what moves, a regular file unless the view renames a symbolic link: what the source's name must
	// still hold.
	kind fsx.Kind
}

// errStays says that a file found at a move's target on a driver without RENAME_NOREPLACE was not brought there by
// the move, and stays.
var errStays = errors.New("what the name holds was saved there since the move, and stays")

// byLink is the move of a source of Atoll's own.
var byLink = leaving{}

// through is the move of a source below the root, by the name of an operation in <workdir>/tmp/.
func through(op *Op) leaving {
	return leaving{through: op.ID}
}

// staying is the put-back of what a move of a source below the root brought.
var staying = leaving{stays: true}

// moveNoReplace is renameat2 with RENAME_NOREPLACE, or link then unlink where that gives EINVAL or
// ENOSYS. Whether EINVAL was about the flag or the name, only link can tell (measured), but on the type
// ntfs, where it is the name's (specs.md §17.1). Unlike a rename, those are two calls, so the link is made
// durable before the source's name goes: a device that fails between them must not leave the file with no
// name at all. is says what the source's name must still hold once the link is durable, which that fsync
// can make long. how says how the source's name goes there: by an unlink, for a name of Atoll's own, or through
// <workdir>/tmp/, for one below the root.
func (d *Disk) moveNoReplace(source fsx.Dir, name string, target fsx.Dir, newName string, is func(*fsx.Stat) bool, how leaving) error {
	err := source.Rename(name, target, newName)
	switch {
	case err == nil:
		return nil
	case fsx.IsAbsent(err):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case fsx.IsExisting(err):
		return fmt.Errorf("%w: %w", ErrPathTaken, err)
	case d.renameTells(err):
		return fmt.Errorf("%w: %w", ErrNameRefused, err)
	case !fsx.IsFlagRefused(err):
		return classify(err)
	case how.stays:
		return errStays
	case how.through != 0:
		return d.moveThroughTmp(source, name, target, newName, is, how)
	case how.plain:
		return movePlain(source, name, target, newName)
	}
	err = source.Link(name, target, newName)
	switch {
	case err == nil:
	case fsx.IsAbsent(err):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case fsx.IsExisting(err):
		return fmt.Errorf("%w: %w", ErrPathTaken, err)
	case fsx.IsNameRefused(err):
		return fmt.Errorf("%w: %w", ErrNameRefused, err)
	default:
		return classify(err)
	}
	d.machine.Checkpoint("linked")
	if err := syncEntry(target, newName); err != nil {
		return err
	}
	if err := target.Sync(); err != nil {
		return lost(err)
	}
	switch _, err := holdsKind(source, name, how.kind, is); {
	case err == nil:
	case fsx.IsAbsent(err):
		// The source's name went by itself: the link is the file's name now, and may be the only one.
		// The move is done, as a reprise would find it (specs.md §17.2).
		return nil
	case errors.Is(err, ErrGone):
		// A replacement or an edit since the look must not lose its name for what was linked.
		if err := target.Unlink(newName); err != nil {
			return classify(err)
		}
		return err
	default:
		return err
	}
	// Both names lead to the file now, which a reprise knows how to finish.
	if err := source.Unlink(name); err != nil {
		return classify(err)
	}
	return nil
}

// Moved says what a move left behind it.
type Moved struct {
	// Stat is the file at the target, whose change time and link count the move may have changed.
	Stat fsx.Stat
	// PriorNS is the change time the file had just before the move.
	PriorNS sql.NullInt64
	// Placed is, for a copy's part placed at its name, the look right after the rename, before anything was synced
	// (PlacePart).
	Placed fsx.Stat
}

// Links says what the other names of the file must record, when it has any.
func (m *Moved) Links() *catalog.Links {
	links := linksOf(&m.Stat)
	if links != nil {
		links.PriorNS = m.PriorNS
	}
	return links
}

// ToTrash moves a copy to where its operation says, and says once that is durable (specs.md §17.1).
// row is what the catalog says of the copy.
func (d *Disk) ToTrash(op *Op, row *catalog.KnownCopy) (*Moved, error) {
	if err := d.refuseLeft(op.Path, op.Path2); err != nil {
		return nil, err
	}
	if err := d.Verify(); err != nil {
		return nil, err
	}
	src := d.rootPlace(op.Path)
	dst := d.trashPlace(op.Path2)
	source, err := d.open(src[:len(src)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return nil, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, classify(err)
	}
	defer source.close()
	name := src[len(src)-1]
	if _, err := holds(source, name, byKey(op.FileKey)); err != nil {
		return nil, err
	}
	like, err := d.likeSource(source, src, dst)
	if err != nil {
		return nil, err
	}
	target, err := d.makeFolders(dst[:len(dst)-1], like)
	if err != nil {
		return nil, err
	}
	defer target.close()
	d.machine.Checkpoint("trash-folders")
	newName := dst[len(dst)-1]
	// Looked at again right before the move, as making those folders can be long, and an edit in place
	// keeps the inode: it must not leave the library for the trash unseen.
	seen, err := holds(source, name, untouched(row))
	if err != nil {
		return nil, err
	}
	before, err := source.Info()
	if err != nil {
		return nil, classify(err)
	}
	if err := d.moveNoReplace(source.Dir, name, target.Dir, newName, linked(row), through(op)); err != nil {
		return nil, err
	}
	// A file that took the name between the look and the move goes back: resolving the operation does
	// that, as a reprise would (specs.md §17.1, §17.2). It is known by the inode, the size and the
	// modification time, as the look of the link path knows it, never by its inode alone: a file made at
	// the copy's name right after the copy was removed can take the inode number it had.
	if _, err := holds(target.Dir, newName, linked(row)); err != nil {
		return nil, err
	}
	d.machine.Checkpoint("moved")
	if err := syncEntry(target.Dir, newName); err != nil {
		return nil, err
	}
	// The folder the copy went in stands for the one it left: it takes the time that one gets back below, now that
	// the copy is in it (specs.md §17.1, step 5).
	if err := restoreTime(target.Dir, before.Mtime); err != nil {
		return nil, err
	}
	if err := target.Sync(); err != nil {
		return nil, lost(err)
	}
	d.machine.Checkpoint("target-synced")
	if err := restoreTime(source.Dir, before.Mtime); err != nil {
		return nil, err
	}
	if err := source.Sync(); err != nil {
		return nil, lost(err)
	}
	d.machine.Checkpoint("source-synced")
	return d.movedFrom(target.Dir, newName, &seen)
}

// likeSource gives, for each level of the target that stands for a folder of the logical path, that
// folder's mode and owner, so that a private folder stays private in the trash, and its time (specs.md
// §17.1). The operation's own folder stands for the root.
func (d *Disk) likeSource(source *folder, src, dst []string) (map[int]standIn, error) {
	like := map[int]standIn{}
	root := len(components(d.config.Root))
	folders := len(src) - 1 - root
	for i := -1; i < folders; i++ {
		st, err := source.opened[root+i].Info()
		if err != nil {
			return nil, classify(err)
		}
		// The last levels of dst are the operation's folder, the parents of the logical path, then its
		// name.
		like[len(dst)-1-folders+i] = standIn{Stat: st, dated: true}
	}
	return like, nil
}

// movedFrom looks at what a move left at its target. A look that fails after the move, its count of names included,
// is resolved as a reprise would (specs.md §17.1, §17.2).
func (d *Disk) movedFrom(dir fsx.Dir, name string, seen *fsx.Stat) (*Moved, error) {
	st, err := dir.Stat(name)
	if err != nil {
		return nil, classify(err)
	}
	return d.arrivedAs(&st, seen)
}

func (d *Disk) arrivedAs(st, seen *fsx.Stat) (*Moved, error) {
	if err := d.withoutOwn(st); err != nil {
		return nil, err
	}
	return &Moved{Stat: *st, PriorNS: timeOf(seen.Ctime)}, nil
}

// FromTrash moves an entry of the trash back to its path. Every parent folder is there by now, each
// made as an operation of its own, and the root is never made here (invariant 3).
func (d *Disk) FromTrash(op *Op) (*Moved, error) {
	if err := d.refuseLeft(op.Path2, op.Path); err != nil {
		return nil, err
	}
	if err := d.Verify(); err != nil {
		return nil, err
	}
	src := d.trashPlace(op.Path2)
	dst := d.rootPlace(op.Path)
	source, err := d.open(src[:len(src)-1])
	switch {
	case fsx.IsAbsent(err):
		return nil, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, classify(err)
	}
	defer source.close()
	name := src[len(src)-1]
	seen, err := holds(source, name, byEntry(op))
	if err != nil {
		return nil, err
	}
	target, err := d.open(dst[:len(dst)-1])
	switch {
	case fsx.IsNotAFolder(err):
		return nil, fmt.Errorf("%w: %w", ErrPathTaken, err)
	case err != nil:
		return nil, classify(err)
	}
	defer target.close()
	before, err := target.Info()
	if err != nil {
		return nil, classify(err)
	}
	newName := dst[len(dst)-1]
	if err := d.refuseColliding(target.Dir, newName, ""); err != nil {
		return nil, err
	}
	if err := d.moveNoReplace(source.Dir, name, target.Dir, newName, byEntry(op), byLink); err != nil {
		return nil, err
	}
	// What took the name in the trash since the look, or was written there since, must not pass for the entry. It
	// stays at the path: nothing goes back, as nothing moves a live file into the trash (specs.md §17.2).
	if _, err := holds(target.Dir, newName, byEntry(op)); err != nil {
		return nil, err
	}
	d.machine.Checkpoint("moved")
	if err := syncEntry(target.Dir, newName); err != nil {
		return nil, err
	}
	if err := restoreTime(target.Dir, before.Mtime); err != nil {
		return nil, err
	}
	if err := target.Sync(); err != nil {
		return nil, lost(err)
	}
	d.machine.Checkpoint("target-synced")
	if err := source.Sync(); err != nil {
		return nil, lost(err)
	}
	d.machine.Checkpoint("source-synced")
	return d.movedFrom(target.Dir, newName, &seen)
}

// isSameAsRow says whether a look is of the file a row speaks of (specs.md §15.1).
func isSameAsRow(row *catalog.KnownCopy, st *fsx.Stat) bool {
	found, err := watch.FileFrom(row.Path, st)
	if err != nil {
		return false
	}
	look, known := watch.FoundLook(&found), watch.RowLook(row)
	return solver.SameFile(&known, &look)
}

// sameFileAs knows a copy by its identity, edited or not (specs.md §15.1): a rename loses nothing.
func sameFileAs(row *catalog.KnownCopy) func(*fsx.Stat) bool {
	return func(st *fsx.Stat) bool { return isSameAsRow(row, st) }
}

// putBack moves what a rename brought to its target, when that is not the copy, back to the name it took, the old one,
// once that is free again, without replacing anything, and syncs both names: rename(2) moves what the old name holds
// when it runs, which a file a program saved there since the look right before may be (specs.md §15.12, step 4,
// §17.2). What stops it leaves the file where it is, for the table of §17.2 to say, with a line of the log. It says
// whether it put the file back and synced it there. how says what is done on a driver without RENAME_NOREPLACE:
// staying, after a move through tmp/, which brings nothing but the copy, so that nothing goes back; byLink, from a name
// of Atoll's own a plain rename filled, as the one a swap parks a copy at.
func (d *Disk) putBack(source fsx.Dir, name string, target fsx.Dir, newName string, how leaving) bool {
	arrived, err := target.Stat(newName)
	if err != nil || arrived.Kind != fsx.KindFile {
		return false
	}
	if _, err := source.Stat(name); !fsx.IsAbsent(err) {
		return false
	}
	same := func(st *fsx.Stat) bool { return st.Ino == arrived.Ino }
	if err := d.moveNoReplace(target, newName, source, name, same, how); err != nil {
		if !errors.Is(err, errStays) {
			slog.Warn("a file a rename brought that is not the copy stays at the new name", "disk", d.ID, "name", newName, "error", err)
		}
		return false
	}
	d.machine.Checkpoint("put-back")
	if err := syncEntry(source, name); err != nil {
		slog.Warn("a file put back after a rename is not synced", "disk", d.ID, "name", name, "error", err)
		return false
	}
	if err := source.Sync(); err != nil {
		slog.Warn("a file put back after a rename is not synced", "disk", d.ID, "name", name, "error", err)
		return false
	}
	if err := target.Sync(); err != nil {
		slog.Warn("a file put back after a rename is not synced", "disk", d.ID, "name", newName, "error", err)
		return false
	}
	return true
}

// RenameFile moves a copy to where its operation says, both logical paths on this disk, and says once
// that is durable (specs.md §15.12). The target's parents are there by now, each an operation of its own.
func (d *Disk) RenameFile(op *Op, row *catalog.KnownCopy) (*Moved, *fsx.Stat, error) {
	if err := d.refuseLeft(op.Path, op.Path2); err != nil {
		return nil, nil, err
	}
	if err := d.Verify(); err != nil {
		return nil, nil, err
	}
	src := d.rootPlace(op.Path)
	dst := d.rootPlace(op.Path2)
	source, err := d.open(src[:len(src)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return nil, nil, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, nil, classify(err)
	}
	defer source.close()
	target, err := d.open(dst[:len(dst)-1])
	switch {
	case fsx.IsNotAFolder(err):
		return nil, nil, fmt.Errorf("%w: %w", ErrPathTaken, err)
	case err != nil:
		return nil, nil, classify(err)
	}
	defer target.close()
	name, newName := src[len(src)-1], dst[len(dst)-1]
	seen, err := holds(source.Dir, name, sameFileAs(row))
	if err != nil {
		return nil, nil, err
	}
	sourceTime, err := source.Info()
	if err != nil {
		return nil, nil, classify(err)
	}
	targetTime, err := target.Info()
	if err != nil {
		return nil, nil, classify(err)
	}
	if err := d.refuseColliding(target.Dir, newName, leftBy(op.Path, op.Path2, name)); err != nil {
		return nil, nil, err
	}
	if err := d.moveNoReplace(source.Dir, name, target.Dir, newName, sameFileAs(row), through(op)); err != nil {
		return nil, nil, err
	}
	// Known at its new name as the look of the link path and the reprise know it, by the identity of §15.1, never by its
	// inode alone (specs.md §17.2).
	arrived, err := holds(target.Dir, newName, sameFileAs(row))
	if err != nil {
		if errors.Is(err, ErrGone) && !d.isPutBy(op.Path2, target.Dir, newName) {
			d.putBack(source.Dir, name, target.Dir, newName, staying)
		}
		return nil, nil, err
	}
	d.machine.Checkpoint("moved")
	if err := syncEntry(target.Dir, newName); err != nil {
		return nil, nil, err
	}
	if err := target.Sync(); err != nil {
		return nil, nil, lost(err)
	}
	d.machine.Checkpoint("target-synced")
	if err := d.restoreBoth(source.Dir, target.Dir, sourceTime.Mtime, targetTime.Mtime); err != nil {
		return nil, nil, err
	}
	if err := source.Sync(); err != nil {
		return nil, nil, lost(err)
	}
	d.machine.Checkpoint("source-synced")
	moved, err := d.arrivedAs(&arrived, &seen)
	if err != nil {
		return nil, nil, err
	}
	return moved, &seen, nil
}

// ExchangeFiles swaps the names of two copies in one step, a holding the first copy and the target of b the second
// one: renameat2 with RENAME_EXCHANGE (specs.md §15.12). Each name must hold its copy as its row says right before;
// then each file is synced at its new name and its folder synced, and both folders get their times back, as for a
// rename. A driver that refuses the swap moved nothing: ErrPathTaken, as the names stay taken.
func (d *Disk) ExchangeFiles(a, b *Op, rowA, rowB *catalog.KnownCopy) (movedA, movedB *Moved, seenA, seenB *fsx.Stat, err error) {
	if err := d.refuseLeft(a.Path, b.Path); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := d.Verify(); err != nil {
		return nil, nil, nil, nil, err
	}
	placeA, placeB := d.rootPlace(a.Path), d.rootPlace(b.Path)
	dirA, err := d.open(placeA[:len(placeA)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return nil, nil, nil, nil, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, nil, nil, nil, classify(err)
	}
	defer dirA.close()
	dirB, err := d.open(placeB[:len(placeB)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return nil, nil, nil, nil, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, nil, nil, nil, classify(err)
	}
	defer dirB.close()
	nameA, nameB := placeA[len(placeA)-1], placeB[len(placeB)-1]
	lookA, err := holds(dirA.Dir, nameA, sameFileAs(rowA))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	lookB, err := holds(dirB.Dir, nameB, sameFileAs(rowB))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	timeA, err := dirA.Info()
	if err != nil {
		return nil, nil, nil, nil, classify(err)
	}
	timeB, err := dirB.Info()
	if err != nil {
		return nil, nil, nil, nil, classify(err)
	}
	switch err := dirA.Exchange(nameA, dirB.Dir, nameB); {
	case err == nil:
	case fsx.IsAbsent(err):
		return nil, nil, nil, nil, fmt.Errorf("%w: %w", ErrGone, err)
	case fsx.IsFlagRefused(err):
		return nil, nil, nil, nil, fmt.Errorf("%w: %w", ErrPathTaken, err)
	default:
		return nil, nil, nil, nil, classify(err)
	}
	// Each known at its new name as a rename knows it, by the identity of §15.1, never by its inode alone. One name that
	// did not hold its copy when the exchange ran, as a file a program saved there since the look right before, has the
	// two exchanged back at once.
	nowA, nowB, err := exchanged(dirA.Dir, nameA, dirB.Dir, nameB, rowA, rowB)
	if err != nil {
		put := d.isPutBy(a.Path, dirA.Dir, nameA) || d.isPutBy(b.Path, dirB.Dir, nameB)
		if errors.Is(err, ErrGone) && !put && d.exchangeBack(dirA.Dir, nameA, dirB.Dir, nameB, timeA.Mtime, timeB.Mtime) {
			return nil, nil, nil, nil, fmt.Errorf("%w: %w", ErrExchangedBack, err)
		}
		return nil, nil, nil, nil, err
	}
	d.machine.Checkpoint("moved")
	if err := syncEntry(dirB.Dir, nameB); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := syncEntry(dirA.Dir, nameA); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := dirB.Sync(); err != nil {
		return nil, nil, nil, nil, lost(err)
	}
	d.machine.Checkpoint("target-synced")
	if err := d.restoreBoth(dirA.Dir, dirB.Dir, timeA.Mtime, timeB.Mtime); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := dirA.Sync(); err != nil {
		return nil, nil, nil, nil, lost(err)
	}
	d.machine.Checkpoint("source-synced")
	if movedA, err = d.arrivedAs(&nowA, &lookA); err != nil {
		return nil, nil, nil, nil, err
	}
	if movedB, err = d.arrivedAs(&nowB, &lookB); err != nil {
		return nil, nil, nil, nil, err
	}
	return movedA, movedB, &lookA, &lookB, nil
}

// exchanged says whether each of two names an exchange swapped holds the other's copy, by the identity of §15.1:
// ErrGone when one does not.
func exchanged(dirA fsx.Dir, nameA string, dirB fsx.Dir, nameB string, rowA, rowB *catalog.KnownCopy) (nowA, nowB fsx.Stat, err error) {
	if nowA, err = holds(dirB, nameB, sameFileAs(rowA)); err != nil {
		return nowA, nowB, err
	}
	nowB, err = holds(dirA, nameA, sameFileAs(rowB))
	return nowA, nowB, err
}

// exchangeBack exchanges two names back, once the look after their exchange found that one of them did not hold its
// copy when it ran: renameat2 with RENAME_EXCHANGE swaps whatever the names hold then, which a file a program saved at
// one of them since the look right before may be, and that file went to the other name. Both names then hold again
// what they held before the exchange, each synced, and both folders get their times back and are synced (specs.md
// §15.12, §17.2; conformance/models/README.md, flaw 13, the maintainer's remedy, 2026-11-23), as a rename puts back
// what it took from its old name (putBack). It says whether it did: what stops it leaves the names as they are, for
// the table of §17.2 to say, with a line of the log.
func (d *Disk) exchangeBack(dirA fsx.Dir, nameA string, dirB fsx.Dir, nameB string, timeA, timeB fsx.Time) bool {
	if err := dirA.Exchange(nameA, dirB, nameB); err != nil {
		slog.Warn("an exchange that took a file that is no copy of it is not exchanged back", "disk", d.ID, "name", nameA, "other", nameB, "error", err)
		return false
	}
	d.machine.Checkpoint("put-back")
	err := syncEntry(dirA, nameA)
	if err == nil {
		err = syncEntry(dirB, nameB)
	}
	if err == nil {
		err = d.restoreBoth(dirA, dirB, timeA, timeB)
	}
	if err == nil {
		err = dirA.Sync()
	}
	if err != nil {
		slog.Warn("two names exchanged back after an exchange are not synced", "disk", d.ID, "name", nameA, "other", nameB, "error", err)
		return false
	}
	return true
}

// restoreBoth gives both folders of a move their times back. They may be one folder, and then the time
// it had before is the one to give.
func (d *Disk) restoreBoth(source, target fsx.Dir, sourceTime, targetTime fsx.Time) error {
	if err := restoreTime(target, targetTime); err != nil {
		return err
	}
	if err := restoreTime(source, sourceTime); err != nil {
		return err
	}
	if err := target.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// RenameFolder moves a folder and everything below it to where its operation says (specs.md §15.12).
// Where the flag is refused, and a folder has no link, it is a look at the target and a plain rename,
// whose only risk, measured, is replacing an empty folder that appeared since the look.
func (d *Disk) RenameFolder(op *Op) error {
	if err := d.refuseLeft(op.Path, op.Path2); err != nil {
		return err
	}
	if err := d.Verify(); err != nil {
		return err
	}
	src := d.rootPlace(op.Path)
	dst := d.rootPlace(op.Path2)
	source, err := d.open(src[:len(src)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return classify(err)
	}
	defer source.close()
	target, err := d.open(dst[:len(dst)-1])
	switch {
	case fsx.IsNotAFolder(err):
		return fmt.Errorf("%w: %w", ErrPathTaken, err)
	case err != nil:
		return classify(err)
	}
	defer target.close()
	name, newName := src[len(src)-1], dst[len(dst)-1]
	if _, err := holdsFolder(source.Dir, name, op.FileKey); err != nil {
		return err
	}
	sourceTime, err := source.Info()
	if err != nil {
		return classify(err)
	}
	targetTime, err := target.Info()
	if err != nil {
		return classify(err)
	}
	if err := d.refuseColliding(target.Dir, newName, leftBy(op.Path, op.Path2, name)); err != nil {
		return err
	}
	if err := d.moveFolderNoReplace(source.Dir, name, target.Dir, newName); err != nil {
		return err
	}
	if _, err := holdsFolder(target.Dir, newName, op.FileKey); err != nil {
		if errors.Is(err, ErrGone) {
			d.putBackFolder(source.Dir, name, target.Dir, newName, sourceTime.Mtime, targetTime.Mtime)
		}
		return err
	}
	d.machine.Checkpoint("moved")
	if err := syncEntry(target.Dir, newName); err != nil {
		return err
	}
	if err := target.Sync(); err != nil {
		return lost(err)
	}
	d.machine.Checkpoint("target-synced")
	if err := d.restoreBoth(source.Dir, target.Dir, sourceTime.Mtime, targetTime.Mtime); err != nil {
		return err
	}
	if err := source.Sync(); err != nil {
		return lost(err)
	}
	d.machine.Checkpoint("source-synced")
	return nil
}

// putBackFolder moves what a folder's rename brought to its target, when that is not the folder journaled, back to the
// name it took, the old one, once that is free again, without replacing anything, then syncs it there, gives both
// folders their times back and syncs them: rename(2) moves what the old name holds when it runs, which a folder a
// program made there since the look right before may be, as a tool that rotates a folder makes one (specs.md §15.12,
// Folders, §17.2; conformance/models/README.md, flaw 14, the maintainer's remedy, 2026-11-23), as putBack does for a
// file's rename. What stops it leaves what came where it is, for the table of §17.2 to say, with a line of the log.
func (d *Disk) putBackFolder(source fsx.Dir, name string, target fsx.Dir, newName string, sourceTime, targetTime fsx.Time) {
	arrived, err := target.Stat(newName)
	if err != nil {
		return
	}
	if _, err := source.Stat(name); !fsx.IsAbsent(err) {
		return
	}
	if arrived.Kind == fsx.KindDir {
		err = d.moveFolderNoReplace(target, newName, source, name)
	} else {
		// A file goes back by a link and an unlink where the driver has no RENAME_NOREPLACE: the name it leaves is the one
		// the folder's rename just made, which it holds since that rename alone.
		err = d.moveNoReplace(target, newName, source, name, func(st *fsx.Stat) bool { return st.Ino == arrived.Ino }, byLink)
	}
	if err != nil {
		slog.Warn("what a folder's rename brought that is not the folder stays at the new name", "disk", d.ID, "name", newName, "error", err)
		return
	}
	d.machine.Checkpoint("put-back")
	err = syncEntry(source, name)
	if err == nil {
		err = d.restoreBoth(source, target, sourceTime, targetTime)
	}
	if err == nil {
		err = source.Sync()
	}
	if err != nil {
		slog.Warn("what a folder's rename put back is not synced", "disk", d.ID, "name", name, "error", err)
	}
}

func holdsFolder(dir fsx.Dir, name, fileKey string) (fsx.Stat, error) {
	st, err := dir.Stat(name)
	switch {
	case fsx.IsAbsent(err):
		return st, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return st, classify(err)
	case st.Kind != fsx.KindDir || keyOf(&st) != fileKey:
		return st, ErrGone
	}
	return st, nil
}

// moveFolderNoReplace is renameat2 with RENAME_NOREPLACE, or a look and a plain rename where that gives EINVAL or ENOSYS,
// as a folder has no link; on the type ntfs, EINVAL is the name's (specs.md §15.12, §17.1).
func (d *Disk) moveFolderNoReplace(source fsx.Dir, name string, target fsx.Dir, newName string) error {
	err := source.Rename(name, target, newName)
	switch {
	case err == nil:
		return nil
	case fsx.IsAbsent(err):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case fsx.IsExisting(err):
		return fmt.Errorf("%w: %w", ErrPathTaken, err)
	case d.renameTells(err):
		return fmt.Errorf("%w: %w", ErrNameRefused, err)
	case !fsx.IsFlagRefused(err):
		return classify(err)
	}
	switch _, err := target.Stat(newName); {
	case err == nil:
		return fmt.Errorf("%w: %q", ErrPathTaken, newName)
	case !fsx.IsAbsent(err):
		return classify(err)
	}
	err = source.RenamePlain(name, target, newName)
	switch {
	case err == nil:
		return nil
	case fsx.IsAbsent(err):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case fsx.IsExisting(err), fsx.IsNotEmpty(err), fsx.IsNotAFolder(err):
		return fmt.Errorf("%w: %w", ErrPathTaken, err)
	case fsx.IsNameRefused(err):
		return fmt.Errorf("%w: %w", ErrNameRefused, err)
	default:
		return classify(err)
	}
}

// OwnFiles gives what this disk's own trash and tmp hold of those inodes: a copy that is there was an
// interrupted operation of Atoll's, not a user's deletion (specs.md §15.5, invariant 11). It asks the journal first,
// which names where each copy Atoll moved went, and looks at those names alone: every operation is journaled before it
// runs (invariant 12). tmp/, which holds only what is in progress, is listed whole. The trash is walked whole, as it
// always was, only when the journal cannot answer for it: it holds something that is no operation of this disk's in
// the journal, as after a catalog rebuild, or on a disk that came with its work folder. Both walks go as far as
// limits say, those of a walk of the disk's own folders (specs.md §15.8).
func (d *Disk) OwnFiles(ctx context.Context, db *sql.DB, inodes map[string]bool, limits watch.Limits) (map[string][]solver.FileLook, error) {
	out := map[string][]solver.FileLook{}
	if err := d.walkOwn(ctx, layout.TmpFolder, inodes, out, nil, limits); err != nil {
		return nil, err
	}
	asked := false
	for _, key := range slices.Sorted(maps.Keys(inodes)) {
		places, err := catalog.PlacesOf(ctx, db, d.config.ID, key)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		for _, place := range places {
			st, there, err := d.stat(d.trashPlace(place))
			switch {
			case errors.Is(err, ErrDiskLost):
				return nil, err
			case err != nil || !there || st.Kind != fsx.KindFile || keyOf(&st) != key:
				// Not there, or not it: the name of an operation that put it elsewhere, or that something followed.
				continue
			}
			if found, err := watch.FileFrom(place, &st); err == nil {
				out[key] = append(out[key], watch.FoundLook(&found))
			}
		}
		asked = asked || len(out[key]) == 0
	}
	if !asked {
		return out, nil
	}
	known, err := d.journalKnowsTrash(ctx, db)
	if err != nil || known {
		return out, err
	}
	// What the journal names was found already: only the others are looked for.
	left := make(map[string]bool, len(inodes))
	for key := range inodes {
		if len(out[key]) == 0 {
			left[key] = true
		}
	}
	// What Atoll's own view sent there for a deletion or a replacement is no interrupted operation of Atoll's: a user
	// deleted it, through the view. What a move of the view sent there is Atoll's own (specs.md §21.2).
	viewTrash := func(place string) (bool, error) {
		id, ok := trashOpOf(place)
		if !ok {
			return false, nil
		}
		is, err := catalog.IsViewDeletion(ctx, db, id)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		return is, nil
	}
	if err := d.walkOwn(ctx, layout.TrashFolder, left, out, viewTrash, limits); err != nil {
		return nil, err
	}
	return out, nil
}

// trashOpOf gives the operation whose folder of the trash holds a place, <date>/<op-id>/...
func trashOpOf(place string) (int64, bool) {
	id, chunks, ok := layout.TrashPathOp(place)
	return id, ok && !chunks
}

// walkOwn walks one of the work folder's folders whole, as far as limits say, and adds what it holds of those inodes, but
// for what skip, when given, leaves out.
func (d *Disk) walkOwn(ctx context.Context, folder string, inodes map[string]bool, out map[string][]solver.FileLook, skip func(string) (bool, error),
	limits watch.Limits,
) error {
	dir, err := d.open(components(d.config.Workdir, folder))
	switch {
	case fsx.IsAbsent(err):
		return nil
	case err != nil:
		// That disk's trouble, as a walk of it that fails is: nothing can be said of what is absent.
		return lost(err)
	}
	walked, err := watch.Walk(ctx, dir.Dir, limits)
	dir.close()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDiskLost, err)
	}
	for i := range walked.Files {
		f := &walked.Files[i]
		if !inodes[f.FileKey] {
			continue
		}
		if skip != nil {
			if left, err := skip(f.Path); err != nil || left {
				if err != nil {
					return err
				}
				continue
			}
		}
		out[f.FileKey] = append(out[f.FileKey], watch.FoundLook(f))
	}
	return nil
}

// journalKnowsTrash says whether everything the trash holds at its top is an operation of this disk's in the journal:
// the dates, and below each the folder of an operation, each read as Atoll writes it (specs.md §17). Only names are
// listed, and nothing below an operation's folder is looked at. Anything else there, or an operation the journal does
// not hold for this disk, is something the journal cannot answer for; but a folder whose id no operation of this disk
// has and below which an entry of its trash lies, one a rebuild listed again under an id the catalog gave, as the one
// its folder gives was past those a name moves the counter to, or one another entry had already
// (catalog.ListTrashRenumbered; specs.md §9).
func (d *Disk) journalKnowsTrash(ctx context.Context, db *sql.DB) (bool, error) {
	trash, err := d.open(components(d.config.Workdir, layout.TrashFolder))
	switch {
	case fsx.IsAbsent(err):
		return true, nil
	case err != nil:
		return false, lost(err)
	}
	defer trash.close()
	days, err := trash.Names()
	if err != nil {
		return false, lost(err)
	}
	for _, day := range days {
		below, err := trash.OpenDir(day)
		switch {
		case fsx.IsDiskLost(err):
			return false, lost(err)
		case err != nil:
			// No folder, or one that cannot be opened: no date of Atoll's.
			return false, nil
		}
		folders, err := below.Names()
		_ = below.Close()
		if err != nil {
			return false, lost(err)
		}
		for _, name := range folders {
			id, _, ok := layout.TrashOp(name)
			if !ok {
				return false, nil
			}
			held, err := catalog.OpOnDisk(ctx, db, d.config.ID, id)
			if err != nil {
				return false, fmt.Errorf("catalog: %w", err)
			}
			if !held {
				if held, err = catalog.TrashFolderListed(ctx, db, d.config.ID, day+"/"+name); err != nil {
					return false, fmt.Errorf("catalog: %w", err)
				}
			}
			if !held {
				return false, nil
			}
		}
	}
	return true, nil
}

// FolderInfo looks at a folder below the root, to make one like it, and says nil for anything else.
func (d *Disk) FolderInfo(logical string) (*fsx.Stat, error) {
	st, there, err := d.stat(d.rootPlace(logical))
	if err != nil {
		return nil, err
	}
	if !there || st.Kind != fsx.KindDir {
		return nil, nil //nolint:nilnil // no folder to be like is an answer
	}
	return &st, nil
}

// restoreTime gives a folder its time back, or a folder of the trash the time of the one it stands
// for. Only a disk that is gone makes it matter: a folder's date protects nothing, and the next scan
// records what is there.
func restoreTime(f fsx.Dir, t fsx.Time) error {
	err := f.SetMtime(t)
	switch {
	case err == nil:
		return nil
	case fsx.IsDiskLost(err):
		return lost(err)
	default:
		slog.Warn("a folder keeps a new time", "error", err)
		return nil
	}
}

// Purged says what a purge found of the file: how many names it had, and the change time it had
// before one went.
type Purged struct {
	Nlink   uint32
	PriorNS sql.NullInt64
}

// PurgeEntry deletes a file of the trash, and is fine with one that is already gone. ErrGone means that
// the name holds another file, which stays.
func (d *Disk) PurgeEntry(op *Op) (Purged, error) {
	if err := d.refuseLeft(op.Path2); err != nil {
		return Purged{}, err
	}
	if err := d.Verify(); err != nil {
		return Purged{}, err
	}
	path := d.trashPlace(op.Path2)
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsAbsent(err):
		return Purged{}, nil
	case err != nil:
		return Purged{}, classify(err)
	}
	defer parent.close()
	name := path[len(path)-1]
	st, err := parent.Stat(name)
	switch {
	case fsx.IsAbsent(err):
		return Purged{}, nil
	case err != nil:
		return Purged{}, classify(err)
	case st.Kind != fsx.KindFile || keyOf(&st) != op.FileKey || entryChanged(op.EntrySize, op.EntryMtimeNS, &st):
		// Not the entry, or no longer as it records it: it is never removed (specs.md §17.2).
		return Purged{}, ErrGone
	}
	// Counted before the unlink, so that a links folder that cannot be read purges nothing.
	if err := d.withoutOwn(&st); err != nil {
		return Purged{}, err
	}
	if err := parent.Unlink(name); err != nil && !fsx.IsAbsent(err) {
		return Purged{}, classify(err)
	}
	d.machine.Checkpoint("moved")
	if err := parent.Sync(); err != nil {
		return Purged{}, lost(err)
	}
	d.machine.Checkpoint("source-synced")
	return Purged{Nlink: st.Nlink, PriorNS: timeOf(st.Ctime)}, nil
}

// CleanTrash removes the folders of a location of the trash that are left empty, down to and
// including the date. It may stop at any point: an empty folder in the trash harms nothing.
func (d *Disk) CleanTrash(trashPath string) {
	// Its folders are left too: a folder holding a wildcard character is no more removable than a file (specs.md §15.8).
	if d.Leaves(trashPath) {
		return
	}
	place := d.trashPlace(trashPath)
	keep := len(components(d.config.Workdir, layout.TrashFolder))
	for end := len(place) - 1; end > keep; end-- {
		parent, err := d.open(place[:end-1])
		if fsx.IsAbsent(err) {
			continue // a folder further down was never made: the ones above may have been
		}
		if err != nil {
			return
		}
		err = parent.Rmdir(place[end-1])
		parent.close()
		if err != nil && !fsx.IsAbsent(err) {
			return
		}
	}
}
