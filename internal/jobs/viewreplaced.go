package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

// viewVersion is a file the view put or wrote at a name of a disk, by operations no pass has taken in. A file renamed
// onto that name on another disk replaced it: the replacement sent to the trash the copy its own disk held, or the one
// the view presented, and this one is left where it was (specs.md §21.2; conformance/models/README.md, flaw 117).
type viewVersion struct {
	disk string
	// name is its place on that disk. No folder above it was renamed through the view since: such a rename waits for its
	// operations to be taken in (the gate, specs.md §21.2).
	name string
	// key is its inode, empty when the view journaled none, as of a file it made or wrote.
	key string
	// by is the replacement that came after it on another disk, 0 while none did, which the view journaled at atNS: what
	// changed later is no version it replaced.
	by, atNS int64
	// next is the file that replaced it, on any disk, and deleted says that the view deleted it.
	next    *viewVersion
	deleted bool
	over    bool
	// waits says that it is still on its disk, or may be, and that the operations at its names are not taken in yet.
	waits bool
	row   *catalog.CopyRow
}

// last gives the file the view put last where it put this one: what it replaced, if anything, is a version before it.
func (l *viewVersion) last() *viewVersion {
	for l.next != nil {
		l = l.next
	}
	return l
}

// replacedVersions gives what the view replaced on other disks than its replacements', by the operations no pass has
// taken in, read in their order: what each put at a name of a disk, by a rename, a replacement, a hard link, a file
// made, a write or a move, follows the renames of the view on that disk, until one takes the name elsewhere. They come
// by the order of the replacement that came after each, then by disk. Beside them come the copies of the catalog a
// replacement left where they were, by its id (replacedElsewhere).
func replacedVersions(open []catalog.ViewOp, elsewhere map[int64][]*viewVersion) []*viewVersion {
	if !slices.ContainsFunc(open, func(v catalog.ViewOp) bool { return v.Kind == catalog.ViewReplace }) {
		return nil
	}
	held := map[string]map[string]*viewVersion{}
	put := func(l *viewVersion) {
		if held[l.name] == nil {
			held[l.name] = map[string]*viewVersion{}
		}
		if before := held[l.name][l.disk]; before != nil && before != l {
			before.over = true
		}
		held[l.name][l.disk] = l
	}
	// take gives what a name of a disk held, which leaves it: a new version when no operation put any there, or when
	// another replaced the one that was, which the view then presents no more.
	take := func(disk, path string) *viewVersion {
		l := held[path][disk]
		delete(held[path], disk)
		if l == nil || l.next != nil {
			return &viewVersion{disk: disk}
		}
		return l
	}
	var left []*viewVersion
	for i := range open {
		v := &open[i]
		switch {
		case v.State == catalog.OpPlanned, v.State == catalog.OpUndone, v.Folder:
		case v.Kind == catalog.ViewCreate:
			put(&viewVersion{disk: v.Disk, name: v.Path})
		case v.Kind == catalog.ViewMove:
			l := take(v.Disk2, v.Path)
			l.disk, l.name, l.key = v.Disk, v.Path, ""
			put(l)
		case v.Kind == catalog.ViewWrite:
			if held[v.Path][v.Disk] == nil {
				put(&viewVersion{disk: v.Disk, name: v.Path})
			}
		case v.Kind == catalog.ViewUnlink:
			take(v.Disk, v.Path).deleted = true
		case v.Kind == catalog.ViewLink:
			put(&viewVersion{disk: v.Disk, name: v.Path2, key: v.FileKey})
		case v.Kind == catalog.ViewRename, v.Kind == catalog.ViewReplace:
			l := take(v.Disk, v.Path)
			l.name, l.key = v.Path2, v.FileKey
			if v.Kind == catalog.ViewReplace {
				for _, c := range elsewhere[v.ID] {
					if c.name != v.Path2 {
						c.next, c.by, c.atNS = l, v.ID, v.AtNS
						left = append(left, c)
					} else if held[c.name][c.disk] == nil {
						put(c)
					}
				}
				for disk, before := range held[v.Path2] {
					if before.next != nil {
						continue
					}
					before.next = l
					if disk != v.Disk && disk != v.TrashDisk() {
						before.by, before.atNS = v.ID, v.AtNS
						left = append(left, before)
					}
				}
			}
			put(l)
		}
	}
	slices.SortFunc(left, func(a, b *viewVersion) int {
		if a.by != b.by {
			return int(a.by - b.by)
		}
		return strings.Compare(a.disk, b.disk)
	})
	return left
}

