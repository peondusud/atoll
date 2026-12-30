package jobs

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
)

// replacement is what a replacement of the view, done, left at the name it took, where its disk is never read again
// (replacementsOf).
type replacement struct {
	// lost says that the version it put there went with its disk: no copy on another disk holds the file that took the
	// name, and the view did not delete it since. It replaced nothing (specs.md §21.2; flaw 132 of
	// conformance/models/README.md, the maintainer's remedy of 2026-12-19, "the version before stays").
	lost    bool
	deleted bool
	// holds says that a file the catalog holds took the name there, on the disk whose copy went to the trash, and is there
	// still: what a walk of that disk would read as an overwriting move.
	holds  bool
	of     int64
	onward bool
}

func (r replacement) leaves(file int64) bool {
	return r.lost || r.of != 0 && file != 0 && r.of != file
}

// replacementsOf reads, among the operations of the view no pass has taken in, what each replacement done on a disk
// never read again left (replacement), by the operation's id.
func replacementsOf(ctx context.Context, db *sql.DB, open []catalog.ViewOp, takenOut, settled func(disk string) bool) (map[int64]replacement, error) {
	var out map[int64]replacement
	for i := range open {
		v := &open[i]
		if v.Kind != catalog.ViewReplace || v.State != catalog.OpDone || !takenOut(v.Disk) {
			continue
		}
		file, err := movedBy(ctx, db, open, v)
		if err != nil {
			return nil, err
		}
		held := heldBeside(file, "", takenOut)
		stays, deleted := sinceReplaced(open, v)
		if !deleted {
			if deleted, err = replacedByAnother(ctx, db, open, v, takenOut); err != nil {
				return nil, err
			}
		}
		if out == nil {
			out = map[int64]replacement{}
		}
		left := replacement{
			lost:    v.FileKey != "" && !held && !deleted,
			deleted: v.FileKey != "" && !held && deleted,
			holds:   file != nil && stays && v.Disk == v.TrashDisk(),
		}
		if settled(v.Disk) && left.lost && !stays && v.Presented.Valid {
			on, err := sentOn(ctx, db, open, v)
			if err != nil {
				return nil, err
			}
			if heldBeside(on, "", takenOut) || replacedSince(open, v, takenOut) {
				left.lost, left.of = false, v.Presented.Int64
			}
		}
		if left.lost && v.Presented.Int64 != 0 {
			film, err := savedOver(ctx, db, v)
			if err != nil {
				return nil, err
			}
			if film != nil && film.ID != v.Presented.Int64 && heldBeside(film, "", takenOut) {
				named := film.Path == v.Path2
				if !named && settled(v.Disk) && stillThere(open, film, takenOut) {
					if named, err = nameRetaken(ctx, db, open[:i+1], open, v.FileKey, film.Path, takenOut); err != nil {
						return nil, err
					}
					left.onward = named
				}
				if named {
					left.lost, left.of = false, v.Presented.Int64
				}
			}
		}
		out[v.ID] = left
	}
	for i := range open {
		v := &open[i]
		if v.Kind == catalog.ViewRename && v.State == catalog.OpDone && v.FileKey != "" && slices.ContainsFunc(open[:i], func(w catalog.ViewOp) bool {
			return out[w.ID].lost && w.Disk == v.Disk && w.FileKey == v.FileKey && w.Path2 == v.Path2
		}) {
			out[v.ID] = replacement{lost: true}
		}
	}
	for i := len(open) - 1; i >= 0 && len(out) > 0; i-- {
		v := &open[i]
		if v.Kind != catalog.ViewReplace || v.State != catalog.OpDone || v.FileKey == "" || takenOut(v.Disk) || !replacedByLost(open, v, out) {
			continue
		}
		swept, err := catalog.LastSentToTrash(ctx, db, v.Disk, v.FileKey, v.AtNS)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if !swept {
			continue
		}
		file, err := movedBy(ctx, db, open, v)
		if err != nil {
			return nil, err
		}
		if file == nil {
			if file, err = savedOver(ctx, db, v); err != nil {
				return nil, err
			}
		}
		gone := leftSince(open, v)
		if !gone {
			if gone, err = retakenSince(ctx, db, open, v, takenOut); err != nil {
				return nil, err
			}
		}
		if !gone || !heldBeside(file, v.Disk, takenOut) {
			out[v.ID] = replacement{lost: true}
		}
	}
	return out, nil
}

