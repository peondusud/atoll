// Package writer is what Atoll's own view writes on a user's behalf (specs.md §21.2): each operation on a file on one
// disk, a folder on every disk that holds it, each journaled in view_ops before it runs, and the passes of the daemon
// take it to the other copies.
package writer

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/watch"
)

// What the view answers a user, each the error a filesystem gives.
var (
	ErrExists = errors.New("a name is there")
	// ErrBusy says that a move of Atoll's own of the copy an open to write would write stayed planned past the wait
	// (specs.md §21.2, flaw 10): EBUSY, for the program to try again.
	ErrBusy      = errors.New("a move of Atoll's own of that copy is under way")
	ErrNotFound  = errors.New("no such name")
	ErrNotThere  = errors.New("the copy the view presents is not at that name on its disk yet")
	ErrNotFolder = errors.New("not a folder")
	ErrIsFolder  = errors.New("a folder")
	ErrNotEmpty  = errors.New("the folder holds something")
	// ErrRefused says that a disk that holds a copy refuses the name, would hold two that collide, or a path past its
	// branch's limit: nothing changes (specs.md §15.7, §15.8, §21.2).
	ErrRefused = errors.New("a disk that holds a copy refuses that name")
	// ErrCrossDisk says that a hard link cannot be made on the disk its file is presented from: as across two
	// filesystems, a program copies instead (specs.md §21.2). A rename onto a name presented from another disk is not
	// one: it replaces (the maintainer's decision 8 of 2026-12-09).
	ErrCrossDisk = errors.New("no hard link can be made on the disk of that file")
	ErrNoSpace   = errors.New("no disk the view may write to has room")
	// ErrInvalid says that a rename would move a folder into itself.
	ErrInvalid = errors.New("a folder cannot move into itself")
	// ErrWaits says that a folder's rename waits for something at or below its old name or its new one, as the
	// catalog and the view's journal say, and ErrHolderAway that a disk that holds the folder has no handle of the
	// view now: nothing changes, and as across two filesystems a program copies instead (specs.md §21.2, the gate).
	ErrWaits      = errors.New("something waits at or below that folder's names")
	ErrHolderAway = errors.New("a disk that holds that folder is not in service")
	// ErrHeld says that a file's rename, replacement or deletion of the view left planned holds the name, its old one,
	// which its reprise may give back to the file, or a replacement's new one (heldName): EBUSY, for the program to try again once the reprise
	// resolved it.
	ErrHeld = errors.New("an operation of the view left planned holds that name")
	// ErrNameLeftThere says that the disk a file's rename is made on holds something at the new name, which the view
	// presents nothing at, as the copy of a file deleted through the view that waits for its pass: nothing changes,
	// and as across two filesystems a program copies instead, the copy then made where the name is free (specs.md
	// §21.2; conformance/models/README.md, flaw 106, the maintainer's remedy of 2026-12-18, "elsewhere").
	ErrNameLeftThere = errors.New("the disk of that file holds something at the new name")
)

// Owner is who asks: the owner of what is made.
type Owner = view.Owner

// Writer writes what Atoll's own view is asked to, on a user's behalf.
type Writer struct {
	db        *sql.DB
	config    *config.Config
	machine   disks.Machine
	tree      *view.Tree
	handles   *Handles
	retention time.Duration
	minFree   value.MinFree
	log       *slog.Logger
	// mu lets one change of names run at a time: what each looks at before it changes must still hold when it does.
	mu sync.Mutex
	// par holds the copies written in parallel (specs.md §12.3).
	par *parts
	// moveOnENOSPC is view.move_on_enospc: a new file whose write runs out of space moves to another disk (specs.md
	// §21.2). writing holds, by path, each file Create made that is still open through the handle it gave, under mu.
	moveOnENOSPC bool
	writing      map[string]*File
	// tmpMade holds the disks whose <workdir>/tmp/ Create found or made in this run, and tmpRefused those that could
	// not make it, said once, under mu (ensureTmp).
	tmpMade    map[string]bool
	tmpRefused map[string]bool
	// ungated lets a folder's rename go without its gate (Ungated).
	ungated bool
	// held holds the rows of view_ops that work under way still answers for, though the writer's lock does not cover
	// it: a part being written or closed, a move during its copy. A check while the view runs resolves none of them
	// (Recheck).
	heldMu sync.Mutex
	held   map[int64]bool
	// opened counts, by row of view_ops, the handles open to write on the file it made or writes, under heldMu: the row
	// stays held open until the last of them closes, and no pass takes it in meanwhile (specs.md §21.2, flaw 10).
	opened map[int64]int
	// files holds each file Create or Open gave that its program has not closed, under heldMu, which LetGo reaches.
	files map[*File]struct{}
}

// openHandle counts a handle open to write on the file of a row held open, opened with ctx.
func (w *Writer) openHandle(ctx context.Context, f *File, id int64) {
	w.heldMu.Lock()
	defer w.heldMu.Unlock()
	w.opened[id]++
	f.held, f.holder, f.heldCtx = id, w, context.WithoutCancel(ctx)
}

// closeHandle counts a handle closed, and makes the row done once none is open on its file any more.
func (w *Writer) closeHandle(ctx context.Context, id int64) {
	w.heldMu.Lock()
	w.opened[id]--
	last := w.opened[id] <= 0
	if last {
		delete(w.opened, id)
	}
	w.heldMu.Unlock()
	if !last {
		return
	}
	if err := catalog.ReleaseViewOp(ctx, w.db, id); err != nil {
		// It stays held open until the view's next start, which lets go of every row so (Reprise).
		w.log.Warn("an operation of the view stays held open", "id", id, "error", err)
	}
}

// track keeps a file given to its program, until it closes it, for LetGo.
func (w *Writer) track(f *File) {
	w.heldMu.Lock()
	defer w.heldMu.Unlock()
	w.files[f] = struct{}{}
}

// untrack forgets a file its program closed.
func (w *Writer) untrack(f *File) {
	w.heldMu.Lock()
	defer w.heldMu.Unlock()
	delete(w.files, f)
}

// LetGo lets go of the files open to write on a disk its check found lost: what reaches one fails with EIO from then
// on, as a write to that disk would, the copies written in parallel with it go, and its descriptor is closed once no
// call on it is under way, so that nothing the view holds keeps that disk's mount alive, as ntfs-3g mounted again while
// its old mount is held mounts the dead superblock (specs.md §21.2, §22; the maintainer, 2026-12-05). Each stays its
// program's until it closes it, which ends it as any close does: the row of view_ops it holds open is let go of then.
// A file on another disk written in parallel to that one drops its parts there, and is written on. A call under way
// ends first, without holding back the check: each is let go of apart, which Wait waits for.
func (w *Writer) LetGo(disk string) {
	w.heldMu.Lock()
	list := make([]*File, 0, len(w.files))
	for f := range w.files {
		list = append(list, f)
	}
	w.heldMu.Unlock()
	for _, f := range list {
		w.par.finishing.Add(1)
		go func() {
			defer w.par.finishing.Done()
			f.letGo(disk)
		}()
	}
}

// forgetHandle counts a handle closed whose row is not let go of but undone.
func (w *Writer) forgetHandle(id int64) {
	w.heldMu.Lock()
	defer w.heldMu.Unlock()
	if w.opened[id]--; w.opened[id] <= 0 {
		delete(w.opened, id)
	}
}

// hold says that work under way answers for a row of the view's journal, until release.
func (w *Writer) hold(id int64) {
	w.heldMu.Lock()
	defer w.heldMu.Unlock()
	w.held[id] = true
}

func (w *Writer) release(id int64) {
	w.heldMu.Lock()
	defer w.heldMu.Unlock()
	delete(w.held, id)
}

func (w *Writer) isHeld(id int64) bool {
	w.heldMu.Lock()
	defer w.heldMu.Unlock()
	return w.held[id]
}

// New makes the writer of a view.
func New(db *sql.DB, c *config.Config, m disks.Machine, tree *view.Tree, handles *Handles, log *slog.Logger) (*Writer, error) {
	text, _ := c.Effective()["trash.retention"].(string)
	retention, err := value.ParseDuration(text)
	if err != nil {
		return nil, fmt.Errorf("trash.retention: %w", err)
	}
	minFree, err := c.MinFree()
	if err != nil {
		return nil, fmt.Errorf("placement.min_free: %w", err)
	}
	moveOnENOSPC, _ := c.Effective()["view.move_on_enospc"].(bool)
	return &Writer{db: db, config: c, machine: m, tree: tree, handles: handles, retention: retention, minFree: minFree, log: log,
		par: &parts{files: map[string]*parallel{}, rooms: map[string]*roomOf{}}, moveOnENOSPC: moveOnENOSPC, writing: map[string]*File{},
		tmpMade: map[string]bool{}, tmpRefused: map[string]bool{},
		held: map[int64]bool{}, opened: map[int64]int{}, files: map[*File]struct{}{}}, nil
}

// Tree gives what the writer looks at what the view presents through.
func (w *Writer) Tree() *view.Tree { return w.tree }

func (w *Writer) disk(id string) *config.Disk {
	for i := range w.config.Disks {
		if w.config.Disks[i].ID == id {
			return &w.config.Disks[i]
		}
	}
	return nil
}

// parentOf gives the folder a path is in, "" for one at the root.
func parentOf(path string) string {
	return path[:max(strings.LastIndexByte(path, '/'), 0)]
}

// folder says that a path presents a folder, as what is made or moved there needs.
func (w *Writer) folder(ctx context.Context, path string) error {
	n, err := w.tree.Lookup(ctx, path)
	switch {
	case err != nil:
		return fmt.Errorf("%w", err)
	case n == nil:
		return ErrNotFound
	case n.Kind != view.NodeDir:
		return ErrNotFolder
	}
	return nil
}

// like gives the mode and owner the view presents of a folder, for one a disk lacks on the way to what is made there.
func (w *Writer) like(ctx context.Context) ops.Like {
	return func(folder string) (*fsx.Stat, error) {
		n, err := w.tree.Lookup(ctx, folder)
		switch {
		case err != nil:
			return nil, fmt.Errorf("%w", err)
		case n == nil:
			return nil, ErrNotFound
		case n.Kind != view.NodeDir:
			return nil, ErrNotFolder
		}
		return &fsx.Stat{Kind: fsx.KindDir, Mode: n.Mode, Uid: n.UID, Gid: n.GID}, nil
	}
}

func (w *Writer) now() int64 { return w.machine.Now() }