func (p *pass) replacedWithItsSave(ctx context.Context, ops []catalog.ViewOp) (*catalog.FileRow, error) {
	v := &ops[0]
	names := []string{v.Path2}
	for i := range ops[1:] {
		w := &ops[1+i]
		if !w.Folder && w.State == catalog.OpDone && v.FileKey != "" && w.Disk == v.Disk && w.FileKey == v.FileKey && w.Path == names[len(names)-1] {
			names = append(names, w.Path2)
		}
	}
	for i, name := range names {
		if i > 0 && name == names[len(names)-1] {
			continue
		}
		f, err := catalog.FileAt(ctx, p.db, name)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f != nil && p.replacedFile(v, f.ID, f.Path) {
			return f, nil
		}
	}
	if v.Presented.Int64 == 0 {
		return nil, nil
	}
	f, err := catalog.FileByID(ctx, p.db, v.Presented.Int64)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if f != nil && slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return leftWhereReplaced(v, &c) }) {
		return f, nil
	}
	return nil, nil
}

func leftWhereReplaced(v *catalog.ViewOp, c *catalog.CopyRow) bool {
	return c.OldPath != nil && *c.OldPath == v.Path2
}

func (p *pass) replacedElsewhere(ctx context.Context, open []catalog.ViewOp) (map[int64][]*viewVersion, error) {
	var out map[int64][]*viewVersion
	for i := range open {
		v := &open[i]
		if v.Kind != catalog.ViewReplace || v.TrashDisk() != v.Disk {
			continue
		}
		f, err := p.replacedWithItsSave(ctx, open[i:])
		if err != nil {
			return nil, err
		}
		if f == nil || f.State == string(solver.StateConflict) || f.ConflictHeld {
			continue
		}
		var left []*viewVersion
		held := slices.ContainsFunc(open[i+1:], func(w catalog.ViewOp) bool {
			return w.FileKey != "" && slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
				return c.Disk == w.Disk && c.FileKey.String == w.FileKey
			})
		})
		for j := range f.Copies {
			c := &f.Copies[j]
			behind := leftWhereReplaced(v, c)
			if !c.FileKey.Valid || c.Place(f) != f.Path && !behind {
				continue
			}
			if behind && p.takenOut(c.Disk) {
				continue
			}
			if f.Path != v.Path2 && !behind {
				if p.takenOut(c.Disk) {
					continue
				}
				ours, err := catalog.RenamedByAtoll(ctx, p.db, c.Disk, c.FileKey.String, f.Path, v.AtNS)
				if err != nil {
					return nil, fmt.Errorf("catalog: %w", err)
				}
				if !ours {
					continue
				}
			}
			held = held || c.Disk == v.Disk && c.State != "stale"
			left = append(left, &viewVersion{disk: c.Disk, name: c.Place(f), key: c.FileKey.String, row: c})
		}
		if held || len(left) == 0 {
			continue
		}
		decided, err := catalog.GoneSince(ctx, p.db, v.Disk, f.ID, v.AtNS)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if decided {
			continue
		}
		if beside, err := p.changedBesideView(ctx, f, v); err != nil || beside {
			if err != nil {
				return nil, err
			}
			continue
		}
		if out == nil {
			out = map[int64][]*viewVersion{}
		}
		out[v.ID] = left
	}
	return out, nil
}

// sendReplaced finishes the view's replacements, before any disk is looked at: each version the view put at a name,
// then replaced there by a file renamed onto that name on another disk, goes to its own disk's trash, `overwritten`, as
// the copy the rename landed on did. Of a file's copies, or of the files at one name, that the view alone put there,
// the one it put there last is so the only one the pass decides of, a save, a rename or, once the view deleted it too,
// a deletion (specs.md §21.2; conformance/models/README.md, flaw 117, the maintainer's remedy of 2026-12-19, "the last
// replaces": before, the two made a conflict, and a deletion of the last brought back the one before it).
//
// It goes only once the last is where the view left it, or the view deleted it: while that one's disk is away, the
// name waits on this disk, as at an operation under way, and when nothing is there, someone having taken it directly
// since, this one stays, what may be the last copy of the file. With that one's disk failed or out of the pool, it
// goes: the view's operations on such a disk are carried out on the others (flaws 79 and 81). One that changed since
// the view replaced it, by its change time, stays, and the two are a conflict, as before. One whose disk cannot send it
// now counts as gone, as it would be, the view's operations at its name being taken in once it is.
func (p *pass) sendReplaced(ctx context.Context) error {
	open := slices.DeleteFunc(slices.Clone(p.viewOps), func(v catalog.ViewOp) bool { return p.replacements[v.ID].lost && !p.retakenBeside(&v) })
	elsewhere, err := p.replacedElsewhere(ctx, open)
	if err != nil {
		return err
	}
	for _, l := range replacedVersions(open, elsewhere) {
		keeps, err := p.replacedStays(ctx, l)
		if err != nil {
			return err
		}
		if keeps {
			continue
		}
		p.replaced = append(p.replaced, l)
	}
	if len(p.replaced) == 0 || p.asideStates != nil {
		return nil
	}
	p.asideStates, err = p.diskStates(ctx)
	return err
}