func heldBeside(file *catalog.FileRow, disk string, takenOut func(disk string) bool) bool {
	return file != nil && slices.ContainsFunc(file.Copies, func(c catalog.CopyRow) bool {
		return c.Disk != disk && !takenOut(c.Disk) && c.State != string(solver.CopyPending)
	})
}

func replacedByAnother(ctx context.Context, db *sql.DB, open []catalog.ViewOp, v *catalog.ViewOp, takenOut func(disk string) bool) (bool, error) {
	if !v.Presented.Valid || v.Presented.Int64 == 0 {
		return false, nil
	}
	place := v.Path2
	for i := range open {
		w := &open[i]
		if w.ID <= v.ID || w.State != catalog.OpDone {
			continue
		}
		if w.Kind == catalog.ViewReplace && w.Path2 == place && takenOut(w.Disk) {
			file, err := movedBy(ctx, db, open, w)
			if err != nil {
				return false, err
			}
			if file != nil && file.ID != v.Presented.Int64 && heldBeside(file, "", takenOut) {
				return true, nil
			}
		}
		if to, ok := carriedBy(w, place, ""); ok {
			place = to
		}
	}
	return false, nil
}

func stillThere(open []catalog.ViewOp, film *catalog.FileRow, takenOut func(disk string) bool) bool {
	return slices.ContainsFunc(film.Copies, func(c catalog.CopyRow) bool {
		return !takenOut(c.Disk) && c.State != string(solver.CopyPending) && c.FileKey.Valid && !slices.ContainsFunc(open, func(w catalog.ViewOp) bool {
			return w.State == catalog.OpDone && w.TrashDisk() == c.Disk && sentToTrash(&w) == c.FileKey.String
		})
	})
}

func nameRetaken(ctx context.Context, db *sql.DB, until, open []catalog.ViewOp, fileKey, name string, takenOut func(disk string) bool) (bool, error) {
	for i := range until {
		u := &until[i]
		if to, ok := carriedBy(u, name, ""); ok && u.Folder && u.State == catalog.OpDone {
			name = to
		}
		if u.State != catalog.OpDone || u.FileKey != fileKey || u.Path != name || u.Kind != catalog.ViewRename && u.Kind != catalog.ViewReplace {
			continue
		}
		if taken, err := retakenSince(ctx, db, open, u, takenOut); err != nil || taken {
			return taken, err
		}
	}
	return false, nil
}

func retakenSince(ctx context.Context, db *sql.DB, open []catalog.ViewOp, v *catalog.ViewOp, takenOut func(disk string) bool) (bool, error) {
	for i := range open {
		w := &open[i]
		if w.ID <= v.ID || w.Folder || w.State != catalog.OpDone ||
			(w.Kind != catalog.ViewRename && w.Kind != catalog.ViewReplace || w.Path2 != v.Path) && (w.Kind != catalog.ViewCreate || w.Path != v.Path) {
			continue
		}
		if !takenOut(w.Disk) {
			return true, nil
		}
		if w.Kind == catalog.ViewReplace {
			continue
		}
		file, err := movedBy(ctx, db, open, w)
		if err != nil {
			return false, err
		}
		if heldBeside(file, "", takenOut) {
			return true, nil
		}
	}
	return false, nil
}

func savedOver(ctx context.Context, db *sql.DB, v *catalog.ViewOp) (*catalog.FileRow, error) {
	id, err := catalog.SavedFor(ctx, db, v)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if id == 0 {
		return nil, nil
	}
	f, err := catalog.FileByID(ctx, db, id)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return f, nil
}

func leftSince(open []catalog.ViewOp, v *catalog.ViewOp) bool {
	return slices.ContainsFunc(open, func(w catalog.ViewOp) bool {
		_, left := carriedBy(&w, v.Path2, "")
		return left && w.ID > v.ID && !w.Folder && w.State == catalog.OpDone
	})
}

func replacedSince(open []catalog.ViewOp, v *catalog.ViewOp, takenOut func(disk string) bool) bool {
	place, stands := v.Path2, false
	for i := range open {
		w := &open[i]
		if w.ID <= v.ID || w.State != catalog.OpDone {
			continue
		}
		if !w.Folder && (w.Kind == catalog.ViewReplace || w.Kind == catalog.ViewRename) && w.Path2 == place {
			stands = !takenOut(w.Disk)
		}
		if to, ok := carriedBy(w, place, ""); ok {
			place = to
		}
	}
	return stands
}