// journal writes an operation of the view before it runs (invariant 12), with who asked it (specs.md §9).
func (w *Writer) journal(ctx context.Context, v *catalog.ViewOp, who Caller) error {
	v.AtNS = w.now()
	v.Asker = who.asker()
	if err := catalog.BeginViewOp(ctx, w.db, v); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// askedBy gives what a log line of an operation of the view says of who asked it: its uid and pid, as the journal
// records them, or nothing (specs.md §21.2).
func askedBy(v *catalog.ViewOp) []any {
	if v.Asker == nil {
		return nil
	}
	if v.Asker.PID == 0 {
		return []any{"uid", v.Asker.UID}
	}
	return []any{"uid", v.Asker.UID, "pid", v.Asker.PID}
}

// finish says what became of an operation: done, or undone when err says nothing happened. A disk that cannot be
// relied on leaves it planned, for the view's reprise (specs.md §17.1).
func (w *Writer) finish(ctx context.Context, v *catalog.ViewOp, err error) error {
	if errors.Is(err, ops.ErrDiskLost) {
		w.log.Warn("an operation of the view stays planned: its disk cannot be relied on",
			append([]any{"disk", v.Disk, "path", v.Path, "error", err}, askedBy(v)...)...)
		return err
	}
	state := catalog.OpDone
	if err != nil {
		state = catalog.OpUndone
	}
	if ferr := catalog.FinishViewOp(ctx, w.db, v, state, false, w.now()); ferr != nil {
		return errors.Join(err, fmt.Errorf("%w", ferr))
	}
	return err
}

// renameOp is the operation of ops the rename of a file journaled as v runs under, which its row names (migration 0035).
func renameOp(v *catalog.ViewOp) *ops.Op {
	return &ops.Op{ID: v.RenameOp, Disk: v.Disk, Kind: catalog.OpRename, Path: v.Path, Path2: v.Path2, FileKey: v.FileKey}
}

// renameOn runs, on its disk d, the rename of a file journaled as v: in one call where the driver has RENAME_NOREPLACE,
// v naming no operation; under the operation of ops v names where it has none, as ntfs-3g and lowntfs-3g, the file's
// old name going through <workdir>/tmp/ at that operation's name, as that of a rename of Atoll's own (specs.md §17.1,
// §21.2; the maintainer, 2026-12-10). c is what the rename's checks found, nil for a reprise.
func (w *Writer) renameOn(ctx context.Context, d *ops.Disk, v *catalog.ViewOp, c ops.Checked) error {
	if v.RenameOp == 0 {
		return d.RenameUser(v.Path, v.Path2, false, v.FileKey, w.like(ctx), c) //nolint:wrapcheck // ops says what failed
	}
	return d.RenameUserThrough(renameOp(v), w.like(ctx), c) //nolint:wrapcheck // ops says what failed
}

// finishRename is finish for the rename of a file on d. One that ran under an operation of ops, through tmp/, and
// failed is resolved at once, as its reprise would resolve it (ops.ResolveViewRename): nothing it took stays in tmp/,
// and its rows say what the disk holds, done when the file is at its new name whatever the failure said. What cannot
// be resolved yet stays planned, for the view's reprise: a disk that cannot be relied on, or a file the rename took
// from the old name, which is not the one it renamed, that waits in tmp/ for that name, taken by yet another; the
// caller is then answered by what the new name holds.
func (w *Writer) finishRename(ctx context.Context, d *ops.Disk, v *catalog.ViewOp, err error) error {
	if err == nil || v.RenameOp == 0 || errors.Is(err, ops.ErrDiskLost) {
		return w.finish(ctx, v, err)
	}
	done, rerr := d.ResolveViewRename(renameOp(v))
	switch {
	case rerr != nil:
		return w.renamePlanned(d, v, err, rerr)
	case done:
		return w.finish(ctx, v, nil)
	}
	return w.finish(ctx, v, err)
}

// renamePlanned answers the caller of a file's rename left planned under its operation of ops, why saying what keeps
// it so: the rename is made when the new name holds the file, and failed, as err says, otherwise.
func (w *Writer) renamePlanned(d *ops.Disk, v *catalog.ViewOp, err, why error) error {
	// A look that fails says nothing of the new name: the rename is then answered as it failed.
	moved, _ := holdsAt(d, v.Path2, v.FileKey)
	w.log.Warn("a rename through the view stays planned: what it left in tmp/ is its reprise's",
		append([]any{"disk", v.Disk, "from", v.Path, "to", v.Path2, "moved", moved, "error", why}, askedBy(v)...)...)
	switch {
	case moved:
		return nil
	case errors.Is(why, ops.ErrDiskLost):
		return why
	}
	return err
}

// finishHeld is finish for an operation whose file the view then holds open: held, rather than done.
func (w *Writer) finishHeld(ctx context.Context, v *catalog.ViewOp, err error) error {
	if err != nil {
		return w.finish(ctx, v, err)
	}
	if ferr := catalog.FinishViewOp(ctx, w.db, v, catalog.ViewHeld, false, w.now()); ferr != nil {
		return fmt.Errorf("%w", ferr)
	}
	return nil
}

// Create makes a new file, on the SSD cache when its policy says so, or on the disk placement.new_files picks
// (specs.md §12.4, §19, §21.2), and gives it open for writing, the caller's. The folder it is made in is checked on
// that disk, when it holds it.
func (w *Writer) Create(ctx context.Context, path string, mode uint32, who Caller) (*File, *view.Node, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.free(ctx, path); err != nil {
		return nil, nil, err
	}
	var f fsx.WritableFile
	var st fsx.Stat
	var v *catalog.ViewOp
	var disk string
	var cached bool
	p := &avoiding{disks: map[string]bool{}}
	for {
		var err error
		disk, err = w.landing(ctx, path, p.disks)
		if err != nil {
			return nil, nil, err
		}
		cached = disk != ""
		if !cached {
			if disk, err = w.placeFor(ctx, path, p.disks, 0); err != nil {
				return nil, nil, p.failed(err)
			}
		}
		a := asking(who)
		if err := w.mayCreate(ctx, a, disk, path); err != nil {
			return nil, nil, err
		}
		v = &catalog.ViewOp{Kind: catalog.ViewCreate, Disk: disk, Path: path}
		if err := w.journal(ctx, v, who); err != nil {
			return nil, nil, err
		}
		err = w.handles.Use(disk, func(d *ops.Disk) error {
			var err error
			f, st, err = d.CreateUserFile(path, mode, who.UID, who.GID, w.like(ctx), a.checked(disk))
			if err == nil {
				w.ensureTmp(d, disk)
			}
			return err //nolint:wrapcheck // ops says what failed
		})
		switch again, ferr := w.elsewhere(ctx, v, err, p); {
		case ferr != nil:
			return nil, nil, ferr
		case again:
			continue
		}
		// Made, the row is held open, as the file is through the handle it gives, until the last one closes (flaw 10).
		if err := w.finishHeld(ctx, v, err); err != nil {
			return nil, nil, err
		}
		break
	}
	file := &File{WritableFile: f, Disk: disk, Path: path, tracker: w}
	w.openHandle(ctx, file, v.ID)
	w.track(file)
	if !cached {
		file.par = w.startParallel(ctx, disk, path, who)
	}
	if w.moveOnENOSPC {
		// A new file, open through this handle alone: a write that runs out of space may move it (specs.md §21.2).
		file.w, file.ctx, file.who, file.movable = w, context.WithoutCancel(ctx), who, true
		w.writing[path] = file
	}
	return file, view.NodeOfStat(disk, &st, ""), nil
}

// ensureTmp makes <workdir>/tmp/ on a disk Create just made a new file on, once a run, with view.move_on_enospc: a
// write that runs out of space may move that file, and the removal of the copy it leaves, where the trash has no room
// for it, goes through tmp/, which a disk full by then cannot make (specs.md §21.2). After the file, so that a disk
// with one inode left gives it to the file. A disk that cannot make it is said once: a copy left there would stay.
func (w *Writer) ensureTmp(d *ops.Disk, disk string) {
	if !w.moveOnENOSPC || w.tmpMade[disk] {
		return
	}
	if err := d.EnsureTmp(); err != nil {
		if !w.tmpRefused[disk] {
			w.tmpRefused[disk] = true
			w.log.Warn("no tmp/ on a disk the view writes a new file to: a copy a move for room leaves there would stay at its path",
				"disk", disk, "error", err)
		}
		return
	}
	w.tmpMade[disk] = true
}

// Mkdir makes a new folder, where a new file would go.
func (w *Writer) Mkdir(ctx context.Context, path string, mode uint32, who Caller) (*view.Node, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.free(ctx, path); err != nil {
		return nil, err
	}
	p := &avoiding{disks: map[string]bool{}}
	for {
		disk, err := w.placeFor(ctx, path, p.disks, 0)
		if err != nil {
			return nil, p.failed(err)
		}
		a := asking(who)
		if err := w.mayCreate(ctx, a, disk, path); err != nil {
			return nil, err
		}
		v := &catalog.ViewOp{Kind: catalog.ViewMkdir, Disk: disk, Path: path, Folder: true, Holders: []string{disk}}
		if err := w.journal(ctx, v, who); err != nil {
			return nil, err
		}
		var st fsx.Stat
		err = w.handles.Use(disk, func(d *ops.Disk) error {
			var err error
			st, err = d.MakeUserFolder(path, mode, who.UID, who.GID, w.like(ctx), a.checked(disk))
			return err //nolint:wrapcheck // ops says what failed
		})
		switch again, ferr := w.elsewhere(ctx, v, err, p); {
		case ferr != nil:
			return nil, ferr
		case again:
			continue
		}
		// The journal keys the folder made, on its disk, before it is done: a removal of the view that cannot reach that
		// disk keys that folder there, the view's own, which a pass then takes away alone (specs.md §21.2;
		// conformance/models/README.md, flaw 54, the maintainer's remedy of 2026-12-08, "keyed-left"). The journal
		// failing, the operation stays planned, for the reprise to find the folder made.
		if err == nil {
			if kerr := catalog.KeyViewHolder(ctx, w.db, v.ID, disk, fmt.Sprintf("%d", st.Ino)); kerr != nil {
				return nil, fmt.Errorf("%w", kerr)
			}
		}
		if err := w.finish(ctx, v, err); err != nil {
			return nil, err
		}
		return view.NodeOfStat(disk, &st, ""), nil
	}
}

// Symlink makes a new symbolic link, where a new file would go.
func (w *Writer) Symlink(ctx context.Context, path, target string, who Caller) (*view.Node, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.free(ctx, path); err != nil {
		return nil, err
	}
	p := &avoiding{disks: map[string]bool{}}
	for {
		disk, err := w.placeFor(ctx, path, p.disks, 0)
		if err != nil {
			return nil, p.failed(err)
		}
		a := asking(who)
		if err := w.mayCreate(ctx, a, disk, path); err != nil {
			return nil, err
		}
		v := &catalog.ViewOp{Kind: catalog.ViewSymlink, Disk: disk, Path: path}
		if err := w.journal(ctx, v, who); err != nil {
			return nil, err
		}
		var st fsx.Stat
		err = w.handles.Use(disk, func(d *ops.Disk) error {
			var err error
			st, err = d.MakeUserSymlink(path, target, who.UID, who.GID, w.like(ctx), a.checked(disk))
			return err //nolint:wrapcheck // ops says what failed
		})
		switch again, ferr := w.elsewhere(ctx, v, err, p); {
		case ferr != nil:
			return nil, ferr
		case again:
			continue
		}
		if err := w.finish(ctx, v, err); err != nil {
			return nil, err
		}
		return view.NodeOfStat(disk, &st, target), nil
	}
}

// avoiding is what placement leaves out of something new the view makes: the disks it went elsewhere from, and taken,
// what the last of them that held something at its name answered, which the caller is answered when no other disk
// takes it.
type avoiding struct {
	disks map[string]bool
	taken error
}

// failed is what a caller is answered when placement finds no disk: that the path is taken, when a disk that held
// something at it was left out and no other has room, as before the remedy of flaw 106.
func (p *avoiding) failed(err error) error {
	if p.taken != nil && errors.Is(err, ErrNoSpace) {
		return p.taken
	}
	return err
}

// elsewhere says whether something new the view was making goes to another disk: on an NTFS disk, the folder it was to
// go in, or one on the way, held a name of its key that the catalog has no row of yet (ops.ErrNameCollides), a name a
// user made there directly or one the view made that no pass took in (specs.md §15.7, §21.2;
// conformance/models/README.md, flaw 24, the maintainer's remedy disk-key-look, 2026-11-25); or the disk held something
// at its name, or something that is no folder at the name of a folder above it, which the view presents nothing at
// (ops.ErrPathTaken), as the copy of a file deleted through the view that waits for its pass (flaw 106, the
// maintainer's remedy of 2026-12-18, "elsewhere"). The operation is undone, nothing having been made, and placement
// then leaves that disk out, as the plan leaves out one whose catalog knows such a name.
func (w *Writer) elsewhere(ctx context.Context, v *catalog.ViewOp, err error, p *avoiding) (bool, error) {
	taken := errors.Is(err, ops.ErrPathTaken)
	if !taken && !errors.Is(err, ops.ErrNameCollides) || p.disks[v.Disk] {
		return false, nil
	}
	why := "a name of the same key is on this one"
	if taken {
		why = "this one holds something at its name that the view does not present"
	}
	w.log.Info("something new through the view goes to another disk: "+why, "disk", v.Disk, "path", v.Path, "error", err)
	if ferr := w.finish(ctx, v, err); ferr != err { //nolint:errorlint // the very error given back says the journal took it
		return false, ferr
	}
	p.disks[v.Disk] = true
	if taken {
		p.taken = err
	}
	return true, nil
}

// free says that a path's folder presents a folder, and that nothing presents at the path, nor holds it (heldName).
func (w *Writer) free(ctx context.Context, path string) error {
	dir := parentOf(path)
	if dir != "" {
		if err := w.folder(ctx, dir); err != nil {
			return err
		}
	}
	n, err := w.tree.Lookup(ctx, path)
	switch {
	case err != nil:
		return fmt.Errorf("%w", err)
	case n != nil:
		return ErrExists
	}
	if err := w.heldName(ctx, path); err != nil {
		return err
	}
	return w.heldAway(ctx, path)
}

// heldAway says, ErrNoHandle, that the name it presents nothing at is a file's whose copy is on a disk held missing: a
// missing disk is never empty, and nothing is made or renamed there while it is away, as before a pass found it missing,
// when the view presented that file from it and could not write there (invariant 4; specs.md §21.2;
// conformance/models/README.md, flaw 162, the maintainer's remedy of 2026-12-22, "refuse"). Before, what the view put
// there landed on another disk, and was in conflict with the file once the disk came back, the view presenting the
// version before (the random test of the passes, seed 130342; in v0.1.1 too).
func (w *Writer) heldAway(ctx context.Context, path string) error {
	held, err := catalog.HeldOnMissing(ctx, w.db, path)
	switch {
	case err != nil:
		return fmt.Errorf("%w", err)
	case held:
		return ErrNoHandle
	}
	return nil
}

// knownBelow says, ErrNotEmpty, that the catalog holds a file whose row the view's operations place below a folder,
// whatever the view presents of it: a removal of the folder would leave it there on its disks, the pass never finding the
// folder empty, and the view would present nothing below it for good. What a program leaves there that the catalog does
// not know still goes by a pass, as before (specs.md §21.2; conformance/models/README.md, flaw 90, the maintainer's
// remedy of 2026-12-15, "no removal over a known file").
func (w *Writer) knownBelow(ctx context.Context, path string) error {
	rows, err := catalog.OpenViewOps(ctx, w.db)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	open := make([]view.Op, 0, len(rows))
	for i := range rows {
		open = append(open, view.OpOf(&rows[i]))
	}
	var under []string
	switch s := view.Resolve(open, path); s.Kind {
	case view.FromCatalog:
		under = s.Paths
	case view.FromDisk:
		under = []string{path}
	case view.Absent:
		return nil
	}
	for _, p := range under {
		files, err := catalog.FilePathsBelow(ctx, w.db, p)
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		for _, f := range files {
			if f == p {
				continue
			}
			if s := view.Resolve(open, path+f[len(p):]); s.Kind == view.FromCatalog && slices.Contains(s.Paths, f) {
				return ErrNotEmpty
			}
		}
	}
	return nil
}

// heldName says, ErrHeld, that a file's rename, replacement or deletion of the view left planned holds a name, its old
// one: the view presents nothing there, as the operation is to leave it, and its reprise may yet find it not made and
// undo it, the file back at that name. A replacement holds its new name too, where its reprise is to put the file, the
// copy it replaced in the trash. A folder's rename holds nothing: one left planned of a disk lost may be taken
// back through the view meanwhile, which flaw 41's remedy ("later-reached") resolves once that disk is back. Nothing is made, linked or renamed onto it meanwhile (specs.md §21.2;
// conformance/models/README.md, flaw 88, the maintainer's remedy of 2026-12-14, "hold the old name": before, a file of
// another disk took it through the view, and the reprise's undoing then left two files at one name, for good; flaw 89,
// his remedy of 2026-12-15, "hold the deleted name too": before, a new file made there was taken for a copy of the old
// one, hidden behind it; flaw 122, his remedy of 2026-12-19, "both names held, and undone if taken": before, what took the
// new name of a replacement kept its reprise from ending, the file hidden for good). A folder's removal holds nothing: it removes an empty folder, and one made again at its name
// merges with it.
func (w *Writer) heldName(ctx context.Context, path string) error {
	open, err := catalog.OpenViewOps(ctx, w.db)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	if slices.ContainsFunc(open, func(v catalog.ViewOp) bool {
		return v.State == catalog.OpPlanned && (v.Kind == catalog.ViewRename || v.Kind == catalog.ViewReplace || v.Kind == catalog.ViewUnlink) &&
			!v.Folder && (v.Path == path || v.Kind == catalog.ViewReplace && v.Path2 == path)
	}) {
		return ErrHeld
	}
	return nil
}

// landing gives the cache disk a new file lands on (specs.md §19): with Atoll's own view, cache.enabled and its policy's
// cache, read before its size is known, a cache disk the view may write to now, online or standby and neither readonly,
// draining nor failed, with room past min_free, whose filesystem takes the name with no collision and whose branch
// reaches it; the most room, then by position. "" when there is none: the cache is full, or not for this file, and it
// goes to a data disk. Only a file lands there: a folder or a symbolic link has no residency. A disk in avoid is left
// out.
func (w *Writer) landing(ctx context.Context, path string, avoid map[string]bool) (string, error) {
	settings, err := w.config.Cache()
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	if !settings.InView || !settings.Enabled || !w.config.Policy(path, nil).Cache {
		return "", nil
	}
	rows, err := catalog.ViewDisks(ctx, w.db)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	state := map[string]catalog.ViewDisk{}
	for _, r := range rows {
		state[r.ID] = r
	}
	best, bestRoom, bestPosition := "", int64(0), 0
	for i := range w.config.Disks {
		d := &w.config.Disks[i]
		r, known := state[d.ID]
		if !known || !r.Cache || d.State != "" || avoid[d.ID] || !w.handles.Has(d.ID) {
			continue
		}
		if r.State != string(solver.DiskOnline) && r.State != string(solver.DiskStandby) {
			continue
		}
		refused, err := w.refusedOn(ctx, d, path, "")
		if err != nil {
			return "", err
		}
		if refused {
			continue
		}
		capacity, free, err := w.machine.Space(d.Mount)
		if err != nil {
			w.log.Warn("the space of a disk cannot be read: nothing new goes there", "disk", d.ID, "error", err)
			continue
		}
		reserved, err := w.minFree.Reserved(capacity)
		if err != nil {
			return "", fmt.Errorf("%w", err)
		}
		room := free - reserved
		if room > 0 && (best == "" || room > bestRoom || room == bestRoom && r.Position < bestPosition) {
			best, bestRoom, bestPosition = d.ID, room, r.Position
		}
	}
	return best, nil
}

// candidate is a disk a new file may go to: the room it has past min_free and what it holds, for new_files, and how many
// files of its group it holds, for colocate.
type candidate struct {
	id       string
	fill     solver.Fill
	together int
	standby  bool
}

// placeFor picks the disk of something new, as for a replica's target (specs.md §12.4): a data disk the view may write
// to now, online or standby and neither readonly, draining nor failed, with room past min_free beyond need, whose
// filesystem takes the name with no collision the catalog knows of and whose branch reaches it, and not in avoid; the
// one that holds the most files of its group with colocate, then as placement.new_files says, online before standby,
// then by position. A disk is left out by avoid where a new file whose write ran out of space there moves from
// (§21.2), or where a name of its key no row says turned up right before (elsewhere).
// With no disk the view may write to at all, the answer is ErrNoHandle, the one of a write to such a disk; with one
// and none that takes it, ErrNoSpace.
func (w *Writer) placeFor(ctx context.Context, path string, avoid map[string]bool, need int64) (string, error) {
	rows, err := catalog.ViewDisks(ctx, w.db)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	newFiles, fillTo, err := watch.NewFilesOf(w.config)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	together := map[string]int{}
	colocate := w.config.Policy(path, nil).Colocate
	if folder, ok := solver.GroupFolder(path, colocate); ok {
		// A file counts with its own rule's colocate, as in the plan.
		same := func(other string) bool { return w.config.Policy(other, nil).Colocate == colocate }
		if together, err = catalog.GroupHolders(ctx, w.db, folder, colocate == solver.ColocateShow, same); err != nil {
			return "", fmt.Errorf("%w", err)
		}
	}
	state := map[string]catalog.ViewDisk{}
	for _, r := range rows {
		state[r.ID] = r
	}
	var list []candidate
	for i := range w.config.Disks {
		d := &w.config.Disks[i]
		r, known := state[d.ID]
		if !known || r.Cache || d.State != "" || avoid[d.ID] || !w.handles.Has(d.ID) {
			continue
		}
		if r.State != string(solver.DiskOnline) && r.State != string(solver.DiskStandby) {
			continue
		}
		refused, err := w.refusedOn(ctx, d, path, "")
		if err != nil {
			return "", err
		}
		if refused {
			continue
		}
		capacity, free, err := w.machine.Space(d.Mount)
		if err != nil {
			w.log.Warn("the space of a disk cannot be read: nothing new goes there", "disk", d.ID, "error", err)
			continue
		}
		reserved, err := w.minFree.Reserved(capacity)
		if err != nil {
			return "", fmt.Errorf("%w", err)
		}
		if room := free - reserved; room > max(need, 0) {
			list = append(list, candidate{id: d.ID, fill: solver.Fill{Room: room, Used: capacity - free, Capacity: capacity, Position: r.Position},
				together: together[d.ID], standby: r.State == string(solver.DiskStandby)})
		}
	}
	if len(list) == 0 {
		if len(w.handles.Disks()) == 0 {
			// The view may write to no disk at all now: a write refused, as one to a disk it may not write to, not a pool
			// with no room.
			return "", ErrNoHandle
		}
		return "", ErrNoSpace
	}
	slices.SortFunc(list, func(a, b candidate) int {
		if c := cmp.Compare(b.together, a.together); c != 0 {
			return c
		}
		if c := solver.CompareNew(newFiles, fillTo, 0, a.fill, b.fill); c != 0 {
			return c
		}
		if a.standby != b.standby {
			if a.standby {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.fill.Position, b.fill.Position)
	})
	return list[0].id, nil
}

// refusedOn says whether a disk refuses a name: its filesystem, the limit of its branch, and on NTFS a name it holds
// that collides with it, but for except and what is below it, which leaves as it comes (specs.md §15.7, §15.8).
func (w *Writer) refusedOn(ctx context.Context, d *config.Disk, path, except string) (bool, error) {
	problems, err := names.CheckPath(path, d.FS)
	if err != nil {
		return false, fmt.Errorf("%w", err)
	}
	fits, err := names.FitsBranch(d.Mount, d.Root, path)
	if err != nil {
		return false, fmt.Errorf("%w", err)
	}
	if len(problems) > 0 || !fits {
		return true, nil
	}
	if d.FS != names.NTFS {
		return false, nil
	}
	parts := strings.Split(path, "/")
	for i := range parts {
		taken, err := catalog.KeyTakenExcept(ctx, w.db, d.ID, strings.Join(parts[:i+1], "/"), except)
		if err != nil {
			return false, fmt.Errorf("%w", err)
		}
		if taken {
			return true, nil
		}
	}
	return false, nil
}

// moveWait is how long an open to write waits, a try at a time, while a move of Atoll's own of the copy it would write
// is planned: a move and its syncs take milliseconds, and one a stop left planned waits for the daemon's reprise.
var moveWait, moveTry = 10 * time.Second, 20 * time.Millisecond

// Open opens a file the view presents for writing: its original, the copy it presents, alone (specs.md §21.2), once
// the caller may write it there. The write is journaled once, until a pass takes it in, and held open until the last
// handle on it closes. While a move of Atoll's own of that copy is planned, as the SSD cache's transfer journals one
// (§19), it waits, then opens the copy the view presents once that move is over, another disk's when it went through:
// a write to a copy on its way to the trash would be lost with it (conformance/models/README.md, flaw 10).
func (w *Writer) Open(ctx context.Context, path string, n *view.Node, who Caller) (*File, error) {
	if n.Kind == view.NodeDir {
		return nil, ErrIsFolder
	}
	lookedAgain := false
	for waited := time.Duration(0); ; waited += moveTry {
		f, err := w.open(ctx, path, n, who)
		if (errors.Is(err, ops.ErrGone) || fsx.IsAbsent(err)) && !lookedAgain {
			// The copy the kernel looked up left its name since, as a move of Atoll's own leaves it once done: what the
			// view presents now is opened, once, as a read falls back to the next copy (flaws 9 and 10).
			lookedAgain = true
			again, lerr := w.tree.Lookup(ctx, path)
			if lerr == nil && again != nil && again.Kind == n.Kind && again.Disk != n.Disk {
				n = again
				continue
			}
		}
		if !errors.Is(err, catalog.ErrMovePlanned) {
			return f, err
		}
		if waited >= moveWait {
			return nil, fmt.Errorf("%w: %w", ErrBusy, err)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w", ctx.Err())
		case <-time.After(moveTry):
		}
		again, err := w.tree.Lookup(ctx, path)
		switch {
		case err != nil:
			return nil, fmt.Errorf("%w", err)
		case again == nil:
			return nil, ErrNotFound
		}
		n = again
	}
}

// open is one try of Open, under the writer's lock.
func (w *Writer) open(ctx context.Context, path string, n *view.Node, who Caller) (*File, error) {
	if n.Kind == view.NodeDir {
		return nil, ErrIsFolder
	}
	// A write of the content of a wildcard name on the type ntfs sets its whole volume read-only once written back
	// (measured): refused, as its move is (specs.md §15.8).
	if w.leftOn(w.disk(n.Disk), path) {
		return nil, ErrRefused
	}
	// One change of names at a time: a move of the file this opens again (specs.md §21.2) is over, or never starts.
	w.mu.Lock()
	defer w.mu.Unlock()
	if f := w.writing[path]; f != nil {
		// Opened again to be written, a new file is no longer one handle's: it never moves.
		f.again = true
		if f.Disk != n.Disk {
			// It moved since the kernel looked it up: what is opened is where it is now.
			moved, err := w.tree.Lookup(ctx, path)
			switch {
			case err != nil:
				return nil, fmt.Errorf("%w", err)
			case moved == nil:
				return nil, ErrNotFound
			}
			n = moved
		}
	}
	a := asking(who)
	if err := w.mayOn(a, n.Disk, path, n, view.AccessWrite); err != nil {
		return nil, err
	}
	// Opened again to be written, a file is no new file written once: its copies in parallel go.
	w.abandonAt(path, "opened again to be written")
	id, fresh, err := w.journalWrite(ctx, path, n, who, true)
	if err != nil {
		return nil, err
	}
	var f fsx.WritableFile
	err = w.handles.Use(n.Disk, func(d *ops.Disk) error {
		var err error
		f, _, err = d.OpenUserFile(path, a.checked(n.Disk))
		return err //nolint:wrapcheck // ops says what failed
	})
	file := &File{WritableFile: f, Disk: n.Disk, Path: path}
	// Counted before what failed is said, so that a row held open for nothing is let go of at once.
	if id != 0 {
		w.openHandle(ctx, file, id)
	}
	if err != nil {
		switch {
		case fresh:
			// Nothing was opened: the write it journaled is undone, never done, so that the view presents nothing from a
			// copy it could not open, one a move of Atoll's own took from its name among them (Open).
			w.forgetHandle(id)
			if uerr := catalog.FinishViewOp(ctx, w.db, &catalog.ViewOp{ID: id, Path: path}, catalog.OpUndone, false, w.now()); uerr != nil {
				return nil, errors.Join(err, fmt.Errorf("%w", uerr))
			}
		case id != 0:
			w.closeHandle(ctx, id)
		}
		return nil, err
	}
	file.tracker = w
	w.track(file)
	return file, nil
}

// journalWrite journals a write on a path's presented copy, unless one is open already that presents it from there.
// With held, for an open to write, the row is held open, and its id given, fresh when the row is new: one done already
// is held open again, and a new one waits while a move of Atoll's own of that copy is planned (catalog.ErrMovePlanned).
func (w *Writer) journalWrite(ctx context.Context, path string, n *view.Node, who Caller, held bool) (int64, bool, error) {
	open, err := catalog.OpenViewOps(ctx, w.db)
	if err != nil {
		return 0, false, fmt.Errorf("%w", err)
	}
	for i := len(open) - 1; i >= 0; i-- {
		v := &open[i]
		if v.Kind == catalog.ViewPart {
			// A part is in tmp/ of another disk, and nothing at the path.
			continue
		}
		touches := v.Path == path || v.Path2 == path || strings.HasPrefix(path, v.Path+"/") || (v.Path2 != "" && strings.HasPrefix(path, v.Path2+"/"))
		if !touches {
			continue
		}
		if (v.Kind == catalog.ViewWrite || v.Kind == catalog.ViewCreate) && v.Path == path && v.Disk == n.Disk {
			if !held {
				return 0, false, nil
			}
			if v.State == catalog.OpDone {
				if err := catalog.HoldViewOp(ctx, w.db, v.ID); err != nil {
					return 0, false, fmt.Errorf("%w", err)
				}
			}
			return v.ID, false, nil
		}
		break
	}
	v := &catalog.ViewOp{Kind: catalog.ViewWrite, Disk: n.Disk, Path: path, Folder: n.Kind == view.NodeDir}
	if held && !v.Folder {
		v.State = catalog.ViewHeld
	}
	if err := w.journal(ctx, v, who); err != nil {
		return 0, false, err
	}
	if v.State != catalog.ViewHeld {
		return 0, false, nil
	}
	return v.ID, true, nil
}

// Setattr changes what a user may change of a path: the owner, the mode, the size and the times. A file or a symbolic
// link changes on the disk it is presented from, a folder on every disk that holds it (specs.md §21.2), each once
// the caller may change it there.
func (w *Writer) Setattr(ctx context.Context, path string, n *view.Node, a *ops.UserAttrs, how Asked) (*view.Node, error) {
	if n.Kind == view.NodeDir && a.Size != nil {
		return nil, ErrIsFolder
	}
	if a.Size != nil && n.Kind != view.NodeDir && w.leftOn(w.disk(n.Disk), path) {
		// A change of its content's size is a write of it: refused, as an open to write is (specs.md §15.8).
		return nil, ErrRefused
	}
	if a.Size != nil {
		w.abandonAt(path, "truncated")
	}
	targets := []string{n.Disk}
	if n.Kind == view.NodeDir {
		w.mu.Lock()
		defer w.mu.Unlock()
		holders, err := w.folderHolders(ctx, path)
		if err != nil {
			return nil, err
		}
		targets = holders
	}
	if len(targets) == 0 {
		return nil, ErrNotFound
	}
	asker := asking(how.Caller)
	changes := map[string]*ops.UserAttrs{}
	for _, id := range targets {
		change, err := w.mayChange(asker, id, path, n, a, &how)
		switch {
		case errors.Is(err, ErrNoHandle):
			asker.noHandle(id)
		case err != nil:
			return nil, err
		default:
			changes[id] = change
		}
	}
	if len(changes) == 0 {
		// No disk it is on has the view's handle, as its checks found: nothing is journaled or changed, and the caller is
		// told so, as by a disk the view may not write to (the second review of 2026-12-09 of the day's fixes, its item
		// 4). Before, a write was journaled, and the caller told that it was not found.
		return nil, ErrNoHandle
	}
	if _, _, err := w.journalWrite(ctx, path, &view.Node{Kind: n.Kind, Disk: targets[0]}, how.Caller, false); err != nil {
		return nil, err
	}
	var first *fsx.Stat
	for _, id := range targets {
		change := changes[id]
		if change == nil {
			change = a
		}
		err := asker.use(w.handles, id, func(d *ops.Disk) error {
			st, err := d.SetUserAttrs(path, change, asker.checked(id))
			if err == nil && first == nil {
				first = &st
			}
			return err //nolint:wrapcheck // ops says what failed
		})
		switch {
		case errors.Is(err, ops.ErrChanged):
			// What the disk holds there is not what the check found: the caller is checked again on it, as the kernel
			// asks again on ESTALE.
			return nil, err
		case errors.Is(err, ops.ErrGone), errors.Is(err, ErrNoHandle):
		case err != nil:
			return nil, err
		}
	}
	if first == nil {
		return nil, ErrNotFound
	}
	target := ""
	if n.Kind == view.NodeSymlink {
		target = n.Target
	}
	return view.NodeOfStat(targets[0], first, target), nil
}

func (w *Writer) SetattrOpen(f *File, a *ops.UserAttrs, how Asked) (*view.Node, error) {
	st, err := f.Info()
	if err != nil {
		return nil, err
	}
	disk, change, asker := f.OnDisk(), *a, asking(how.Caller)
	found := view.AttrsOf(view.NodeOfStat(disk, &st, ""))
	err = changeChecked(&change, &how, func(acc *view.Access) (uint32, error) {
		acc.Disk = found
		return w.allowed(asker, disk, f.Path, acc)
	})
	if err != nil {
		return nil, err
	}
	after, err := ops.SetOpenFileAttrs(f, f.Path, &change)
	if err != nil {
		return nil, err //nolint:wrapcheck // ops says what failed
	}
	return view.NodeOfStat(disk, &after, ""), nil
}

// Link gives the file a path presents a second name, on the disk it is presented from, as a hard link on that disk
// (specs.md §21.2): the folders above the new name that the disk lacks are made as for what is new. ErrIsFolder for a
// folder, as on any filesystem; ErrCrossDisk when it cannot be made there, as across two filesystems, so that a
// program copies instead: a symbolic link, a disk the view may not write to now, a disk whose driver moves the file's
// modification time as it links it, a name that disk refuses, collides with one it holds, or puts past its branch's
// limit, or a driver that makes no such name. Each name is then a file of
// its own, which the passes replicate as any other, never as a link (specs.md §14, §15.1).
func (w *Writer) Link(ctx context.Context, from, to string, who Caller) (*view.Node, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.tree.Lookup(ctx, from)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w", err)
	case n == nil:
		return nil, ErrNotFound
	case n.Kind == view.NodeDir:
		return nil, ErrIsFolder
	case n.Kind != view.NodeFile:
		return nil, ErrCrossDisk
	}
	if err := w.free(ctx, to); err != nil {
		return nil, err
	}
	d := w.disk(n.Disk)
	if d == nil || !w.handles.Has(n.Disk) || w.linkMovesTimes(d) {
		return nil, ErrCrossDisk
	}
	refused, err := w.refusedOn(ctx, d, to, "")
	if err != nil {
		return nil, err
	}
	if refused {
		return nil, ErrCrossDisk
	}
	var made fsx.Stat
	a := asking(who)
	err = w.handles.Use(n.Disk, func(h *ops.Disk) error {
		st, found, err := h.StatRoot(from)
		switch {
		case err != nil:
			return err //nolint:wrapcheck // ops says what failed
		case !found:
			return ErrNotFound
		case st.Kind != fsx.KindFile:
			return ErrCrossDisk
		}
		if err := w.mayLink(ctx, a, h, from, n, &st, to); err != nil {
			return err
		}
		v := &catalog.ViewOp{Kind: catalog.ViewLink, Disk: n.Disk, Path: from, Path2: to, FileKey: fmt.Sprintf("%d", st.Ino)}
		if err := w.journal(ctx, v, who); err != nil {
			return err
		}
		made, err = h.LinkUser(from, to, v.FileKey, w.like(ctx), a.checked(n.Disk))
		return w.finish(ctx, v, err)
	})
	switch {
	case errors.Is(err, ops.ErrNameRefused), errors.Is(err, ops.ErrNoLink), errors.Is(err, ErrNoHandle), errors.Is(err, ops.ErrPathTaken):
		// What the disk holds at the new name, as a stale copy the view does not present, takes it there too. Not wrapped:
		// the view answers EXDEV for them all, as §21.2 says, and a path taken or a name refused would answer EEXIST or
		// EINVAL (flaw 106).
		return nil, fmt.Errorf("%w: %s", ErrCrossDisk, err.Error())
	case err != nil:
		return nil, err
	}
	return view.NodeOfStat(n.Disk, &made, ""), nil
}

// ErrXattrOnLink says that a symbolic link takes no extended attribute of the user. namespace, as Linux answers.
var ErrXattrOnLink = errors.New("a symbolic link takes no user. attribute")

// ErrXattrOfRoot says that the view keeps no extended attribute of its root, which stands for every disk's.
var ErrXattrOfRoot = errors.New("the view keeps no attribute of its root")

// SetXattr sets an extended attribute of the user. namespace on what a path presents, on a user's behalf, with the flags
// of setxattr(2) (specs.md §21.2): a file's on the copy it is presented from, its original, alone, a folder's on every
// disk that holds it. The pass that takes it in gives the file's other copies the same set. What the disk answers of
// the attribute, as EEXIST, ENODATA, ENOTSUP or E2BIG, passes as it is.
func (w *Writer) SetXattr(ctx context.Context, path string, n *view.Node, attr string, value []byte, flags int, who Caller) error {
	return w.changeXattr(ctx, path, n, who, func(d *ops.Disk, c ops.Checked) error {
		return d.SetUserXattr(path, attr, value, flags, c) //nolint:wrapcheck // ops says what failed
	})
}

// RemoveXattr removes an extended attribute of the user. namespace from what a path presents, as SetXattr sets one.
func (w *Writer) RemoveXattr(ctx context.Context, path string, n *view.Node, attr string, who Caller) error {
	return w.changeXattr(ctx, path, n, who, func(d *ops.Disk, c ops.Checked) error {
		return d.RemoveUserXattr(path, attr, c) //nolint:wrapcheck // ops says what failed
	})
}

// changeXattr changes an attribute on each disk the operation reaches, of what its check found there alone.
func (w *Writer) changeXattr(ctx context.Context, path string, n *view.Node, who Caller, change func(*ops.Disk, ops.Checked) error) error {
	switch {
	case path == "":
		return ErrXattrOfRoot
	case n.Kind == view.NodeSymlink:
		return ErrXattrOnLink
	}
	targets := []string{n.Disk}
	if n.Kind == view.NodeDir {
		w.mu.Lock()
		defer w.mu.Unlock()
		holders, err := w.folderHolders(ctx, path)
		if err != nil {
			return err
		}
		targets = holders
	}
	if len(targets) == 0 {
		return ErrNotFound
	}
	asker := asking(who)
	for _, id := range targets {
		switch err := w.mayOn(asker, id, path, n, view.AccessXattr); {
		case errors.Is(err, ErrNoHandle):
			asker.noHandle(id)
		case err != nil:
			return err
		}
	}
	if asker.blind[targets[0]] {
		// The disk whose answer is the caller's has no handle, as its check found: nothing is journaled or changed on
		// any disk (the second review of 2026-12-09 of the day's fixes, its item 4). Before, a folder's other holders
		// took the attribute, and the operation was undone.
		return ErrNoHandle
	}
	v := &catalog.ViewOp{Kind: catalog.ViewXattr, Disk: targets[0], Path: path, Folder: n.Kind == view.NodeDir}
	if n.Kind != view.NodeDir {
		// The file is found by its inode on that disk when a pass gives its other copies its attributes, wherever a
		// rename took it since.
		err := asker.use(w.handles, n.Disk, func(d *ops.Disk) error {
			st, found, err := d.StatRoot(path)
			switch {
			case err != nil:
				return err //nolint:wrapcheck // ops says what failed
			case !found:
				return ErrNotFound
			case !asker.checked(n.Disk).Holds(path, &st):
				return fmt.Errorf("%w: %s holds inode %d", ops.ErrChanged, path, st.Ino)
			}
			v.FileKey = fmt.Sprintf("%d", st.Ino)
			return nil
		})
		if err != nil {
			return err
		}
	}
	if err := w.journal(ctx, v, who); err != nil {
		return err
	}
	var first error
	for i, id := range targets {
		err := asker.use(w.handles, id, func(d *ops.Disk) error { return change(d, asker.checked(id)) })
		switch {
		case i == 0:
			first = err
		case err == nil, errors.Is(err, ops.ErrGone), errors.Is(err, ErrNoHandle):
		default:
			// A folder's attributes are no file's: no pass takes them to a disk that missed them (specs.md §21.2).
			w.log.Warn("a folder keeps an extended attribute on a disk", "disk", id, "path", path, "error", err)
		}
	}
	return w.finish(ctx, v, first)
}

// linkMovesTimes says whether a hard link made on a disk would move its file's modification time, as the kernel's ntfs
// driver of Linux 7.1 does when mounted with the type ntfs (specs.md §22): the view refuses such a link with EXDEV, so
// that the program copies, as the next pass would otherwise give every other copy that new time. A disk whose mount
// cannot be read now is refused too. Merge note: beta's disks.LinkMovesTimes(fstype), or (*ops.Disk).LinkMovesTimes(),
// says the same, and takes this one's place.
func (w *Writer) linkMovesTimes(d *config.Disk) bool {
	seen := w.machine.Mount(d.Mount)
	return seen.Entry == nil || seen.Entry.FSType == "ntfs"
}

// leftOn says whether a disk leaves as it is what it holds at one of these paths: it is mounted with the type ntfs, as
// its mount table says now, and a component of the path holds a wildcard character, which that driver cannot take out
// of its folder, by a rename, an unlink or an rmdir, nor write the content of, without setting its whole volume
// read-only (specs.md §15.8). The view refuses such a move, removal or write, EINVAL, before it journals anything; a
// disk whose mount cannot be read now is not one, as ops refuses a move or a removal again there.
func (w *Writer) leftOn(d *config.Disk, paths ...string) bool {
	if d == nil {
		return false
	}
	seen := w.machine.Mount(d.Mount)
	return seen.Entry != nil && disks.LeavesWildcards(seen.Entry.FSType) && slices.ContainsFunc(paths, names.HoldsWildcard)
}

// Unlink deletes what a path presents, but a folder: a file goes to the trash from the disk it is presented from,
// `deleted`, and the pass sends its other copies (specs.md §15.5, §21.2); a symbolic link is removed.
func (w *Writer) Unlink(ctx context.Context, path string, who Caller) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.abandonAt(path, "deleted")
	n, err := w.tree.Lookup(ctx, path)
	switch {
	case err != nil:
		return fmt.Errorf("%w", err)
	case n == nil:
		return ErrNotFound
	case n.Kind == view.NodeDir:
		return ErrIsFolder
	}
	a := asking(who)
	if err := w.mayDelete(ctx, a, n.Disk, path, n); err != nil {
		return err
	}
	if w.leftOn(w.disk(n.Disk), path) {
		return ErrRefused
	}
	if n.Kind == view.NodeSymlink {
		if err := w.there(n.Disk, path); err != nil {
			return err
		}
		v := &catalog.ViewOp{Kind: catalog.ViewUnlink, Disk: n.Disk, Path: path}
		if err := w.journal(ctx, v, who); err != nil {
			return err
		}
		err := w.handles.Use(n.Disk, func(d *ops.Disk) error { return d.RemoveUser(path, false, a.checked(n.Disk)) }) //nolint:wrapcheck // ops says what failed
		return w.finish(ctx, v, err)
	}
	v := &catalog.ViewOp{Kind: catalog.ViewUnlink, Disk: n.Disk, Path: path, Asker: who.asker()}
	return w.toTrash(ctx, v, path, "deleted", a.checked(n.Disk))
}