// replacedStays sends a version the view replaced to the trash of its disk, or says that it stays, a version of its
// own, as no replacement of the view's.
func (p *pass) replacedStays(ctx context.Context, l *viewVersion) (bool, error) {
	if p.takenOut(l.disk) {
		return p.lostReplaced(ctx, l)
	}
	if l.over && l.key == "" {
		p.wentReplaced(l)
		return false, nil
	}
	st, away, err := p.findVersion(ctx, l, l.key)
	if err != nil {
		return false, err
	}
	if away {
		// Nothing of it is looked at: it goes once its disk is back.
		l.waits = true
		return false, nil
	}
	if st != nil && l.key == "" {
		made, err := catalog.MadeByAtollAt(ctx, p.db, l.disk, l.name, strconv.FormatUint(st.Ino, 10))
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if made {
			p.wentReplaced(l)
			return false, nil
		}
	}
	if st != nil {
		if l.row != nil {
			as, err := asRow(l, st)
			if err != nil || !as {
				return !as, err
			}
		}
		last := l.last()
		stands := last.deleted || p.takenOut(last.disk)
		if !stands {
			there, away, err := p.findLast(ctx, last)
			if err != nil {
				return false, err
			}
			// No change time is judged while the clock guard stands (specs.md §15.6).
			if away || p.clockBehind {
				l.waits = true
				p.replacedNames[l.disk] = append(p.replacedNames[l.disk], l.name)
				return false, nil
			}
			stands = there != nil || p.lastWentWithADisk(l.by)
		}
		since, err := p.touchedNow(ctx, l.name, last.name)
		if err != nil {
			return false, err
		}
		if since {
			l.waits = true
			p.replacedNames[l.disk] = append(p.replacedNames[l.disk], l.name)
			return false, nil
		}
		if !stands {
			return true, nil
		}
		if st.Ctime.Sec*1_000_000_000+st.Ctime.Nsec > l.atNS {
			if l.row == nil {
				return true, nil
			}
			ours, err := catalog.RenamedByAtoll(ctx, p.db, l.disk, l.key, l.name, l.atNS)
			if err != nil {
				return false, fmt.Errorf("catalog: %w", err)
			}
			if !ours {
				return true, nil
			}
		}
		op := Operation{Disk: l.disk, Kind: KindTrash, Path: l.name, Reason: catalog.ReasonOverwritten, Outcome: OutcomeToTrash}
		if p.apply {
			if op.Outcome, err = p.sendKnownVersion(ctx, l, st); err != nil {
				return false, err
			}
		} else if !p.session.Writable(l.disk) {
			op.Outcome = OutcomeUnavailable
		}
		switch op.Outcome {
		case trash.OutcomeNameRefused, trash.OutcomeChanged:
			return true, nil
		case trash.OutcomeTrashed:
		default:
			l.waits = true
			p.replacedLeft[l.disk] = append(p.replacedLeft[l.disk], l.name)
		}
		p.replacedOps = append(p.replacedOps, op)
	} else if back, err := p.atItsPlace(ctx, l); err != nil || back {
		return back, err
	}
	p.wentReplaced(l)
	return false, nil
}

func (p *pass) touchedNow(ctx context.Context, names ...string) (bool, error) {
	open, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return slices.ContainsFunc(open, func(v catalog.ViewOp) bool {
		return v.ID >= p.viewNext && slices.ContainsFunc(names, func(name string) bool { return touchesEither(&v, name) })
	}), nil
}

func asRow(l *viewVersion, st *fsx.Stat) (bool, error) {
	found, err := watch.FileFrom(l.name, st)
	if err != nil {
		return false, fmt.Errorf("%w", err)
	}
	return [3]int64{l.row.Size.Int64, l.row.MtimeNS.Int64, l.row.CtimeNS.Int64} == [3]int64{found.Size, found.MtimeNS, found.CtimeNS}, nil
}

