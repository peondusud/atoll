package ops

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
)

// What Atoll's own view does on a disk on a user's behalf (specs.md §21.2). Unlike Atoll's own operations, these leave
// each folder's time as the change makes it, as a user's change on that disk would, so that a media server sees the
// folder changed. As Atoll's own do, they reach what they change through handles from the verified top, follow no
// symbolic link, never replace anything, and make each name they make or move durable before they return, so that
// what the view's journal says done is on the disk.

// Like gives the mode and owner of a folder the view presents, for one that a disk lacks on the way to what the view
// makes there.
type Like func(folder string) (*fsx.Stat, error)

// UserAttrs is a change of attributes a user makes through the view: a nil field is left as it is.
type UserAttrs struct {
	Mode         *uint32
	UID, GID     *uint32
	Size         *int64
	Atime, Mtime *fsx.Time
}

// userParent reaches the folder a logical path lands in, making each folder missing on the way below the root with the
// mode and owner like gives of it. It gives that folder, with the path's last name. On an NTFS disk, a folder on the way
// that has the key of another of its folder, whoever made it, or is the short name of another entry, is refused before
// anything is made, and so is a folder to make that collides there (specs.md §15.7, §15.8). The folder says whether
// the walk made it.
func (d *Disk) userParent(logical string, like Like) (*folder, string, error) {
	parts := strings.Split(logical, "/")
	f, err := d.open(components(d.config.Root))
	if err != nil {
		return nil, "", classify(err)
	}
	for i, name := range parts[:len(parts)-1] {
		if err := d.lookThrough(f.Dir, name, ""); err != nil {
			f.close()
			return nil, "", err
		}
		next, err := f.OpenDir(name)
		f.made = fsx.IsAbsent(err)
		if f.made {
			st, likeErr := like(strings.Join(parts[:i+1], "/"))
			if likeErr != nil {
				f.close()
				return nil, "", likeErr
			}
			if err := d.makeUserFolder(f.Dir, name, st); err != nil {
				f.close()
				return nil, "", err
			}
			next, err = f.OpenDir(name)
		}
		switch {
		case fsx.IsNotAFolder(err):
			f.close()
			return nil, "", fmt.Errorf("%w: %w", ErrPathTaken, err)
		case err != nil:
			f.close()
			return nil, "", classify(fmt.Errorf("open %q: %w", name, err))
		}
		f.opened = append(f.opened, next)
		f.Dir = next
		if err := d.sameMount(next); err != nil {
			f.close()
			return nil, "", err
		}
	}
	return f, parts[len(parts)-1], nil
}

// makeUserFolder makes a folder with a mode and owner, then makes its name durable.
func (d *Disk) makeUserFolder(parent fsx.Dir, name string, like *fsx.Stat) error {
	if err := d.refuseColliding(parent, name, ""); err != nil {
		return err
	}
	err := parent.Mkdir(name, like.Mode)
	switch {
	case fsx.IsExisting(err):
		return fmt.Errorf("%w: %w", ErrPathTaken, err)
	case fsx.IsNameRefused(err):
		return fmt.Errorf("%w: %w", ErrNameRefused, err)
	case err != nil:
		return classify(err)
	}
	if err := adopt(parent, name, like); err != nil {
		return err
	}
	return d.durable(parent, name)
}