func (w *Writer) there(disk, path string) error {
	return w.handles.Use(disk, func(d *ops.Disk) error {
		switch _, found, err := d.StatRoot(path); {
		case err != nil:
			return err //nolint:wrapcheck // ops says what failed
		case !found:
			return ErrNotThere
		}
		return nil
	})
}

// folderHolds says that the folder of a path on a disk is the one c found there, when c looked at it: a name removed
// from it, to the trash, is removed from the folder the check let it be removed from, and from no other that holds a
// name of the same file (scrutineer's finding 9, 2026-12-09).
func folderHolds(d *ops.Disk, c ops.Checked, path string) error {
	dir := parentOf(path)
	if _, looked := c[dir]; !looked {
		return nil
	}
	st, found, err := d.StatUser(dir)
	switch {
	case err != nil:
		return err //nolint:wrapcheck // ops says what failed
	case !found || !c.Holds(dir, &st):
		return fmt.Errorf("%w: the folder of %s holds inode %d", ops.ErrChanged, path, st.Ino)
	}
	return nil
}

// toTrash journals an operation of the view that sends the copy a path presents to the trash, then sends it, and gives
// its folder the time now, as a deletion on that disk would (specs.md §17.1, §21.2): the copy c found there, in the
// folder it found, which the move to the trash knows by its inode, its size and its modification time from then on.
func (w *Writer) toTrash(ctx context.Context, v *catalog.ViewOp, path, reason string, c ops.Checked) error {
	return w.handles.Use(v.Disk, func(d *ops.Disk) error {
		st, found, err := d.StatRoot(path)
		switch {
		case err != nil:
			return err //nolint:wrapcheck // ops says what failed
		case !found:
			return ErrNotThere
		case st.Kind != fsx.KindFile:
			return ErrIsFolder
		case !c.Holds(path, &st):
			return fmt.Errorf("%w: %s holds inode %d", ops.ErrChanged, path, st.Ino)
		}
		if err := folderHolds(d, c, path); err != nil {
			return err
		}
		row, err := knownOf(path, &st)
		if err != nil {
			return err
		}
		now := w.now()
		v.FileKey, v.AtNS = row.FileKey.String, now
		op, err := catalog.BeginViewTrash(ctx, w.db, v, &catalog.TrashStart{
			Disk: v.Disk, Path: path, FileKey: row.FileKey.String, Size: row.Size, MtimeNS: row.MtimeNS, Reason: reason, NowNS: now,
			ExpiresNS: expires(now, w.retention),
		})
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		if _, err := d.ToTrash(op, row); err != nil {
			if moved, err := w.afterFailedTrash(ctx, d, v, op, row, err); !moved {
				return err
			}
		}
		if err := d.TouchParent(path, fsx.TimeOf(now)); err != nil {
			w.log.Warn("a folder keeps its time", "path", path, "error", err)
		}
		return w.finish(ctx, v, nil)
	})
}