func replacedByLost(open []catalog.ViewOp, v *catalog.ViewOp, left map[int64]replacement) bool {
	place := v.Path2
	for i := range open {
		w := &open[i]
		if w.ID <= v.ID || w.State != catalog.OpDone {
			continue
		}
		if w.Kind == catalog.ViewUnlink && w.Path == place {
			return false
		}
		if w.Kind == catalog.ViewReplace && w.Path2 == place {
			return left[w.ID].lost
		}
		if to, ok := carriedBy(w, place, ""); ok {
			place = to
		}
	}
	return false
}

// movedBy gives the file of the catalog a replacement of the view moved, by the inode of its copy on that disk, at the
// name the operations before took it to, or at its new name, where a pass placed it already; nil when the catalog holds none, as a file made since the last pass.
func movedBy(ctx context.Context, db *sql.DB, open []catalog.ViewOp, v *catalog.ViewOp) (*catalog.FileRow, error) {
	if v.FileKey == "" {
		return nil, nil
	}
	known, err := catalog.KnownCopiesByKey(ctx, db, v.Disk, []string{v.FileKey})
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for i := range known {
		place := known[i].Path
		for j := range open {
			if open[j].ID >= v.ID {
				break
			}
			if to, ok := carriedBy(&open[j], place, v.Disk); ok && open[j].State == catalog.OpDone {
				place = to
			}
		}
		if place != v.Path && place != v.Path2 && (known[i].Path == known[i].FilePath || known[i].FilePath != lastName(open, v)) {
			continue
		}
		f, err := catalog.FileByID(ctx, db, known[i].FileID)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		return f, nil
	}
	return nil, nil
}

func lastName(open []catalog.ViewOp, v *catalog.ViewOp) string {
	place := v.Path2
	for i := range open {
		if w := &open[i]; w.ID > v.ID && w.State == catalog.OpDone {
			if to, ok := carriedBy(w, place, ""); ok {
				place = to
			}
		}
	}
	return place
}

func sentOn(ctx context.Context, db *sql.DB, open []catalog.ViewOp, v *catalog.ViewOp) (*catalog.FileRow, error) {
	known, err := catalog.KnownCopiesByKey(ctx, db, v.Disk, []string{v.FileKey})
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	place := v.Path2
	for i := range open {
		w := &open[i]
		if w.ID <= v.ID || w.State != catalog.OpDone {
			continue
		}
		to, ok := carriedBy(w, place, v.Disk)
		if !ok {
			continue
		}
		place = to
		for k := range known {
			if known[k].Path != place {
				continue
			}
			f, err := catalog.FileByID(ctx, db, known[k].FileID)
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			return f, nil
		}
	}
	return nil, nil
}

// sinceReplaced says whether what a replacement of the view put at its new name stays there by the operations of the
// view after it, done, and whether the view deleted it, or what replaced it since, wherever a rename of the view took it.
func sinceReplaced(open []catalog.ViewOp, v *catalog.ViewOp) (stays, deleted bool) {
	place := v.Path2
	stays = true
	for i := range open {
		w := &open[i]
		if w.ID <= v.ID || w.State != catalog.OpDone {
			continue
		}
		if w.Kind == catalog.ViewUnlink && w.Path == place {
			return false, true
		}
		if w.Kind == catalog.ViewReplace && w.Path2 == place {
			stays = false
		}
		if to, ok := carriedBy(w, place, ""); ok {
			place, stays = to, false
		}
	}
	return stays, false
}

// standingOps gives the operations of the view no pass has taken in but the replacements lost with their disk.
func standingOps(open []catalog.ViewOp, left map[int64]replacement) []catalog.ViewOp {
	if len(left) == 0 {
		return open
	}
	return slices.DeleteFunc(slices.Clone(open), func(v catalog.ViewOp) bool { return left[v.ID].lost })
}