func (p *pass) atItsPlace(ctx context.Context, l *viewVersion) (bool, error) {
	known, err := catalog.KnownCopiesByKey(ctx, p.db, l.disk, []string{l.key})
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	for _, k := range known {
		st, _, err := p.findVersion(ctx, &viewVersion{disk: l.disk, name: k.Path}, l.key)
		if err != nil || st != nil {
			return st != nil, err
		}
	}
	return false, nil
}

// lostReplaced is replacedStays for a version on a disk failed or out of the pool, which no look reads any more: once the
// last is where the view left it, or the view deleted it, that version reads there as one sent to the trash
// (carriedOut), and its file is deleted on the other disks.
func (p *pass) lostReplaced(ctx context.Context, l *viewVersion) (bool, error) {
	if last := l.last(); !last.deleted && !p.takenOut(last.disk) {
		there, away, err := p.findLast(ctx, last)
		if err != nil {
			return false, err
		}
		if away {
			l.waits = true
			return false, nil
		}
		if there == nil && !p.lastWentWithADisk(l.by) {
			return true, nil
		}
	}
	if p.replacedLost == nil {
		p.replacedLost = map[int64]map[string]string{}
	}
	if p.replacedLost[l.by] == nil {
		p.replacedLost[l.by] = map[string]string{}
	}
	p.replacedLost[l.by][l.disk] = l.key
	p.wentReplaced(l)
	return false, nil
}

func (p *pass) lastWentWithADisk(by int64) bool {
	i := slices.IndexFunc(p.viewOps, func(v catalog.ViewOp) bool { return v.ID == by })
	return i >= 0 && !p.replacements[by].lost && replacedByLost(p.viewOps, &p.viewOps[i], p.replacements)
}

func (p *pass) retakenBeside(v *catalog.ViewOp) bool {
	return p.replacements[v.ID].lost && !p.takenOut(v.Disk) && slices.ContainsFunc(p.viewOps, func(w catalog.ViewOp) bool {
		return w.ID > v.ID && w.State == catalog.OpDone && !w.Folder && !p.takenOut(w.Disk) &&
			(w.Kind == catalog.ViewRename && w.Path2 == v.Path2 || w.Kind == catalog.ViewCreate && w.Path == v.Path2)
	})
}

// wentReplaced records that a version went through the view, as what its replacement sent to the trash itself.
func (p *pass) wentReplaced(l *viewVersion) {
	if p.wentVersion == nil {
		p.wentVersion = map[string]bool{}
	}
	p.wentVersion[l.disk+"\x00"+l.name] = true
	if l.key != "" {
		p.throughView[l.disk+"\x00"+l.key] = max(p.throughView[l.disk+"\x00"+l.key], l.atNS)
		firstOp(p.throughViewOp, l.disk+"\x00"+l.key, l.by)
		p.wentVersion[l.disk+"\x00"+l.key] = true
	}
	p.trashedAt[l.disk+"\x00"+l.name] = max(p.trashedAt[l.disk+"\x00"+l.name], l.atNS)
	firstOp(p.trashedAtOp, l.disk+"\x00"+l.name, l.by)
}

// sendVersion sends to the trash of its disk the file a look just found at a name, and says what became of it.
func (p *pass) sendVersion(ctx context.Context, disk, name string, st *fsx.Stat) (string, error) {
	found, err := watch.FileFrom(name, st)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	c := &catalog.CopyRow{Disk: disk, State: "stale"}
	c.FileKey.String, c.FileKey.Valid = found.FileKey, true
	c.Size.Int64, c.Size.Valid = found.Size, true
	c.MtimeNS.Int64, c.MtimeNS.Valid = found.MtimeNS, true
	c.CtimeNS.Int64, c.CtimeNS.Valid = found.CtimeNS, true
	outcome, err := p.session.Send(ctx, &catalog.FileRow{Path: name}, c, catalog.ReasonOverwritten)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	return outcome, nil
}

func (p *pass) sendKnownVersion(ctx context.Context, l *viewVersion, st *fsx.Stat) (string, error) {
	known, err := catalog.KnownCopiesByKey(ctx, p.db, l.disk, []string{strconv.FormatUint(st.Ino, 10)})
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	outcome, err := p.sendVersion(ctx, l.disk, l.name, st)
	if err != nil || outcome != trash.OutcomeTrashed {
		return outcome, err
	}
	for i := range known {
		if err := catalog.EndConflictOfOneVersion(ctx, p.db, p.now, known[i].FileID); err != nil {
			return "", fmt.Errorf("catalog: %w", err)
		}
	}
	return outcome, nil
}