// afterFailedTrash resolves a move of the view to the trash that failed, as the daemon's session does
// (trash.Session.afterFailedMove): a disk that cannot be relied on leaves it planned, for the view's reprise, and one
// on another mount moved nothing; anything else is resolved at once by the table of §17.2, against the look right
// before the move (specs.md §17.1, §21.2). It says whether the copy reached the trash after all, the operation then to
// finish; otherwise what the program gets, the operation undone or left planned.
func (w *Writer) afterFailedTrash(ctx context.Context, d *ops.Disk, v *catalog.ViewOp, op *ops.Op, row *catalog.KnownCopy, moveErr error) (bool, error) {
	if errors.Is(moveErr, ops.ErrDiskLost) || errors.Is(moveErr, ops.ErrOtherMount) {
		return false, w.finish(ctx, v, moveErr)
	}
	done, warn, err := d.ResolveViewTrash(ctx, w.db, op, row)
	switch {
	case errors.Is(err, ops.ErrDiskLost):
		return false, w.finish(ctx, v, err)
	case err != nil:
		w.log.Warn("an operation of the view stays planned", append([]any{"disk", d.ID, "path", v.Path, "error", err}, askedBy(v)...)...)
		return false, errors.Join(moveErr, fmt.Errorf("%w", err))
	case done:
		return true, nil
	}
	if ferr := catalog.FinishViewOp(ctx, w.db, v, catalog.OpUndone, warn, w.now()); ferr != nil {
		return false, errors.Join(moveErr, fmt.Errorf("%w", ferr))
	}
	return false, moveErr
}