// unreplacedOf gives the copies that the replacements lost with their disk had sent to the trash of another, by disk and
// inode, and by disk and name: gone from there, and no deletion of their file.
func unreplacedOf(open []catalog.ViewOp, left map[int64]replacement) map[string]bool {
	out := map[string]bool{}
	for i := range open {
		v := &open[i]
		if key := sentToTrash(v); key != "" && left[v.ID].lost {
			out[v.TrashDisk()+"\x00"+key] = true
			out[v.TrashDisk()+"\x00/"+v.Path2] = true
		}
	}
	return out
}

func (p *pass) readAway(ctx context.Context) error {
	left, err := replacementsOf(ctx, p.db, p.viewOps, func(disk string) bool { return !p.session.Readable(disk) }, p.takenOut)
	if err != nil {
		return err
	}
	p.away, p.awayAt = left, unreplacedOf(p.viewOps, left)
	p.madeAway, err = madeOn(ctx, p.db, p.viewOps, func(disk string) bool { return !p.session.Readable(disk) && !p.takenOut(disk) })
	return err
}

func madeOn(ctx context.Context, db *sql.DB, open []catalog.ViewOp, on func(disk string) bool) (map[int64]int64, error) {
	out := map[int64]int64{}
	for i := range open {
		v := &open[i]
		if v.State != catalog.OpDone || v.Folder || !on(v.Disk) {
			continue
		}
		switch v.Kind {
		case catalog.ViewCreate:
			out[v.ID] = 0
		case catalog.ViewRename, catalog.ViewReplace:
			file, err := movedBy(ctx, db, open, v)
			if err != nil {
				return nil, err
			}
			out[v.ID] = 0
			if file != nil {
				out[v.ID] = file.ID
			}
		}
	}
	return out, nil
}

func (p *pass) madeAgainAway(f *catalog.FileRow, by *catalog.ViewOp) bool {
	name := by.Path2OrPath()
	return slices.ContainsFunc(p.viewOps, func(w catalog.ViewOp) bool {
		moved, away := p.madeAway[w.ID]
		at := w.Path2
		if w.Kind == catalog.ViewCreate {
			at = w.Path
		}
		return away && w.ID > by.ID && at == name && (moved == 0 || moved == f.ID)
	})
}

func (p *pass) awaitsItsLast(f *catalog.FileRow) bool {
	by := p.deletedByView(f.Path, f.ID)
	awaited := by != nil && (p.away[by.ID].lost || p.away[by.ID].deleted && !p.takenOut(by.Disk) || p.madeAgainAway(f, by))
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		if c.State == string(solver.CopyPending) || !isGoneLike(p.verdictOf(f, &c).Verdict) || p.unreplaced(c.Disk, c.FileKey.String, c.Place(f)) {
			return false
		}
		return awaited || c.FileKey.Valid && p.awayAt[c.Disk+"\x00"+c.FileKey.String] || p.awayAt[c.Disk+"\x00/"+c.Place(f)]
	})
}

// unreplaced says that a copy gone from a disk is in its trash for a version lost with another disk.
func (p *pass) unreplaced(disk, fileKey, place string) bool {
	return fileKey != "" && p.unreplacedAt[disk+"\x00"+fileKey] || p.unreplacedAt[disk+"\x00/"+place]
}