// findVersion looks for a file the view put on a disk at its name, of the inode key when one is given: none when no
// regular file is there, away when its disk does not answer.
func (p *pass) findVersion(ctx context.Context, l *viewVersion, key string) (st *fsx.Stat, away bool, err error) {
	st, away, err = p.findAt(ctx, l)
	if st != nil && (st.Kind != fsx.KindFile || key != "" && strconv.FormatUint(st.Ino, 10) != key) {
		return nil, away, err
	}
	return st, away, err
}

func (p *pass) findLast(ctx context.Context, l *viewVersion) (st *fsx.Stat, away bool, err error) {
	st, away, err = p.findAt(ctx, l)
	if st != nil && st.Kind != fsx.KindFile && (st.Kind != fsx.KindSymlink || strconv.FormatUint(st.Ino, 10) != l.key) {
		return nil, away, err
	}
	return st, away, err
}

func (p *pass) findAt(ctx context.Context, l *viewVersion) (st *fsx.Stat, away bool, err error) {
	if !p.session.Readable(l.disk) {
		return nil, true, nil
	}
	handle, err := p.session.Handle(ctx, l.disk)
	if err != nil {
		return nil, false, fmt.Errorf("%w", err)
	}
	if handle == nil {
		return nil, true, nil
	}
	found, there, err := handle.StatRoot(l.name)
	switch {
	case errors.Is(err, ops.ErrDiskLost):
		return nil, true, p.lose(ctx, l.disk, err)
	case err != nil:
		slog.Warn("a version the view put there could not be looked at", "disk", l.disk, "path", l.name, "error", err)
		return nil, true, nil
	case !there:
		return nil, false, nil
	}
	return &found, false, nil
}

// replacedOf gives the version an operation of the view put or wrote at a name, or moved there, that it replaced later on
// another disk and that went to the trash for it, or goes; nil when there is none.
func (p *pass) replacedOf(v *catalog.ViewOp) *viewVersion {
	if v.Folder || len(p.replaced) == 0 {
		return nil
	}
	place := v.Path
	if v.Path2 != "" {
		place = v.Path2
	}
	trail := p.viewTrail(place, v.Disk, v.ID)
	i := slices.IndexFunc(p.replaced, func(l *viewVersion) bool {
		return l.by > v.ID && l.disk == v.Disk && slices.Contains(trail, l.name)
	})
	if i < 0 {
		return nil
	}
	return p.replaced[i]
}

// replacedUndecided has a version the pass sent to the trash of its disk for a replacement of the view hold the
// operations at its name while the catalog still holds that very copy, gone, no pass having decided its file yet: only
// the view's journal says that its user replaced or deleted it (flaw 135 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-20, "waits for its trash", as trashWaits has it for a copy the view sent there itself).
// Before, a file renamed through the view, then saved over what another disk held at its new name and deleted there,
// came back at its old name from its copy on a disk away.
func (p *pass) replacedUndecided(ctx context.Context) error {
	for _, l := range p.replaced {
		if l.waits || p.takenOut(l.disk) {
			continue
		}
		known, err := catalog.KnownCopiesByKey(ctx, p.db, l.disk, []string{l.key})
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		l.waits = slices.ContainsFunc(known, func(k catalog.KnownCopy) bool { return k.GoneNS.Valid })
	}
	return nil
}

// replacedWaits says that an operation of the view touched a name where a version it replaced still is, or may be, or
// went from with its file not decided yet: the operations there are taken in once it is gone, as only they say what it
// is.
func (p *pass) replacedWaits(v *catalog.ViewOp) bool {
	return slices.ContainsFunc(p.replaced, func(l *viewVersion) bool {
		return l.waits && (l.name == v.Path || l.name == v.Path2)
	})
}

func (p *pass) takenElsewhere(disk, fileKey, target string) bool {
	return fileKey != "" && slices.ContainsFunc(p.replaced, func(l *viewVersion) bool {
		return l.disk == disk && l.key == fileKey && l.name != target
	})
}

func (p *pass) sentByInode(disk, fileKey string) bool {
	_, sent := p.throughView[disk+"\x00"+fileKey]
	return sent && fileKey != ""
}