// knownOf is what a look found of a copy, as the row an operation compares it with right before it moves it.
func knownOf(path string, st *fsx.Stat) (*catalog.KnownCopy, error) {
	found, err := watch.FileFrom(path, st)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return &catalog.KnownCopy{
		Path: path, FilePath: path,
		Size:    sql.NullInt64{Int64: found.Size, Valid: true},
		MtimeNS: sql.NullInt64{Int64: found.MtimeNS, Valid: true},
		CtimeNS: sql.NullInt64{Int64: found.CtimeNS, Valid: true},
		BtimeNS: nullOf(found.BtimeNS),
		FileKey: sql.NullString{String: found.FileKey, Valid: true},
	}, nil
}

func nullOf(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

// expires is when an entry sent to the trash at now leaves it, or the largest time §9 holds when that is past it.
func expires(now int64, retention time.Duration) int64 {
	if int64(retention) > math.MaxInt64-now {
		return math.MaxInt64
	}
	return now + int64(retention)
}

// Rmdir removes a folder that presents nothing below it, from every disk where it is empty; a pass removes it from
// the others once nothing is left there (specs.md §21.2).
func (w *Writer) Rmdir(ctx context.Context, path string, who Caller) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.tree.Lookup(ctx, path)
	switch {
	case err != nil:
		return fmt.Errorf("%w", err)
	case n == nil:
		return ErrNotFound
	case n.Kind != view.NodeDir:
		return ErrNotFolder
	}
	children, err := w.tree.List(ctx, path)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	if len(children) > 0 {
		return ErrNotEmpty
	}
	if err := w.knownBelow(ctx, path); err != nil {
		return err
	}
	holders, err := w.folderHolders(ctx, path)
	if err != nil {
		return err
	}
	if len(holders) == 0 {
		return ErrNotFound
	}
	asker := asking(who)
	for _, id := range holders {
		switch err := w.mayDelete(ctx, asker, id, path, n); {
		case errors.Is(err, ErrNoHandle):
			asker.noHandle(id)
		case err != nil:
			return err
		}
		if w.leftOn(w.disk(id), path) {
			return ErrRefused
		}
	}
	v := &catalog.ViewOp{Kind: catalog.ViewRmdir, Disk: holders[0], Path: path, Folder: true, Holders: slices.Clone(holders)}
	if err := w.journal(ctx, v, who); err != nil {
		return err
	}
	// went says whether the removal went on to a holder, now or by a pass; changed, the holders that held at the name
	// another folder than the check found.
	went := false
	var changed error
	for _, id := range holders {
		// The journal keys each holder's folder before the view removes it there: a pass takes away from a disk the
		// removal skipped only that folder, and a folder made at that name since, a user's or the view's, stays (specs.md
		// §21.2; conformance/models/README.md, flaw 54 and observation 13, the maintainer's remedy of 2026-12-08,
		// "keyed-left").
		err := asker.use(w.handles, id, func(d *ops.Disk) error {
			st, found, err := d.StatRoot(path)
			switch {
			case err != nil:
				return err //nolint:wrapcheck // ops says what failed
			case !found:
				return ops.ErrGone
			case !asker.checked(id).Holds(path, &st):
				// Another account's folder, put at the name since the check, stays, as one made there since does, and so
				// does a file, a symbolic link or a FIFO, which read as the folder gone before (the second review of
				// 2026-12-09 of the day's fixes, its item 6).
				return fmt.Errorf("%w: %s holds inode %d", ops.ErrChanged, path, st.Ino)
			case st.Kind != fsx.KindDir:
				return ops.ErrGone
			}
			if err := catalog.KeyViewHolder(ctx, w.db, v.ID, id, fmt.Sprintf("%d", st.Ino)); err != nil {
				return fmt.Errorf("%w", err)
			}
			return d.RemoveUser(path, true, asker.checked(id)) //nolint:wrapcheck // ops says what failed
		})
		switch {
		case err == nil, errors.Is(err, ops.ErrNotEmpty):
			went = true
		case errors.Is(err, ops.ErrChanged):
			// Another account's folder, put at the name since the check, stays there (scrutineer's finding 9 and its
			// review, 2026-12-09).
			w.log.Warn("a folder removed through the view stays on a disk that holds there what its check did not find", "disk", id, "path", path, "error", err)
			changed = errors.Join(changed, err)
		case errors.Is(err, ops.ErrGone):
		case errors.Is(err, ops.ErrDiskLost):
			return w.finish(ctx, v, err)
		case errors.Is(err, ErrNoHandle):
			w.keyLeft(ctx, v, id)
			w.log.Warn("a folder removed through the view stays on a disk it holds no handle on, for a pass", "disk", id, "path", path)
			went = true
		default:
			w.log.Warn("a folder removed through the view stays on a disk, for a pass", "disk", id, "path", path, "error", err)
			went = true
		}
	}
	if !went && changed != nil {
		// Removed nowhere, and another folder at the name since the check: the caller is told so, ESTALE, and the kernel
		// looks the path up again and asks once more. Before, it was told the folder was removed, though it stayed.
		return w.finish(ctx, v, changed)
	}
	return w.finish(ctx, v, nil)
}