// durable makes a name made or moved in a folder durable, what it leads to first (specs.md §17.1).
func (d *Disk) durable(parent fsx.Dir, name string) error {
	if err := syncEntry(parent, name); err != nil {
		return err
	}
	if err := parent.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// owned gives what is made the owner a user asked for. A driver that keeps its own, as ntfs-3g without permissions
// does, or a process that may not give a file away, leaves it as it is, with a warning (specs.md §15.4).
func owned(err error, name string) error {
	switch {
	case err == nil:
		return nil
	case fsx.IsDiskLost(err):
		return lost(err)
	default:
		slog.Warn("what the view made keeps another owner", "name", name, "error", err)
		return nil
	}
}

// CreateUserFile makes a regular file at a logical path with a mode and an owner, after the folders missing on the way,
// and gives it open for writing. It is made 0600, then given its owner, then its mode, as a copy's part is (specs.md
// §14.2, §21.2): made with the mode asked, it would be for that moment a file of this process's account, setuid or
// setgid as asked, that another account could open. It is made in the folder c found, or in one the walk made.
func (d *Disk) CreateUserFile(logical string, mode, uid, gid uint32, like Like, c Checked) (fsx.WritableFile, fsx.Stat, error) {
	if err := d.Verify(); err != nil {
		return nil, fsx.Stat{}, err
	}
	parent, name, err := d.userParent(logical, like)
	if err != nil {
		return nil, fsx.Stat{}, err
	}
	defer parent.close()
	if err := c.madeIn(logical, parent); err != nil {
		return nil, fsx.Stat{}, err
	}
	if err := d.refuseColliding(parent.Dir, name, ""); err != nil {
		return nil, fsx.Stat{}, err
	}
	w, err := parent.CreateFile(name, 0o600)
	switch {
	case fsx.IsExisting(err):
		return nil, fsx.Stat{}, fmt.Errorf("%w: %w", ErrPathTaken, err)
	case fsx.IsNameRefused(err):
		return nil, fsx.Stat{}, fmt.Errorf("%w: %w", ErrNameRefused, err)
	case err != nil:
		return nil, fsx.Stat{}, classify(err)
	}
	st, err := d.madeFile(parent, name, w, mode, uid, gid)
	if err != nil {
		_ = w.Close()
		return nil, fsx.Stat{}, err
	}
	return w, st, nil
}

func (d *Disk) madeFile(parent *folder, name string, w fsx.WritableFile, mode, uid, gid uint32) (fsx.Stat, error) {
	refused := w.SetOwner(uid, gid)
	if err := owned(refused, name); err != nil {
		return fsx.Stat{}, err
	}
	if refused != nil {
		// Still this process's: setuid or setgid would run it as this account, as a replica that could not take its
		// source's owner keeps neither (specs.md §14).
		mode &^= 0o6000
	}
	// The mode asked for, whatever the umask of this process, and after the owner, which clears setuid and setgid.
	if err := w.SetMode(mode); err != nil {
		return fsx.Stat{}, classify(err)
	}
	if err := d.durable(parent.Dir, name); err != nil {
		return fsx.Stat{}, err
	}
	st, err := w.Info()
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	return st, nil
}

// MakeUserFolder makes a folder at a logical path with a mode and an owner, after the folders missing on the way, in
// the folder c found, or in one the walk made.
func (d *Disk) MakeUserFolder(logical string, mode, uid, gid uint32, like Like, c Checked) (fsx.Stat, error) {
	if err := d.Verify(); err != nil {
		return fsx.Stat{}, err
	}
	parent, name, err := d.userParent(logical, like)
	if err != nil {
		return fsx.Stat{}, err
	}
	defer parent.close()
	if err := c.madeIn(logical, parent); err != nil {
		return fsx.Stat{}, err
	}
	if err := d.makeUserFolder(parent.Dir, name, &fsx.Stat{Mode: mode, Uid: uid, Gid: gid}); err != nil {
		return fsx.Stat{}, err
	}
	st, err := parent.Stat(name)
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	return st, nil
}

// MakeUserSymlink makes a symbolic link at a logical path with a target and an owner, after the folders missing on
// the way, in the folder c found, or in one the walk made.
func (d *Disk) MakeUserSymlink(logical, target string, uid, gid uint32, like Like, c Checked) (fsx.Stat, error) {
	if err := d.Verify(); err != nil {
		return fsx.Stat{}, err
	}
	parent, name, err := d.userParent(logical, like)
	if err != nil {
		return fsx.Stat{}, err
	}
	defer parent.close()
	if err := c.madeIn(logical, parent); err != nil {
		return fsx.Stat{}, err
	}
	if err := d.refuseColliding(parent.Dir, name, ""); err != nil {
		return fsx.Stat{}, err
	}
	err = parent.Symlink(target, name)
	switch {
	case fsx.IsExisting(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrPathTaken, err)
	case fsx.IsNameRefused(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrNameRefused, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	if err := owned(parent.Lchown(name, uid, gid), name); err != nil {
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

// OpenUserFile opens the regular file at a logical path for writing: the file c found there, as its handle finds it.
func (d *Disk) OpenUserFile(logical string, c Checked) (fsx.WritableFile, fsx.Stat, error) {
	if err := d.Verify(); err != nil {
		return nil, fsx.Stat{}, err
	}
	path := d.rootPlace(logical)
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return nil, fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, fsx.Stat{}, classify(err)
	}
	defer parent.close()
	w, err := parent.OpenWritable(path[len(path)-1])
	switch {
	case fsx.IsAbsent(err):
		return nil, fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return nil, fsx.Stat{}, classify(err)
	}
	st, err := w.Info()
	if err == nil {
		err = c.changed(logical, &st)
	}
	if err != nil {
		_ = w.Close()
		return nil, fsx.Stat{}, classify(err)
	}
	return w, st, nil
}

// RenameUser moves a file or a folder from one logical path to another on this disk, after the folders missing on the
// way to the new one, and never onto anything. fileKey is the inode of what moves, as a look right before found it. What
// moves, the folder it leaves and the one it goes in are those c found, or one the walk made.
func (d *Disk) RenameUser(from, to string, isFolder bool, fileKey string, like Like, c Checked) error {
	return d.renameUser(from, to, isFolder, fileKey, like, c, byLink)
}

// MovesThroughTmp says whether a file's old name goes through <workdir>/tmp/ when the view renames it on this disk,
// under an operation of ops of its own (RenameUserThrough): on a disk whose driver has no RENAME_NOREPLACE, as ntfs-3g
// and lowntfs-3g, by the type of its mount when it was opened (specs.md §17.1).
func (d *Disk) MovesThroughTmp() bool {
	return d.lacksNoReplace()
}

// RenameUserThrough is RenameUser of a file under an operation of ops of its own, a rename, which names the file, by
// its inode, and both paths. Where the driver has no RENAME_NOREPLACE, the old name goes through <workdir>/tmp/, at
// <op id>.part, as that of a rename of Atoll's own does (moveThroughTmp; specs.md §17.1, §21.2; the maintainer,
// 2026-12-10): a link, a look, then an unlink of the old name removed, in silence, a file a program saved at it between
// the two. ErrWaitsInTmp says that a file the rename took from the old name, which is not the one it renamed, waits in
// tmp/ for that name: the operation stays planned, for its reprise (ResolveViewRename).
func (d *Disk) RenameUserThrough(op *Op, like Like, c Checked) error {
	if op.Kind != catalog.OpRename {
		return fmt.Errorf("operation %d is no rename", op.ID)
	}
	return d.renameUser(op.Path, op.Path2, false, op.FileKey, like, c, through(op))
}

// ResolveViewRename resolves the rename of a file through Atoll's own view, under an operation of ops of its own, that
// a stop left planned, or that left a file waiting in tmp/, as a reprise resolves a rename (specs.md §17.2, §21.2): what
// the operation's name in <workdir>/tmp/ holds goes to one of the rename's names first, or its name there goes (unpark);
// then the table of §17.2, by the file's inode alone, as the view's journal records no more of it: at its new name, the
// rename is done, its old name let go of through tmp/ when it leads to the file still; otherwise it is undone, whatever
// the new name holds staying. Each name is made durable. It writes nothing to the catalog: the view commits its row and
// the operation's (catalog.FinishViewOp), and a pass takes the rename in from the view's journal. ErrWaitsInTmp says
// that a file still waits in tmp/ for a name that holds another: the operation stays planned.
func (d *Disk) ResolveViewRename(op *Op) (done bool, err error) {
	if op.Kind != catalog.OpRename {
		return false, fmt.Errorf("reprise: operation %d is no rename", op.ID)
	}
	if err := d.Verify(); err != nil {
		return false, err
	}
	src, dst := d.rootPlace(op.Path), d.rootPlace(op.Path2)
	if err := d.syncWay(dst); err != nil {
		return false, err
	}
	byInode := &renamedCopy{KnownCopy: &catalog.KnownCopy{}}
	if err := d.unpark(op, byInode, src, dst); err != nil {
		return false, err
	}
	source, _, err := d.seenRenamed(src, op, byInode)
	if err != nil {
		return false, err
	}
	target, _, err := d.seenRenamed(dst, op, byInode)
	if err != nil {
		return false, err
	}
	decision, err := ResolveRename(target, source)
	if err != nil {
		return false, err
	}
	if !decision.Finish {
		return false, d.syncFound(target, source, src, dst)
	}
	if err := d.finishNames(src, dst, decision.RemoveSource, op.FileKey, d.belowRoot(op)); err != nil {
		return false, err
	}
	if target, _, err = d.seenRenamed(dst, op, byInode); err != nil {
		return false, err
	}
	if target != SeenSame {
		return false, d.syncUndone(src, dst)
	}
	return true, nil
}

// renameUser is RenameUser, how saying how a file's old name goes where the driver has no RENAME_NOREPLACE.
func (d *Disk) renameUser(from, to string, isFolder bool, fileKey string, like Like, c Checked, how leaving) error {
	if err := d.refuseLeft(from, to); err != nil {
		return err
	}
	if err := d.Verify(); err != nil {
		return err
	}
	src := d.rootPlace(from)
	source, err := d.open(src[:len(src)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return classify(err)
	}
	defer source.close()
	if err := c.changedFolder(parentOf(from), source.Dir); err != nil {
		return err
	}
	target, newName, err := d.userParent(to, like)
	if err != nil {
		return err
	}
	defer target.close()
	if err := c.madeIn(to, target); err != nil {
		return err
	}
	name := src[len(src)-1]
	if err := d.refuseColliding(target.Dir, newName, leftBy(from, to, name)); err != nil {
		return err
	}
	var st fsx.Stat
	if isFolder {
		st, err = holdsFolder(source.Dir, name, fileKey)
	} else {
		// A symbolic link is renamed as a file is (the maintainer, 2026-12-19; conformance/models/README.md, flaw 118).
		if st, err = holds(source.Dir, name, byKey(fileKey)); errors.Is(err, ErrGone) {
			st, err = holdsKind(source.Dir, name, fsx.KindSymlink, byKey(fileKey))
		}
		how.kind = st.Kind
	}
	if err == nil {
		err = c.changed(from, &st)
	}
	if err != nil {
		return err
	}
	if isFolder {
		err = d.moveFolderNoReplace(source.Dir, name, target.Dir, newName)
	} else {
		err = d.moveNoReplace(source.Dir, name, target.Dir, newName, byKey(fileKey), how)
	}
	if err != nil {
		return err
	}
	if err := d.durable(target.Dir, newName); err != nil {
		return err
	}
	if err := source.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// PlaceUserPart moves the part an operation create names to a logical path, after the folders missing on the way,
// each made with the mode and owner like gives of it, and never onto anything: a new file the view moves to this disk
// once a write ran out of space on another (specs.md §21.2). Its name, then its folder, are synced, then the folder of
// the part. As what the view does for a user, the folder it lands in keeps the time the new name gives it. It says what
// is at the path then. ErrPathTaken with IsExisting means that something took the name. The folder it lands in is the
// one c found, or one the walk made.
func (d *Disk) PlaceUserPart(op *Op, logical string, like Like, c Checked) (fsx.Stat, error) {
	if err := d.Verify(); err != nil {
		return fsx.Stat{}, err
	}
	src := d.tmpPlace(op.Path2)
	source, err := d.open(src[:len(src)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	defer source.close()
	name := src[len(src)-1]
	if _, err := holds(source.Dir, name, byKey(op.FileKey)); err != nil {
		return fsx.Stat{}, err
	}
	target, newName, err := d.userParent(logical, like)
	if err != nil {
		return fsx.Stat{}, err
	}
	defer target.close()
	if err := c.madeIn(logical, target); err != nil {
		return fsx.Stat{}, err
	}
	if err := d.refuseColliding(target.Dir, newName, ""); err != nil {
		return fsx.Stat{}, err
	}
	if err := d.moveNoReplace(source.Dir, name, target.Dir, newName, byKey(op.FileKey), byLink); err != nil {
		return fsx.Stat{}, err
	}
	placed, err := holds(target.Dir, newName, byKey(op.FileKey))
	if err != nil {
		return fsx.Stat{}, err
	}
	d.machine.Checkpoint("moved")
	if err := d.durable(target.Dir, newName); err != nil {
		return fsx.Stat{}, err
	}
	d.machine.Checkpoint("target-synced")
	if err := source.Sync(); err != nil {
		return fsx.Stat{}, lost(err)
	}
	d.machine.Checkpoint("source-synced")
	return placed, nil
}

// RemoveLeft removes, from its path, the copy a move of Atoll's own view left on a disk whose trash had no room for it
// (specs.md §21.2): an operation unlink with no path in the trash. The name must still hold that copy as row says, its
// inode, size, modification time and change time, looked at right before, as a move to the trash compares a copy
// (§17.1, step 4); ErrGone says that it does not, and it stays. No call removes a name only while it holds a given
// file, and a look then an unlink by name removes what a program saved there between the two, in silence (the
// maintainer, 2026-12-10; conformance/models/README.md, flaw 72). So the name goes by a plain rename into
// <workdir>/tmp/, at the operation's name, <op id>.part, which only that operation names: it takes what the name holds
// when it runs, needs no block of data on a disk that has none left, and what arrived is looked at there, where nothing
// else writes (dropTaken). The folder the name left gets its time back, as Atoll's own operations give it, and is
// synced. A disk with no room for the name in tmp/, its folder to make or its entry, leaves the copy at its path.
// wanted, when given, is asked right before the copy's name in tmp/ goes, the one call that cannot be taken back: the
// look that allows the removal, made as late as it can be (the view's look at the disk the file moved to, flaw 17);
// false gives the copy back its path, ErrLeftKept. ErrWaitsInTmp says that what the rename took is still in tmp/: the
// operation stays planned, for its reprise (LeftAt).
func (d *Disk) RemoveLeft(op *Op, row *catalog.KnownCopy, wanted func() bool) error {
	if err := d.refuseLeft(op.Path); err != nil {
		return err
	}
	if err := d.Verify(); err != nil {
		return err
	}
	path := d.rootPlace(op.Path)
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return classify(err)
	}
	defer parent.close()
	name := path[len(path)-1]
	before, err := parent.Info()
	if err != nil {
		return classify(err)
	}
	if _, err := holds(parent.Dir, name, func(st *fsx.Stat) bool { return keyOf(st) == op.FileKey && untouched(row)(st) }); err != nil {
		return err
	}
	place := d.parkOf(op)
	tmp, err := d.makeFolders(place[:len(place)-1], nil)
	if err != nil {
		return err
	}
	defer tmp.close()
	if err := private(tmp.Dir); err != nil {
		return err
	}
	if err := movePlain(parent.Dir, name, tmp.Dir, place[len(place)-1]); err != nil {
		return err
	}
	d.machine.Checkpoint("taken")
	stays, err := d.dropTaken(op, row, place, path, tmp.Dir, wanted)
	if err != nil {
		return err
	}
	if err := restoreTime(parent.Dir, before.Mtime); err != nil {
		return err
	}
	if err := parent.Sync(); err != nil {
		return lost(err)
	}
	d.machine.Checkpoint("source-synced")
	return stays
}

// EnsureTmp makes <workdir>/tmp/ on the disk when it lacks it, Atoll's own and closed to other accounts as for a part,
// while the disk has room for a folder. The view asks for it on a disk it makes a new file on, a file a write that runs
// out of space may move: the removal from its path of the copy that move leaves goes through tmp/ (RemoveLeft), and a
// disk that is full by then, with no block or no inode left, can make no folder (specs.md §21.2).
func (d *Disk) EnsureTmp() error {
	if err := d.Verify(); err != nil {
		return err
	}
	place := d.tmpPlace(layout.PartName(0))
	tmp, err := d.makeFolders(place[:len(place)-1], nil)
	if err != nil {
		return err
	}
	defer tmp.close()
	return private(tmp.Dir)
}

// ErrLeftKept says that the copy a move left was given back its path once its name was taken into tmp/: what allowed
// its removal no longer held right before it.
var ErrLeftKept = errors.New("the copy left is kept: what allowed its removal no longer holds")

// dropTaken looks at what RemoveLeft's rename brought to its operation's name in tmp/, and says why what it took
// stays, nil when the copy went. The copy, by its inode, size and modification time, as the rename moved its change
// time, and still wanted gone: its name there goes, and tmp/ is synced, so that no name of the operation stays there,
// durable, once it is committed. Anything else, a file a program saved at the path since the look, or the copy written
// into since (ErrGone), or the copy no longer wanted gone (ErrLeftKept): it goes back to the path, without replacing
// anything, synced there, before its name in tmp/ goes (moveParked). What can neither go nor go back, the path taken
// again or a call refused, stays in tmp/, ErrWaitsInTmp, for the reprise: nothing a program wrote is removed, and
// nothing is replaced.
func (d *Disk) dropTaken(op *Op, row *catalog.KnownCopy, place, path []string, tmp fsx.Dir, wanted func() bool) (stays, err error) {
	park := place[len(place)-1]
	taken, err := tmp.Stat(park)
	if err != nil {
		return nil, d.waitsInTmp(op, classify(err))
	}
	switch {
	case taken.Kind != fsx.KindFile || keyOf(&taken) != op.FileKey || !linked(row)(&taken):
		stays = fmt.Errorf("%w: its name held another file, or the copy written into, since the look", ErrGone)
	case wanted != nil && !wanted():
		stays = ErrLeftKept
	default:
		if err := tmp.Unlink(park); err != nil {
			return nil, d.waitsInTmp(op, classify(err))
		}
		d.machine.Checkpoint("unlinked")
		return nil, syncTmp(tmp)
	}
	if err := d.moveParked(place, path); err != nil {
		return nil, d.waitsInTmp(op, err)
	}
	d.machine.Checkpoint("given-back")
	return stays, nil
}

// waitsInTmp says that what a removal took into tmp/ is still there, for a reason: a disk lost stays one, and anything
// else leaves the operation planned.
func (d *Disk) waitsInTmp(op *Op, why error) error {
	if errors.Is(why, ErrDiskLost) {
		return why
	}
	slog.Warn("what the removal of a copy left took from its path waits in tmp/", "disk", d.ID, "op", op.ID, "path", op.Path, "error", why)
	return fmt.Errorf("%w: operation %d, %s: %w", ErrWaitsInTmp, op.ID, layout.PartName(op.ID), why)
}

// LeftAt says, for the reprise of an operation RemoveLeft runs, whether the copy it removes is gone from its path, once
// the folder of that path is synced, as a purge's reprise asks of the trash (specs.md §17.2): gone, it finished; the
// same inode, nothing happened; another file, nothing happened either, and what is there is not what it expected. What
// a removal that stopped left at the operation's name in tmp/ goes back to the path first (putBackLeft): the copy too,
// which then stays, as nothing says it is still what the move compared it with. ErrWaitsInTmp says that it cannot yet,
// and the operation stays planned.
func (d *Disk) LeftAt(op *Op) (gone, other bool, err error) {
	if err := d.Verify(); err != nil {
		return false, false, err
	}
	path := d.rootPlace(op.Path)
	if err := d.putBackLeft(op, path); err != nil {
		return false, false, err
	}
	if err := d.syncFolder(path[:len(path)-1]); err != nil {
		return false, false, err
	}
	st, there, err := d.stat(path)
	switch {
	case err != nil:
		return false, false, err
	case !there:
		return true, false, nil
	}
	return false, st.Kind != fsx.KindFile || keyOf(&st) != op.FileKey, nil
}

// putBackLeft settles what the removal of a copy left stopped with at its operation's name in <workdir>/tmp/, before
// its reprise looks at the path: a name there that the path leads to as well, a give-back stopped before that name
// went, goes alone; what is there alone goes back to the path, without replacing anything, synced there, then tmp/;
// and while the path holds another file, or cannot take it, it waits there, ErrWaitsInTmp. A reprise removes nothing a
// rename took: the copy goes back as a file saved does.
func (d *Disk) putBackLeft(op *Op, path []string) error {
	park := d.parkOf(op)
	parked, there, err := d.stat(park)
	if err != nil || !there {
		return err
	}
	at, taken, err := d.stat(path)
	switch {
	case err != nil:
		return err
	case taken && at.Ino == parked.Ino:
		return d.dropParked(park, keyOf(&parked), path)
	case taken:
		return d.waitsInTmp(op, fmt.Errorf("%w: %q", ErrPathTaken, op.Path))
	}
	if err := d.moveParked(park, path); err != nil {
		return d.waitsInTmp(op, err)
	}
	return nil
}

// ErrNoLink says that the driver would not give the file another name: hard links it does not make, or too many of
// them already. Nothing was made, and a program copies instead (specs.md §21.2).
var ErrNoLink = errors.New("the driver makes no other name for this file")

// LinkUser gives the regular file at a logical path a second name at another, on this disk, after the folders missing
// on the way to the new one, and never over anything: a hard link a user asked for (specs.md §21.2). fileKey is the
// inode of the file, as a look right before found it. The file, and the folder of the new name, are those c found, or
// one the walk made. It says what is at the new name then.
func (d *Disk) LinkUser(from, to string, fileKey string, like Like, c Checked) (fsx.Stat, error) {
	if err := d.Verify(); err != nil {
		return fsx.Stat{}, err
	}
	src := d.rootPlace(from)
	source, err := d.open(src[:len(src)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	defer source.close()
	name := src[len(src)-1]
	// The file that look found, and the check: what the old name leads to, before the link and after it.
	linked := func(st *fsx.Stat) error {
		if st.Kind != fsx.KindFile || keyOf(st) != fileKey {
			return fmt.Errorf("%w: %q leads to inode %d", ErrChanged, from, st.Ino)
		}
		return c.changed(from, st)
	}
	st, err := source.Stat(name)
	switch {
	case fsx.IsAbsent(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	if err := linked(&st); err != nil {
		return fsx.Stat{}, err
	}
	target, newName, err := d.userParent(to, like)
	if err != nil {
		return fsx.Stat{}, err
	}
	defer target.close()
	if err := c.madeIn(to, target); err != nil {
		return fsx.Stat{}, err
	}
	if err := d.refuseColliding(target.Dir, newName, ""); err != nil {
		return fsx.Stat{}, err
	}
	err = source.Link(name, target.Dir, newName)
	switch {
	case fsx.IsExisting(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrPathTaken, err)
	case fsx.IsNameRefused(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrNameRefused, err)
	case fsx.IsDiskLost(err):
		return fsx.Stat{}, lost(err)
	case fsx.IsAbsent(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		// EPERM, EMLINK, EOPNOTSUPP: no such name on this driver, as across two filesystems.
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrNoLink, err)
	}
	// What a name made leads to first, then its folder: on NTFS a file keeps its names in its own record too (§17.1).
	st, err = target.Stat(newName)
	switch {
	case fsx.IsAbsent(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	if err := linked(&st); err != nil {
		// The old name took another file between the look and the link, which the name made leads to: that name goes
		// again, the file keeping its old one (scrutineer's finding 9, 2026-12-09). A name that leads to another file
		// than the old name was taken since by someone else's, and stays theirs.
		if uerr := unlinkStray(source.Dir, name, target.Dir, newName, &st); uerr != nil {
			return fsx.Stat{}, errors.Join(err, uerr)
		}
		return fsx.Stat{}, err
	}
	if err := d.durable(target.Dir, newName); err != nil {
		return fsx.Stat{}, err
	}
	return st, nil
}

// unlinkStray removes a name a link just made, which leads to made, as long as the old name still leads to that file,
// which then keeps that one and every other it had: a name made for another file than the one asked for.
func unlinkStray(source fsx.Dir, name string, target fsx.Dir, newName string, made *fsx.Stat) error {
	old, err := source.Stat(name)
	switch {
	case fsx.IsAbsent(err):
		return nil
	case err != nil:
		return classify(err)
	case old.Ino != made.Ino || made.Nlink < 2:
		return nil
	}
	if err := target.Unlink(newName); err != nil && !fsx.IsAbsent(err) {
		return classify(err)
	}
	if err := target.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// RemoveUser removes a folder that holds nothing, or a symbolic link, at a logical path: a regular file goes to the
// trash, never this way (specs.md §21.2). What it removes, and its folder, are those c found.
func (d *Disk) RemoveUser(logical string, isFolder bool, c Checked) error {
	if err := d.refuseLeft(logical); err != nil {
		return err
	}
	if err := d.Verify(); err != nil {
		return err
	}
	path := d.rootPlace(logical)
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return classify(err)
	}
	defer parent.close()
	if err := c.changedFolder(parentOf(logical), parent.Dir); err != nil {
		return err
	}
	name := path[len(path)-1]
	st, err := parent.Stat(name)
	switch {
	case fsx.IsAbsent(err):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return classify(err)
	case isFolder && st.Kind != fsx.KindDir, !isFolder && st.Kind != fsx.KindSymlink:
		return ErrGone
	}
	// A name goes by its name, as POSIX removes one no other way: what another account puts there in the moment between
	// this look and the removal goes instead, which it could remove itself, having put it there.
	if err := c.changed(logical, &st); err != nil {
		return err
	}
	if isFolder {
		err = parent.Rmdir(name)
	} else {
		err = parent.Unlink(name)
	}
	switch {
	case fsx.IsAbsent(err):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case fsx.IsNotEmpty(err), fsx.IsExisting(err):
		return fmt.Errorf("%w: %w", ErrNotEmpty, err)
	case err != nil:
		return classify(err)
	}
	if err := parent.Sync(); err != nil {
		return lost(err)
	}
	return nil
}

// TouchParent gives the folder of a logical path the time now: what Atoll's own move to the trash keeps, a user's
// deletion through the view changes, as one on the disk would.
func (d *Disk) TouchParent(logical string, now fsx.Time) error {
	path := d.rootPlace(logical)
	parent, err := d.open(path[:len(path)-1])
	if err != nil {
		return classify(err)
	}
	defer parent.close()
	return restoreTime(parent.Dir, now)
}

// SetUserAttrs changes the owner, the mode, the size and the times of what is at a logical path, as a user asked:
// the owner first, which clears setuid and setgid; a symbolic link takes only an owner, and a folder no size. It
// changes what c found there, through a handle on it that finds it so. It says what is there then.
func (d *Disk) SetUserAttrs(logical string, a *UserAttrs, c Checked) (fsx.Stat, error) {
	if err := d.Verify(); err != nil {
		return fsx.Stat{}, err
	}
	path := d.rootPlace(logical)
	parent, err := d.open(path[:len(path)-1])
	switch {
	case fsx.IsAbsent(err), errors.Is(err, ErrOtherMount):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	defer parent.close()
	name := path[len(path)-1]
	st, err := parent.Stat(name)
	switch {
	case fsx.IsAbsent(err):
		return fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
	case err != nil:
		return fsx.Stat{}, classify(err)
	}
	if err := c.changed(logical, &st); err != nil {
		return fsx.Stat{}, err
	}
	uid, gid := st.Uid, st.Gid
	if a.UID != nil {
		uid = *a.UID
	}
	if a.GID != nil {
		gid = *a.GID
	}
	check := func(at *fsx.Stat) error {
		if at.Kind != st.Kind {
			return fmt.Errorf("%w: %q holds another kind of entry", ErrChanged, logical)
		}
		return c.changed(logical, at)
	}
	switch st.Kind {
	case fsx.KindSymlink:
		if a.UID != nil || a.GID != nil {
			given, err := parent.LchownIf(name, uid, gid, func(at *fsx.Stat) bool { return check(at) == nil })
			switch {
			case fsx.IsAbsent(err):
				return fsx.Stat{}, fmt.Errorf("%w: %w", ErrGone, err)
			case err == nil && !given:
				return fsx.Stat{}, fmt.Errorf("%w: %q holds another entry", ErrChanged, logical)
			}
			if err := owned(err, name); err != nil {
				return fsx.Stat{}, err
			}
		}
	case fsx.KindDir:
		err = d.setFolderAttrs(parent.Dir, name, a, uid, gid, check)
	case fsx.KindFile, fsx.KindOther:
		err = d.setFileAttrs(parent.Dir, name, a, uid, gid, check)
	}
	if err != nil {
		return fsx.Stat{}, err
	}
	after, err := parent.Stat(name)
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	return after, nil
}

// setFileAttrs changes a file through a handle on it, once check takes what that handle finds.
func (d *Disk) setFileAttrs(parent fsx.Dir, name string, a *UserAttrs, uid, gid uint32, check func(*fsx.Stat) error) error {
	w, err := parent.OpenWritable(name)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = w.Close() }()
	st, err := w.Info()
	if err != nil {
		return classify(err)
	}
	if err := check(&st); err != nil {
		return err
	}
	return setOpenAttrs(w, name, a, uid, gid)
}

func SetOpenFileAttrs(w fsx.WritableFile, name string, a *UserAttrs) (fsx.Stat, error) {
	st, err := w.Info()
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	uid, gid := st.Uid, st.Gid
	if a.UID != nil {
		uid = *a.UID
	}
	if a.GID != nil {
		gid = *a.GID
	}
	if err := setOpenAttrs(w, name, a, uid, gid); err != nil {
		return fsx.Stat{}, err
	}
	after, err := w.Info()
	if err != nil {
		return fsx.Stat{}, classify(err)
	}
	return after, nil
}

func setOpenAttrs(w fsx.WritableFile, name string, a *UserAttrs, uid, gid uint32) error {
	if a.UID != nil || a.GID != nil {
		if err := owned(w.SetOwner(uid, gid), name); err != nil {
			return err
		}
	}
	if a.Mode != nil {
		if err := w.SetMode(*a.Mode); err != nil {
			return classify(err)
		}
	}
	if a.Size != nil {
		if err := w.Truncate(*a.Size); err != nil {
			return classify(err)
		}
	}
	if a.Atime != nil || a.Mtime != nil {
		atime, mtime := fsx.OmitTime, fsx.OmitTime
		if a.Atime != nil {
			atime = *a.Atime
		}
		if a.Mtime != nil {
			mtime = *a.Mtime
		}
		if err := w.SetTimes(atime, mtime); err != nil {
			return classify(err)
		}
	}
	return nil
}

// setFolderAttrs changes a folder through a handle on it, once check takes what that handle finds.
func (d *Disk) setFolderAttrs(parent fsx.Dir, name string, a *UserAttrs, uid, gid uint32, check func(*fsx.Stat) error) error {
	dir, err := parent.OpenDir(name)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = dir.Close() }()
	if err := d.sameMount(dir); err != nil {
		return err
	}
	st, err := dir.Info()
	if err != nil {
		return classify(err)
	}
	if err := check(&st); err != nil {
		return err
	}
	if a.UID != nil || a.GID != nil {
		if err := owned(dir.SetOwner(uid, gid), name); err != nil {
			return err
		}
	}
	if a.Mode != nil {
		if err := dir.SetMode(*a.Mode); err != nil {
			return classify(err)
		}
	}
	if a.Mtime != nil {
		if err := dir.SetMtime(*a.Mtime); err != nil {
			return classify(err)
		}
	}
	return nil
}

// StatUser looks at a logical path on this disk, as the view checks what is there before it acts there for a user
// (specs.md §21.2): "" is the root itself, the folder <root>/ of the disk.
func (d *Disk) StatUser(logical string) (fsx.Stat, bool, error) {
	if logical == "" {
		return d.stat(components(d.config.Root))
	}
	return d.StatRoot(logical)
}

// StatTrash looks at a place of the trash, as the reprise of an operation that sent a copy there looks at it.
func (d *Disk) StatTrash(trashPath string) (fsx.Stat, bool, error) {
	return d.stat(d.trashPlace(trashPath))
}

// LookRoot looks at a logical path on this disk, with the target of the symbolic link there, when one is (fsx.LookAt).
func (d *Disk) LookRoot(logical string) (fsx.Stat, string, bool, error) {
	return d.look(d.rootPlace(logical), fsx.LookAt)
}