// trashWaits says that an operation of the view that sent a copy to the trash waits: the catalog still holds a copy of
// that disk at its name, or where the later renames of the view took that name there, or, by the inode it sent, where
// an earlier rename of the view brought it from, and no look finds it there, the disk away among them. No pass has
// decided yet what became of its file, and only the view's journal tells that the user deleted or replaced it (specs.md
// §21.2; conformance/models/README.md, flaw 135, the maintainer's remedy of 2026-12-20, "waits for its trash"). Before,
// such an operation was taken in once the view and the catalog presented the same there, nothing as nothing: a file
// replaced, whose replacement was then renamed away through the view, came back with deletes.direct = "restore", or
// once the disk of its trash failed. One another file took the place of is no wait, but while the catalog still holds
// the very copy that went; nor one put back there, as atoll trash restore does. Nor does a replacement lost with its
// disk wait for a trash that went with it: it replaced nothing, and no pass will decide more of that copy.
func (p *pass) trashWaits(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	key := sentToTrash(v)
	if key == "" || v.State != catalog.OpDone || (p.replacements[v.ID].lost || p.replacements[v.ID].of != 0) && p.takenOut(v.TrashDisk()) {
		return false, nil
	}
	// The file a replacement put at that name, whose copy there follows it, is none that went.
	var moved []catalog.KnownCopy
	if v.Kind == catalog.ViewReplace && v.FileKey != "" {
		var err error
		if moved, err = catalog.KnownCopiesByKey(ctx, p.db, v.Disk, []string{v.FileKey}); err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
	}
	disk := v.TrashDisk()
	folders := folderTrail(p.viewNow, v.Path2OrPath(), disk, v.ID)
	for _, place := range trailIn(p.viewNow, v.Path2OrPath(), disk, v.ID, false) {
		held, err := catalog.CopiesPlacedAt(ctx, p.db, disk, place)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		held = slices.DeleteFunc(held, func(k catalog.KnownCopy) bool {
			return !went(v, slices.ContainsFunc(moved, func(m catalog.KnownCopy) bool { return m.FileID == k.FileID }), k.FileKey, k.CtimeNS) ||
				broughtAfter(p.viewNow, v, disk, place, k.FileKey.String, key) || k.FileKey.String != key && !slices.Contains(folders, place) ||
				place == v.Path2OrPath() && p.itsSaveCameAfter(v, k.FileID)
		})
		if len(held) == 0 {
			continue
		}
		st, found, _, err := p.statLooked(ctx, disk, place)
		if err != nil {
			return false, err
		}
		if !found || strconv.FormatUint(st.Ino, 10) != key && slices.ContainsFunc(held, func(k catalog.KnownCopy) bool { return k.FileKey.String == key }) {
			return true, nil
		}
	}
	// The very inode it sent, which an earlier rename of the view brought to that name: the catalog may still hold it
	// at the name it had before, its file not decided yet, a disk away among its copies. It waits so too (the random
	// test of the passes, seed 122476). Before, it was taken in with no word left of that file, which came back from its
	// copy on the disk away with deletes.direct = "restore", though the user had renamed it then removed it through the
	// view. Only at such a name: a row that places that inode anywhere else, as at the name a rename of the view on
	// another disk gave its file since, waits for nothing this operation explains (flaw 145: the copy a save replaced at
	// its file's old name, the passes having taken its file to its new one, went with that save).
	known, err := catalog.KnownCopiesByKey(ctx, p.db, disk, []string{key})
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	before := slices.DeleteFunc(slices.Clone(p.viewNow), func(w catalog.ViewOp) bool { return w.ID >= v.ID })
	since := trailIn(p.viewNow, v.Path2OrPath(), "", v.ID, false)[1:]
	for _, k := range known {
		if slices.ContainsFunc(moved, func(m catalog.KnownCopy) bool { return m.FileID == k.FileID }) ||
			!slices.Contains(trailIn(before, k.Path, disk, 0, false)[1:], v.Path2OrPath()) && !slices.Contains(since, k.Path) {
			continue
		}
		st, found, _, err := p.statLooked(ctx, disk, k.Path)
		if err != nil {
			return false, err
		}
		if !found || strconv.FormatUint(st.Ino, 10) != key {
			return true, nil
		}
	}
	return false, nil
}

// went says that a copy the catalog places at the name an operation of the view emptied into the trash of its disk is
// what went there, by its row's inode and change time: the very inode the view sent; or another, when the row is older
// than the operation, as of a copy a user replaced directly just before, which no walk had seen. One that changed
// since, as a rename or a write there does, came after, and so did a copy of the file the replacement put at that name,
// mine, whatever its time, as its walk or its own rename brought it there.
func went(v *catalog.ViewOp, mine bool, key sql.NullString, ctime sql.NullInt64) bool {
	if key.String == sentToTrash(v) {
		return true
	}
	return !mine && (!ctime.Valid || ctime.Int64 <= v.AtNS)
}

// wentForFile is went for a file's copy, its file the one the replacement put there when its copy on the replacement's disk
// has the inode it moved.
func wentForFile(v *catalog.ViewOp, f *catalog.FileRow, c *catalog.CopyRow) bool {
	mine := v.Kind == catalog.ViewReplace && v.FileKey != "" &&
		slices.ContainsFunc(f.Copies, func(m catalog.CopyRow) bool { return m.Disk == v.Disk && m.FileKey.String == v.FileKey })
	return went(v, mine, c.FileKey, c.CtimeNS) && (c.FileKey.String == sentToTrash(v) || c.FirstSeenNS <= v.AtNS)
}