// keyLeft keys, of a folder's removal, the folder a disk the view holds no handle on keeps at the name, the one a pass
// takes away there once it is empty: the folder the view's own last operation there put, as its journal keyed it, else
// the one the disk's entry records there (catalog.ViewLeftKey; the maintainer's remedy of 2026-12-08, "keyed-left").
// The entry may record a folder a rename of the view took away from that name while the disk's walk waited there, and
// the view's own folder made there since is the one it removes. Unkeyed, the folder stays: a pass takes none away it
// cannot know.
func (w *Writer) keyLeft(ctx context.Context, v *catalog.ViewOp, disk string) {
	key, err := catalog.ViewLeftKey(ctx, w.db, v.ID, disk, v.Path)
	if err == nil && key != "" {
		err = catalog.KeyViewHolder(ctx, w.db, v.ID, disk, key)
	}
	if err != nil {
		w.log.Warn("a folder removed through the view stays unkeyed on a disk it holds no handle on", "disk", disk, "path", v.Path, "error", err)
	}
}

// Rename moves what a path presents to another (specs.md §21.2): a file on the disk it is presented from, a folder on
// every disk that holds it. It is refused when a disk that holds a copy refuses the new name. Onto a name the view
// presents, a copy of the file there goes to the trash first, `overwritten`: the one the rename lands on, on the
// source's disk, or, where that disk holds none at the name, the one presented, on the disk it is presented from
// (replacedOn; the maintainer's decision 8 of 2026-12-09: before, a name presented from another disk than the source's
// was refused, ErrCrossDisk, and an atomic save whose temporary file landed on another disk failed).
func (w *Writer) Rename(ctx context.Context, from, to string, noReplace bool, who Caller) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.tree.Lookup(ctx, from)
	switch {
	case err != nil:
		return fmt.Errorf("%w", err)
	case n == nil:
		return ErrNotFound
	case from == to:
		return nil
	case n.Kind == view.NodeDir && strings.HasPrefix(to, from+"/"):
		return ErrInvalid
	}
	if n.Kind != view.NodeDir {
		w.abandonAt(from, "renamed")
	}
	if dir := parentOf(to); dir != "" {
		if err := w.folder(ctx, dir); err != nil {
			return err
		}
	}
	t, err := w.tree.Lookup(ctx, to)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	replace := t != nil
	switch {
	case replace && noReplace, replace && n.Kind == view.NodeDir:
		return ErrExists
	case replace && t.Kind == view.NodeDir:
		return ErrIsFolder
	}
	if err := w.heldName(ctx, to); err != nil {
		return err
	}
	if !replace {
		if err := w.heldAway(ctx, to); err != nil {
			return err
		}
	}
	var holders []string
	if n.Kind == view.NodeDir {
		holders, err = w.folderHolders(ctx, from)
	} else {
		holders, err = w.fileHolders(ctx, from, n)
	}
	if err != nil {
		return err
	}
	a := asking(who)
	if err := w.refusedBy(ctx, a, holders, from, to, n.Kind == view.NodeDir); err != nil {
		return err
	}
	acting := []string{n.Disk}
	if n.Kind == view.NodeDir {
		acting = holders
	}
	if err := w.mayRename(ctx, a, acting, from, to, n, t); err != nil {
		return err
	}
	if n.Kind == view.NodeDir {
		return w.renameFolder(ctx, holders, from, to, who, a)
	}
	if a.blind[n.Disk] {
		// Its check found no handle on the file's disk: as with none, though the view took one since.
		return ErrNoHandle
	}
	trash := n.Disk
	// The file the view presents at the name, which a replacement journals (flaw 148).
	var presented int64
	if replace {
		if presented, err = w.tree.FileAt(ctx, to); err != nil {
			return fmt.Errorf("%w", err)
		}
		if t.Disk != n.Disk {
			if t.Kind == view.NodeFile {
				if err := w.sendOnward(ctx, a, n.Disk, from, to, presented); err != nil {
					return err
				}
			}
			if trash, err = w.replacedOn(ctx, a, n.Disk, to, t); err != nil {
				return err
			}
		}
	}
	return w.renameFile(ctx, n.Disk, trash, from, to, replace, presented, who, a)
}

// replacedOn gives the disk whose copy a rename onto a name presented from another disk than its source's sends to the
// trash (specs.md §21.2; the maintainer's decision 8 of 2026-12-09): the source's, where the rename's checks found
// something at the name there, which the rename lands on; otherwise the disk the name is presented from, once the
// caller may make the name on the source's disk, as a new name is made there, and remove it from the other, as a
// deletion removes one. ErrNoHandle where the view holds no handle on that other disk: nothing is looked at there,
// and nothing changes.
func (w *Writer) replacedOn(ctx context.Context, a *asker, disk, to string, t *view.Node) (string, error) {
	if at := a.checked(disk)[to]; at.Found {
		if t.Kind == view.NodeSymlink || at.Kind == fsx.KindSymlink {
			// A symbolic link at the name on one of the two disks, behind or before what the other holds: nothing moves, and
			// the caller copies, as across two filesystems.
			return "", ErrNameLeftThere
		}
		return disk, nil
	}
	if err := w.mayCreate(ctx, a, disk, to); err != nil {
		return "", err
	}
	if err := w.mayDelete(ctx, a, t.Disk, to, t); err != nil {
		return "", err
	}
	return t.Disk, nil
}

func (w *Writer) sendOnward(ctx context.Context, a *asker, disk, from, to string, replacing int64) error {
	c := a.checked(disk)
	if at := c[to]; !at.Found || at.Kind != fsx.KindFile || at.Ino == c[from].Ino {
		return nil
	}
	name, err := w.tree.NameOfCopy(ctx, disk, to)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	if name == "" {
		return nil
	}
	return a.use(w.handles, disk, func(d *ops.Disk) error {
		if err := w.makeRoomAt(ctx, d, name, replacing); err != nil {
			return err
		}
		op, err := catalog.BeginRename(ctx, w.db, disk, to, name, fmt.Sprintf("%d", c[to].Ino), w.now())
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		moved := d.RenameUserThrough(op, w.like(ctx), c)
		done := moved == nil
		if !done {
			if errors.Is(moved, ops.ErrDiskLost) || errors.Is(moved, ops.ErrOtherMount) {
				return moved
			}
			if done, err = d.ResolveViewRename(op); err != nil {
				return errors.Join(moved, err)
			}
		}
		if !done {
			w.log.Warn("a copy of another file stays at a name", "disk", disk, "path", to, "to", name, "error", moved)
			if err := catalog.Undo(ctx, w.db, op, false, w.now()); err != nil {
				return fmt.Errorf("%w", err)
			}
			return nil
		}
		if err := catalog.CarryRename(ctx, w.db, op); err != nil {
			return fmt.Errorf("%w", err)
		}
		a.saw(disk, to, &fsx.Stat{}, false)
		return nil
	})
}

func (w *Writer) makeRoomAt(ctx context.Context, d *ops.Disk, name string, replacing int64) error {
	row, err := w.tree.ReplacedCopyAt(ctx, d.ID, name, replacing)
	if err != nil || row == nil {
		return err //nolint:wrapcheck // the tree says what failed
	}
	now := w.now()
	op, err := catalog.BeginTrash(ctx, w.db, &catalog.TrashStart{
		Disk: d.ID, Path: name, FileKey: row.FileKey.String, Size: row.Size, MtimeNS: row.MtimeNS, Reason: catalog.ReasonOverwritten,
		NowNS: now, ExpiresNS: expires(now, w.retention),
	})
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	moved, err := d.ToTrash(op, row)
	if err == nil {
		if err := catalog.FinishTrash(ctx, w.db, op, nil, moved.Links()); err != nil {
			return fmt.Errorf("%w", err)
		}
		return nil
	}
	if errors.Is(err, ops.ErrDiskLost) || errors.Is(err, ops.ErrOtherMount) {
		return err //nolint:wrapcheck // ops says what failed
	}
	w.log.Warn("a copy the view replaced stays at a name", "disk", d.ID, "path", name, "error", err)
	if _, err := d.ResolveNow(ctx, w.db, op, w.now(), w.retention); err != nil {
		return err //nolint:wrapcheck // ops says what failed
	}
	return nil
}

// gate holds a folder's rename back (specs.md §21.2, the gate; the maintainer, 2026-12-09, "garder l'actuelle et
// simplifier"): ErrWaits while anything waits at or below either name, as the catalog and the view's journal say, and
// ErrHolderAway while a disk that holds the folder, as they say, the catalog's copies below it included, has no handle
// of the view, or had none when the rename's checks looked there, though the view took one since: they looked at
// nothing there (the second review of 2026-12-09 of the day's fixes, its items 1 and 2). What follows the gate stays
// for what it cannot know: a holder lost during the rename, a user acting directly on a disk, atoll mount stopped
// short. It runs under mu, so that what it read of the view still holds at the rename, and it journals the rename, v,
// in the transaction that reads the catalog (catalog.BeginFolderRename), so that what it read there does too: the
// daemon, another process, writes nothing of those names between the two (the review of 2026-12-09). Before, the look
// and the journal's row were two transactions, and a copy below the folder a pass found changed between them, or a
// job it started there, did not hold the rename back. The disks the view may write to are read before the
// transaction: a handle's lock is never waited for with the catalog held, which a use of that handle may wait for.
func (w *Writer) gate(ctx context.Context, v *catalog.ViewOp, who Caller, a *asker) error {
	if w.ungated {
		return w.journal(ctx, v, who)
	}
	v.AtNS = w.now()
	v.Asker = who.asker()
	up := map[string]bool{}
	for _, id := range w.handles.Disks() {
		up[id] = !a.blind[id]
	}
	lost, err := w.lostForGood(ctx)
	if err != nil {
		return err
	}
	err = catalog.BeginFolderRename(ctx, w.db, v, func(waits bool, below []string) error {
		if waits {
			return ErrWaits
		}
		for _, id := range append(slices.Clone(v.Holders), below...) {
			if !up[id] && !lost[id] {
				return ErrHolderAway
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// Ungated lets the writer rename a folder without its gate, as before it, for the tests of what follows the gate:
// what a holder lost during the rename, a user acting directly on a disk or atoll mount stopped short still reach.
// Nothing else calls it.
func (w *Writer) Ungated() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ungated = true
}

// refusedBy refuses a rename that a disk holding a copy at or below the old name would refuse: the new name, and below
// a folder the longest path it holds there, which must still reach its branch. It is the first of the rename's checks,
// whose disks with no handle a records.
func (w *Writer) refusedBy(ctx context.Context, a *asker, holders []string, from, to string, isFolder bool) error {
	for _, id := range holders {
		d := w.disk(id)
		if d == nil {
			continue
		}
		if w.leftOn(d, from, to) {
			return ErrRefused
		}
		refused, err := w.refusedOn(ctx, d, to, from)
		if err != nil {
			return err
		}
		if !refused && isFolder {
			longest, err := catalog.LongestBelow(ctx, w.db, id, from)
			if err != nil {
				return fmt.Errorf("%w", err)
			}
			refused = longest > 0 && len(d.Mount)+1+len(d.Root)+1+longest-len(from)+len(to) > names.MaxBranchPathBytes
		}
		if refused {
			return ErrRefused
		}
		if err := w.collidesOn(a, id, d, from, to); err != nil {
			return err
		}
	}
	return nil
}

// collidesOn refuses a rename on an NTFS disk that holds what moves when that disk holds, at the new name or on the way
// to it, a name of its key no row says yet, a user's made there directly or one the view made that no pass took in: the
// catalog's keys cannot answer for it, and the disk can, before any disk is asked to rename, so that the rename goes on
// every disk or on none (specs.md §15.7; conformance/models/README.md, flaw 24, the maintainer's remedy disk-key-look,
// 2026-11-25). Each rename checks it again right before it runs. A disk not open now has nothing to rename: a records
// it as one this check found no handle on, though the view takes one there before the rename, which then acts there on
// nothing, and the gate holds a folder's rename back for it (the second review of 2026-12-09 of the day's fixes, its
// item 2). Before, the rename went on there unlooked at, or on the other disks alone once that one refused the name.
func (w *Writer) collidesOn(a *asker, id string, d *config.Disk, from, to string) error {
	if d.FS != names.NTFS {
		return nil
	}
	err := w.handles.Use(id, func(h *ops.Disk) error {
		_, _, err := h.LookAt(to, from)
		return err //nolint:wrapcheck // ops says what failed
	})
	switch {
	case errors.Is(err, ops.ErrNameRefused):
		return ErrRefused
	case errors.Is(err, ErrNoHandle):
		a.noHandle(id)
		return nil
	}
	return err
}

// renameFile renames, on its disk, the file a's checks found at from; with replace, onto a name the view presents, a
// copy of whose file goes to the trash first on the disk trash names: the one the checks found at to on the rename's
// disk, or the one they found there on another, where the rename's disk holds nothing at to.
func (w *Writer) renameFile(ctx context.Context, disk, trash, from, to string, replace bool, presented int64, who Caller, a *asker) error {
	c := a.checked(disk)
	return w.handles.Use(disk, func(d *ops.Disk) error {
		st, found, err := d.StatRoot(from)
		switch {
		case err != nil:
			return err //nolint:wrapcheck // ops says what failed
		case !found:
			return ErrNotThere
		case !c.Holds(from, &st):
			return fmt.Errorf("%w: %s holds inode %d", ops.ErrChanged, from, st.Ino)
		}
		key := fmt.Sprintf("%d", st.Ino)
		if !replace {
			v := &catalog.ViewOp{Kind: catalog.ViewRename, Disk: disk, Path: from, Path2: to, FileKey: key, ThroughTmp: d.MovesThroughTmp()}
			if err := w.journal(ctx, v, who); err != nil {
				return err
			}
			err := w.finishRename(ctx, d, v, w.renameOn(ctx, d, v, c))
			if errors.Is(err, ops.ErrPathTaken) {
				// The disk holds something at the new name, which the view presents nothing at, as the copy of a file
				// deleted through the view that waits for its pass: as across two filesystems, a program copies, the
				// copy then made where the name is free (flaw 106, "elsewhere"). Before, EEXIST.
				return fmt.Errorf("%w: %s", ErrNameLeftThere, err.Error())
			}
			return err
		}
		if trash == disk {
			return w.replace(ctx, d, d, from, to, key, presented, who, c, c)
		}
		// The copy presented goes, on its own disk: this one still holds nothing at the name, as the rename's checks
		// found, so that the rename lands on nothing once that copy is in the trash; nor does it hold, at the name of
		// a folder above, something that is no folder: the folders missing on the way are made as the rename runs, and
		// one whose name is taken could not be, the rename then failing once that copy is in the trash, and again at
		// each reprise. Refused here, nothing changes: something at the name itself came since the checks, and the
		// caller asks again; a name taken above it is the path taken.
		switch taken, _, err := d.LookAt(to, from); {
		case err != nil:
			return err //nolint:wrapcheck // ops says what failed
		case taken:
			if _, found, _ := d.StatRoot(to); found {
				return fmt.Errorf("%w: %s holds something on %s since the check", ops.ErrChanged, to, disk)
			}
			return fmt.Errorf("%w: %s holds no folder on the way to %s", ops.ErrPathTaken, disk, to)
		}
		return w.handles.Use(trash, func(t *ops.Disk) error {
			return w.replace(ctx, d, t, from, to, key, presented, who, c, a.checked(trash))
		})
	})
}

// replace sends a copy of the file at to to the trash, `overwritten`, then renames from onto its name on d, as one
// operation of the view: the copy the rename lands on, t being d, or, where d holds none at the name, the one
// presented, on its own disk t, journaled as the replacement's operation of ops on that disk (specs.md §21.2; the
// maintainer's decision 8 of 2026-12-09). c is what the rename's checks found on d, and ct what they found on t. A
// rename that fails once the copy is in the trash is resolved at once when its disk says it cannot be made (unmade),
// and otherwise leaves the operation planned, for the view's reprise. presented is the file of the catalog the view
// presents at to, 0 for its own, which the operation journals: the passes read by it which file the replacement
// replaced, whatever name a rename they decide since gives it (view_ops.presented_id; specs.md §21.2; flaw 148 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-21, "journal the file presented").
func (w *Writer) replace(ctx context.Context, d, t *ops.Disk, from, to, key string, presented int64, who Caller, c, ct ops.Checked) error {
	st, found, err := t.StatRoot(to)
	switch {
	case err != nil:
		return err //nolint:wrapcheck // ops says what failed
	case !found:
		return ErrNotThere
	case st.Kind == fsx.KindDir:
		return ErrIsFolder
	case !ct.Holds(to, &st):
		return fmt.Errorf("%w: %s holds inode %d", ops.ErrChanged, to, st.Ino)
	case st.Kind == fsx.KindSymlink:
		return w.replaceLink(ctx, d, t, from, to, key, who, c, ct)
	}
	if err := folderHolds(t, ct, to); err != nil {
		return err
	}
	row, err := knownOf(to, &st)
	if err != nil {
		return err
	}
	now := w.now()
	v := &catalog.ViewOp{Kind: catalog.ViewReplace, Disk: d.ID, Path: from, Path2: to, FileKey: key, AtNS: now, Asker: who.asker(),
		ThroughTmp: d.MovesThroughTmp(), Presented: sql.NullInt64{Int64: presented, Valid: true}}
	op, err := catalog.BeginViewTrash(ctx, w.db, v, &catalog.TrashStart{
		Disk: t.ID, Path: to, FileKey: row.FileKey.String, Size: row.Size, MtimeNS: row.MtimeNS, Reason: "overwritten", NowNS: now,
		ExpiresNS: expires(now, w.retention),
	})
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	if _, err := t.ToTrash(op, row); err != nil {
		if moved, err := w.afterFailedTrash(ctx, t, v, op, row, err); !moved {
			return err
		}
	}
	err = w.renameOn(ctx, d, v, c)
	if errors.Is(err, ops.ErrWaitsInTmp) {
		// The file is at its new name, and a file the rename took from the old one, which is not the one it renamed,
		// waits in tmp/ for that name: the rename is made, and the operation stays planned for its reprise.
		if werr := w.renamePlanned(d, v, err, err); werr == nil {
			return nil
		}
	}
	if err != nil {
		if resolved, rerr := w.unmade(ctx, d, v, err); resolved {
			return rerr
		}
		w.log.Warn("a rename onto a name stays planned: what was there is in the trash", "from", from, "to", to, "error", err)
		return fmt.Errorf("%w: %w", ops.ErrDiskLost, err)
	}
	return w.finish(ctx, v, nil)
}

// replaceLink removes the symbolic link t holds at to, an operation of the view of its own, then renames from onto the
// name it left on d (the maintainer's remedy of 2026-12-19, "links renamed as files are", for flaw 118 of
// conformance/models/README.md): a link holds no data, so that none goes to the trash, and a stop between the two
// leaves the name free and what was to move at its old one.
func (w *Writer) replaceLink(ctx context.Context, d, t *ops.Disk, from, to, key string, who Caller, c, ct ops.Checked) error {
	gone := &catalog.ViewOp{Kind: catalog.ViewUnlink, Disk: t.ID, Path: to}
	if err := w.journal(ctx, gone, who); err != nil {
		return err
	}
	if err := w.finish(ctx, gone, t.RemoveUser(to, false, ct)); err != nil {
		return err
	}
	v := &catalog.ViewOp{Kind: catalog.ViewRename, Disk: d.ID, Path: from, Path2: to, FileKey: key, ThroughTmp: d.MovesThroughTmp()}
	if err := w.journal(ctx, v, who); err != nil {
		return err
	}
	return w.finishRename(ctx, d, v, w.renameOn(ctx, d, v, c))
}

// unmade resolves at once a replacement whose rename failed once its copy was in the trash, its disk answering: a rename
// made after all, the new name holding what moved, is done; one not made, a file saved at the source meanwhile or the
// new name taken, is undone, what it moved to the trash left planned, which the next reprise of a command or of the
// daemon resolves as for an operation the view gave up, the copy going back from the trash (flaw 77 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-12, "undone and put back"; specs.md §17.2, §21.2).
// The caller is answered as the rename failed. It says whether it resolved the operation, and what to answer. Only the
// disk's own answer that the rename cannot be made, ErrGone or ErrPathTaken, resolves it: any other failure, a disk
// that cannot be relied on, or a look that fails, leaves it planned, for the view's reprise, as before, when the view
// stayed with it planned for as long as it ran and the disk stayed, every walk of that disk waiting at both names.
func (w *Writer) unmade(ctx context.Context, d *ops.Disk, v *catalog.ViewOp, failed error) (bool, error) {
	answered := errors.Is(failed, ops.ErrGone) || errors.Is(failed, ops.ErrPathTaken)
	if !answered || errors.Is(failed, ops.ErrWaitsInTmp) || errors.Is(failed, ops.ErrDiskLost) {
		return false, nil
	}
	made, known := renameMade(d, v)
	switch {
	case !known:
		return false, nil
	case made:
		return true, w.finish(ctx, v, nil)
	}
	if err := catalog.GiveUpViewOp(ctx, w.db, v); err != nil {
		return true, fmt.Errorf("%w", err)
	}
	w.log.Warn("a rename onto a name failed: the copy it replaced goes back from the trash at the next reprise",
		append([]any{"disk", v.Disk, "from", v.Path, "to", v.Path2, "error", failed}, askedBy(v)...)...)
	return true, failed
}

// renameMade says whether the rename of a file journaled as v was made on d after all, and whether d could say: a
// rename through tmp/ is settled on its disk first, as its reprise would settle it, so that nothing stays in tmp/.
func renameMade(d *ops.Disk, v *catalog.ViewOp) (made, known bool) {
	var err error
	if v.RenameOp != 0 {
		made, err = d.ResolveViewRename(renameOp(v))
	} else {
		made, err = holdsAt(d, v.Path2, v.FileKey)
	}
	return made, err == nil
}

// renameFolder renames the folder at from on each holder, the one a's checks found there: another, put at the name
// since, stays, as a folder made there since does.
func (w *Writer) renameFolder(ctx context.Context, holders []string, from, to string, who Caller, a *asker) error {
	// Its journal names the disks that hold the folder now: one that holds none of it never follows it, and a folder a
	// user makes at the old name there since stays theirs (specs.md §21.2; the maintainer's remedy, 2026-12-04).
	v := &catalog.ViewOp{Kind: catalog.ViewRename, Disk: holders[0], Path: from, Path2: to, Folder: true, Holders: slices.Clone(holders)}
	if err := w.gate(ctx, v, who, a); err != nil {
		return err
	}
	// Once the gate let the rename through, and not before: a rename held back drops no part.
	w.abandonAt(from, "renamed")
	// made: a holder made the rename.
	made := false
	var failed, unreached error
	// lost and lostKey: the first holder lost during its rename once the journal named it, and its folder's inode there.
	var lost, lostKey string
	for _, id := range holders {
		var key string
		err := a.use(w.handles, id, func(d *ops.Disk) error {
			st, found, err := d.StatRoot(from)
			switch {
			case errors.Is(err, ops.ErrDiskLost):
				return fmt.Errorf("%w: %w", errUnreached, err)
			case err != nil:
				return err //nolint:wrapcheck // ops says what failed
			case !found:
				return ops.ErrGone
			case !a.checked(id).Holds(from, &st):
				// A file, a symbolic link or a FIFO put at the name since the check too, which read as the folder gone
				// before (the second review of 2026-12-09 of the day's fixes, its item 6).
				return fmt.Errorf("%w: %s holds inode %d", ops.ErrChanged, from, st.Ino)
			case st.Kind != fsx.KindDir:
				return ops.ErrGone
			}
			key = fmt.Sprintf("%d", st.Ino)
			// The journal names each holder's folder, by its inode, before the view renames it there: a holder that
			// holds that folder at the new name made the rename, and a folder at the old name there since is a user's
			// (specs.md §21.2; conformance/models/README.md, flaw 42, the maintainer's remedy of 2026-12-05,
			// "holder-keys").
			if err := catalog.KeyViewHolder(ctx, w.db, v.ID, id, key); err != nil {
				return fmt.Errorf("%w", err)
			}
			w.machine.Checkpoint("holder-keyed")
			// Until a rename went through, the journal names the disk and the folder, by its inode, of the one about to
			// run, before it runs: what the reprise looks for at the new name (specs.md §21.2; conformance/models/
			// README.md, flaw 19, the maintainer's remedy, 2026-11-24).
			if !made && (v.Disk != id || v.FileKey != key) {
				if err := catalog.NameViewFolder(ctx, w.db, v.ID, id, key); err != nil {
					return fmt.Errorf("%w", err)
				}
				v.Disk, v.FileKey = id, key
				w.machine.Checkpoint("folder-named")
			}
			return d.RenameUser(from, to, true, key, w.like(ctx), a.checked(id)) //nolint:wrapcheck // ops says what failed
		})
		switch {
		case err == nil:
			made = true
		case errors.Is(err, ops.ErrChanged):
			// Another account's folder, put at the old name since the check, stays there: moved nowhere else, the caller
			// is told so, ESTALE, and the kernel asks again (scrutineer's finding 9 and its review, 2026-12-09). Before,
			// it was told the folder was not found.
			w.log.Warn("a folder renamed through the view stays at its old name on a disk that holds there what its check did not find",
				"disk", id, "from", from, "to", to, "error", err)
			if key == "" {
				w.keyMissed(ctx, v, id, a.checked(id))
			}
			failed = errors.Join(failed, err)
		case errors.Is(err, ErrNoHandle):
		case errors.Is(err, ops.ErrGone):
			// No folder at the old name there, or none its check found: keyed all the same, so that what a user puts
			// there since follows nothing of the rename (keyMissed).
			if key == "" {
				w.keyMissed(ctx, v, id, a.checked(id))
			}
		case errors.Is(err, errUnreached):
			// Lost before the view named it, the disk is skipped as one it holds no handle on: no rename was tried there,
			// and the folder follows there once a pass finds the disk back, as on one the view could not reach
			// (specs.md §21.2; conformance/models/README.md, flaw 39, the maintainer's remedy, 2026-12-04).
			w.log.Warn("a folder renamed through the view stays at its old name on a disk lost before the view looked there",
				"disk", id, "from", from, "to", to, "error", err)
			unreached = errors.Join(unreached, err)
		default:
			if lost == "" && v.Disk == id && v.FileKey == key && errors.Is(err, ops.ErrDiskLost) {
				lost, lostKey = id, key
			}
			w.log.Warn("a folder renamed through the view stays at its old name on a disk", "disk", id, "from", from, "to", to, "error", err)
			failed = errors.Join(failed, err)
		}
	}
	if !made && lost != "" && (v.Disk != lost || v.FileKey != lostKey) {
		// A holder lost during its rename once the journal named it may have made it: no later holder having made it, the
		// journal names that holder again, and the operation stays planned of it, resolved once it is back (specs.md
		// §21.2; conformance/models/README.md, flaw 39's variant, the maintainer's remedy (a), 2026-12-04). Before, it
		// stayed planned of the last holder named, never lost, until atoll mount started again.
		if err := catalog.NameViewFolder(ctx, w.db, v.ID, lost, lostKey); err != nil {
			return errors.Join(failed, fmt.Errorf("%w", err))
		}
		v.Disk, v.FileKey = lost, lostKey
	}
	if !made && failed == nil && unreached != nil {
		// No holder could be looked at: nothing was tried, and the caller is told a disk is lost.
		if err := w.finish(ctx, v, ErrNotFound); !errors.Is(err, ErrNotFound) {
			return err
		}
		return unreached
	}
	if !made {
		return w.finish(ctx, v, cmp.Or(failed, ErrNotFound))
	}
	return w.finish(ctx, v, nil)
}

// keyMissed keys, of a folder's rename, a holder the view looked at that holds no folder at the old name, or another
// than its check found there, put at that name since: with the folder its check found there, else with the one the
// view's journal last put there or the disk's entry records there, as keyLeft gives it (catalog.ViewLeftKey). Whatever
// else stands at the old name there is then a user's, which follows nothing of the rename, and only that folder
// follows it there, as on a holder the view renamed (specs.md §21.2; the review of 2026-12-09 of scrutineer's fixes,
// its finding 2, the maintainer's remedy that day). Before, such a holder stayed unkeyed, as one the view held no
// handle on, and a pass took a folder born before the rename, put at the old name there, for the one the rename
// missed, and carried the rename to it: an account could have the view move another account's folder, which it could
// not move itself. A holder neither gives a folder for stays unkeyed, as before.
func (w *Writer) keyMissed(ctx context.Context, v *catalog.ViewOp, disk string, seen ops.Checked) {
	var key string
	var err error
	if pin, looked := seen[v.Path]; looked && pin.Found && pin.Kind == fsx.KindDir {
		key = fmt.Sprintf("%d", pin.Ino)
	} else {
		key, err = catalog.ViewLeftKey(ctx, w.db, v.ID, disk, v.Path)
	}
	if err == nil && key != "" {
		err = catalog.KeyViewHolder(ctx, w.db, v.ID, disk, key)
	}
	if err != nil {
		w.log.Warn("a folder renamed through the view stays unkeyed on a disk that held at its old name no folder, or another than its check found",
			"disk", disk, "path", v.Path, "error", err)
	}
}

// errUnreached says that a holder of a folder the view renames was lost before the view looked at its folder there.
var errUnreached = errors.New("the disk was lost before the view looked at the folder")

// fileHolders gives the disks that hold a copy of the file a path presents: those the catalog's rows say hold it, and
// the disk of what the view made or wrote there.
func (w *Writer) fileHolders(ctx context.Context, path string, n *view.Node) ([]string, error) {
	paths, _, err := w.resolved(ctx, path)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{n.Disk: true}
	rows, err := catalog.ViewRowsOf(ctx, w.db, paths)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	for _, p := range paths {
		if f := rows[p].File; f != nil {
			for _, c := range f.Copies {
				if c.State != string(solver.CopyPending) {
					set[c.Disk] = true
				}
			}
		}
	}
	return sortedKeys(set), nil
}

// lostForGood gives the disks failed or out of the pool: no pass reads them again, whatever their rows say they hold
// (specs.md §18).
func (w *Writer) lostForGood(ctx context.Context) (map[string]bool, error) {
	rows, err := catalog.ViewDisks(ctx, w.db)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	lost := map[string]bool{}
	for i := range rows {
		if s := solver.DiskState(rows[i].State); s == solver.DiskFailed || s == solver.DiskRetired {
			lost[rows[i].ID] = true
		}
	}
	return lost, nil
}

// folderHolders gives the disks that hold a folder the view presents: those whose entry the catalog holds, and those
// the view made it or something below it on. A disk lost for good comes last, whatever its name: what the view does to
// the folder begins on a disk it can write to (specs.md §21.2; the maintainer's remedy of 2026-12-20, "a lost disk
// holds no folder", observation 34 of conformance/models/README.md).
func (w *Writer) folderHolders(ctx context.Context, path string) ([]string, error) {
	paths, open, err := w.resolved(ctx, path)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	rows, err := catalog.ViewRowsOf(ctx, w.db, paths)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	for _, p := range paths {
		for _, e := range rows[p].Entries {
			if e.Kind == string(solver.EntryDir) {
				set[e.Disk] = true
			}
		}
	}
	for k := range open {
		o := &open[k]
		target := o.Path
		if o.Kind == view.OpRename || o.Kind == view.OpReplace {
			target = o.Path2
		}
		if o.Kind == view.OpUnlink || o.Kind == view.OpRmdir || o.Kind == catalog.ViewPart {
			continue
		}
		for _, newer := range open[k+1:] {
			if newer.Kind == view.OpRename && newer.Folder && (target == newer.Path || strings.HasPrefix(target, newer.Path+"/")) {
				target = newer.Path2 + target[len(newer.Path):]
			}
		}
		if target == path || strings.HasPrefix(target, path+"/") {
			set[o.Disk] = true
		}
	}
	lost, err := w.lostForGood(ctx)
	if err != nil {
		return nil, err
	}
	holders := sortedKeys(set)
	slices.SortStableFunc(holders, func(a, b string) int {
		switch {
		case lost[a] == lost[b]:
			return 0
		case lost[b]:
			return -1
		}
		return 1
	})
	return holders, nil
}

// resolved gives the catalog paths whose rows hold what a path presents, with the view's open operations: those it
// resolves to, and for one the view made or wrote on a disk the path itself, whose rows hold the other copies still on
// their disks until a pass takes the change to them; none for one that presents nothing.
func (w *Writer) resolved(ctx context.Context, path string) ([]string, []view.Op, error) {
	rows, err := catalog.OpenViewOps(ctx, w.db)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	open := make([]view.Op, 0, len(rows))
	for i := range rows {
		open = append(open, view.OpOf(&rows[i]))
	}
	switch s := view.Resolve(open, path); s.Kind {
	case view.FromCatalog:
		return s.Paths, open, nil
	case view.FromDisk:
		return []string{path}, open, nil
	case view.Absent:
	}
	return nil, open, nil
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
