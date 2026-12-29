package jobs

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/watch"
)

// presentedWhen gives the name at which the view presented a file when an operation of its journal ran: its path,
// carried along the renames of the view done before that operation, in the order of their ids, as deletedThroughView
// follows it.
func (p *pass) presentedWhen(path string, id int64) string {
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.ID >= id {
			break
		}
		if to, ok := carriedBy(v, path, ""); ok && v.State == catalog.OpDone {
			path = to
		}
	}
	return path
}

// replacedFile says that a replacement of the view replaced a file: the one its journal names, the file the view
// presented at the name it landed on when it ran (view_ops.presented_id, migration 0039; specs.md §21.2; flaw 148 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-21, "journal the file presented"); for a row from
// before that migration, the file whose path, carried along the renames of the view before it, is that name. Before,
// that path alone said it: a rename a pass decided since, as of a user's swap of two names made directly after a save
// through the view, made the save another file's, and the rename that followed it ended changed until the net.
//
// A file the catalog holds by the inode the replacement sent to the trash, at the name it landed on, on its disk, is the
// one it replaced, whatever its journal names: the copy the view read there was that file's, which a pass took in after
// the journal was written, as a pass that runs while the view writes does (flaw 156's "by the inode"). Before, a second
// save through the view, while the pass that took the first in as a file of its own ran, read as replacing the file the
// view's operations named, its replica changed at every pass (the random test of the passes, seed 105794).
func (p *pass) replacedFile(v *catalog.ViewOp, id int64, path string) bool {
	if owner, ok := p.trashedOwner[v.ID]; ok {
		return owner == id
	}
	if v.Presented.Valid {
		if v.Presented.Int64 == 0 {
			return p.adopted[v.ID] == id && id != 0
		}
		return v.Presented.Int64 == id
	}
	return p.presentedWhen(path, v.ID) == v.Path2
}

// adoptedOf gives, of each replacement of the view not taken in that journaled no file of the catalog presented, the
// file a pass took in since what it presented as a copy of: what the view presented at the name it landed on was its
// own, on the replacement's own disk, as the operations of the view before it say, which it sent to the trash there; a
// pass that took that inode in since as a copy of a file, at that name, as a file made again, made it that file (specs.md
// §21.2; flaw 156 of conformance/models/README.md, the maintainer's remedy of 2026-12-21, "by the inode"). Before, a
// save through the view onto a file the view had made at a name, which a pass took in as that name's file made again,
// read as replacing another file, and the copy it replaced as gone: the file held one copy, its replica changed at
// every pass.
func (p *pass) adoptedOf(ctx context.Context) (map[int64]int64, error) {
	var out map[int64]int64
	for i := range p.viewOps {
		v := &p.viewOps[i]
		key := sentToTrash(v)
		if v.Kind != catalog.ViewReplace || v.Folder || !v.Presented.Valid || v.Presented.Int64 != 0 || key == "" || v.TrashDisk() != v.Disk {
			continue
		}
		before := make([]view.Op, 0, i)
		for j := range p.viewOps[:i] {
			before = append(before, view.OpOf(&p.viewOps[j]))
		}
		if s := view.Resolve(before, v.Path2); s.Kind != view.FromDisk || s.Disk != v.Disk {
			continue
		}
		known, err := catalog.KnownCopiesByKey(ctx, p.db, v.Disk, []string{key})
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		for _, k := range known {
			if k.Path == v.Path2 {
				if out == nil {
					out = map[int64]int64{}
				}
				out[v.ID] = k.FileID
			}
		}
	}
	return out, nil
}

// trashedOwnerOf gives, of each replacement of the view not taken in that sent a copy on its own disk to the trash, the
// file whose row on that disk holds that copy's inode at the name it landed on (replacedFile). But a file the view had
// taken from that name before, by operations done: one an earlier replacement of the view replaced there, which its
// journal names, or one it renamed away from there, as the inode it moved says, unless it brought it back there since.
// The view presented another file there, or none, never that copy, left on its disk for the replacement to find
// (flaw 145's "left for"; flaw 160 of conformance/models/README.md, the maintainer's remedy of 2026-12-22, "in
// order"). Before, a save through the view over a file the view had renamed onto another's name read as a version of
// the file it had replaced there first, once a pass took that file to that name, and the file it was a version of
// waited for that name for good (the random test of the passes, seed 114984); and a new file saved at the old name of a
// film the view had renamed read as the film modified, as before flaw 145's remedy. Nor the file of a copy behind there,
// whose file has another path: the view presents a file at its path alone, and what the journal names says whether that
// file was there when the replacement ran, a pass having followed a user's rename of it since (flaw 140). Before, a film
// saved twice through the view at the name another had left, renamed directly while a disk was away, the second time on
// that disk, read as that other film modified.
func (p *pass) trashedOwnerOf(ctx context.Context) (map[int64]int64, error) {
	var out map[int64]int64
	for i := range p.viewOps {
		v := &p.viewOps[i]
		key := sentToTrash(v)
		if v.Kind != catalog.ViewReplace || v.Folder || key == "" || v.TrashDisk() != v.Disk {
			continue
		}
		known, err := catalog.KnownCopiesByKey(ctx, p.db, v.Disk, []string{key})
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		for _, k := range known {
			if k.Path != v.Path2 || k.FilePath != v.Path2 {
				continue
			}
			left, err := p.leftThereBefore(ctx, i, v.Path2, k.FileID)
			if err != nil {
				return nil, err
			}
			if !left && v.Presented.Valid && v.Presented.Int64 != k.FileID {
				if left, err = catalog.ViewTookAway(ctx, p.db, v.ID, v.Path2, k.FileID); err != nil {
					return nil, fmt.Errorf("catalog: %w", err)
				}
			}
			if !left {
				if out == nil {
					out = map[int64]int64{}
				}
				out[v.ID] = k.FileID
			}
		}
	}
	return out, nil
}

// leftThereBefore says that the operations of the view done before the i-th took a file from a name: a replacement
// that replaced it there, as its journal names it, or a rename or a replacement that moved it away from there, as the
// inode it moved is a copy of it on its disk, with no rename or replacement bringing it back there since.
func (p *pass) leftThereBefore(ctx context.Context, i int, name string, id int64) (bool, error) {
	left := false
	for j := range p.viewOps[:i] {
		r := &p.viewOps[j]
		if r.Folder || r.State != catalog.OpDone || (r.Kind != catalog.ViewReplace && r.Kind != catalog.ViewRename) {
			continue
		}
		if r.Kind == catalog.ViewReplace && r.Path2 == name && r.Presented.Valid && r.Presented.Int64 == id {
			left = true
			continue
		}
		if (r.Path != name && r.Path2 != name) || r.FileKey == "" {
			continue
		}
		known, err := catalog.KnownCopiesByKey(ctx, p.db, r.Disk, []string{r.FileKey})
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if slices.ContainsFunc(known, func(k catalog.KnownCopy) bool { return k.FileID == id }) {
			left = r.Path == name
		}
	}
	return left, nil
}

// replacedByView says that what a look found at a copy's place, of the inode key, is the file a replacement of the
// view, done and not taken in, put there over that copy's file, which the view presented at that name when it ran: the
// version presented replaced, whatever version that disk held, as the view never presents a stale copy (specs.md §15.4,
// §21.2; flaw 144 of conformance/models/README.md, the maintainer's remedy of 2026-12-20, "the last counts"). Before, a
// save through the view that landed on a copy a pass had just made stale read as a version of its own, and its file a
// conflict, though its user saved it twice through the view alone.
func (p *pass) replacedByView(f *catalog.FileRow, c *catalog.CopyRow, key string) bool {
	return p.replacementOf(f, c, key) != nil
}

func (p *pass) replacementOf(f *catalog.FileRow, c *catalog.CopyRow, key string) *catalog.ViewOp {
	place := c.Place(f)
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		v := &open[i]
		if v.Kind == catalog.ViewReplace && !v.Folder && v.State == catalog.OpDone && v.Disk == c.Disk && v.Path2 == place &&
			v.FileKey == key && p.replacedFile(v, f.ID, f.Path) {
			return v
		}
	}
	return nil
}

// replacedSince says that the view's journal holds, journaled since this pass read it, a replacement of the view on a
// copy's disk at its place, under way or done: what a look found replaced there may be that replacement, which this
// pass did not read, a change of the version the view presented (specs.md §15.4, §21.2; flaw 144 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-20, "the last counts"). The file waits for the next
// pass, at once, which reads it. Before, a save through the view that landed while the look ran, on a disk walked after
// it, read as a version of its own, and its file a conflict, though its user saved it twice through the view alone (the
// random test of the passes, seed 119798).
func (p *pass) replacedSince(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow) (bool, error) {
	now, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	place := c.Place(f)
	return slices.ContainsFunc(now, func(w catalog.ViewOp) bool {
		return w.ID >= p.viewNext && w.Kind == catalog.ViewReplace && !w.Folder && w.Disk == c.Disk && w.Path2 == place
	}), nil
}

// savedSince gives the copies on a disk that saves through the view put at their file's path and that the view moved from
// there, or sent to the trash, by a later operation done, no pass having walked the disk in between: the save landed over
// something else than a copy in sync of its file, a stale one, a file put there directly, or another file's copy behind,
// so that no row says the file had that version there (specs.md §21.2; conformance/models/README.md, "Saved over
// something else, then deleted"). The walk gives each its row first (watch.Look.ViewSaved), and finds it gone, or moved, as it would have had
// it run in between. Before, nothing said so: the file came back in its version before, from its copies on the other
// disks, where its user had deleted it, renamed it or put another in its place. A version the same file replaced again
// at that name is none of these: the last one alone is.
func (p *pass) savedSince(ctx context.Context, disk string, names []watch.Named) ([]catalog.SavedCopy, error) {
	var out []catalog.SavedCopy
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		v := &open[i]
		if v.Kind != catalog.ViewReplace || v.Folder || v.State != catalog.OpDone || v.Disk != disk || v.FileKey == "" ||
			sentToTrash(v) == "" || v.TrashDisk() != disk || !looksAt(names, v.Path2) {
			continue
		}
		at := slices.IndexFunc(open[i+1:], func(w catalog.ViewOp) bool {
			return sentToTrash(&w) == v.FileKey && w.TrashDisk() == disk ||
				!w.Folder && (w.Kind == catalog.ViewRename || w.Kind == catalog.ViewReplace) && w.Disk == disk && w.FileKey == v.FileKey
		})
		if at < 0 || open[i+1+at].State != catalog.OpDone {
			continue
		}
		f, err := catalog.FileAt(ctx, p.db, v.Path2)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f == nil || !p.replacedFile(v, f.ID, f.Path) {
			continue
		}
		// Saved again there: what took its place is no copy of a file the catalog knows by its inode. Or another file was
		// renamed there, as the journal of the save that replaced that one says (flaw 186).
		if w := &open[i+1+at]; w.Kind == catalog.ViewReplace && sentToTrash(w) == v.FileKey &&
			(p.keyFiles[disk+"\x00"+w.FileKey] == 0 || w.Presented.Int64 != 0 && w.Presented.Int64 != f.ID) {
			continue
		}
		decided, err := catalog.GoneSince(ctx, p.db, disk, f.ID, v.AtNS)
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
		out = append(out, catalog.SavedCopy{FileID: f.ID, AtNS: v.AtNS})
	}
	return out, nil
}

// looksAt says that a look limited to names reads a path, at one of them or below it; any path, with no names.
func looksAt(names []watch.Named, path string) bool {
	return names == nil || slices.ContainsFunc(names, func(n watch.Named) bool {
		return n.Path == path || strings.HasPrefix(path, n.Path+"/")
	})
}

// leftForAnother reads, of each replacement of the view done and not taken in, the copy its own disk held at its new
// name that is no copy of the file the view presented there when it ran: the copy of a file the view had renamed away
// from that name before, which waited there for a pass to follow that rename. The replacement sent that copy to the
// trash and put another file at the name: the copy is gone, and no change of its file nor a deletion of it, which its
// other copies keep at the name the view gave it; what is at the old name is a file of its own, which no row holds, the
// next pass's at once (specs.md §21.2; flaw 145 of conformance/models/README.md, the maintainer's remedy of 2026-12-20,
// "two files"). Before, it read as its file replaced: the new file took the name the view had given the other on every
// disk, nothing was left at the old one, and the file renamed went to the trash.
func (p *pass) leftForAnother(ctx context.Context) error {
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		v := &open[i]
		key := sentToTrash(v)
		if v.Kind != catalog.ViewReplace || v.Folder || v.State != catalog.OpDone || key == "" || v.TrashDisk() != v.Disk || !p.walked[v.Disk] {
			continue
		}
		known, err := catalog.KnownCopiesByKey(ctx, p.db, v.Disk, []string{key})
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		for _, k := range known {
			s := watch.SeenOf(p.seen[v.Disk], k.FileID)
			if k.Path != v.Path2 || s == nil || p.replacedFile(v, k.FileID, k.FilePath) || p.replacedBefore(open[:i], v.Path2, k.FileID, k.FilePath) && !p.changedBeside(v.Disk, k.FileID) {
				continue
			}
			// Nothing may be left at the name either, as what the replacement put there went since: that copy is no more a
			// deletion of its file then.
			replaced := s.Verdict == solver.VerdictReplaced
			if !replaced && s.Verdict != solver.VerdictGone {
				continue
			}
			// The journal names another file than this one's (flaw 148); a row from before it, read as below.
			other := v.Presented.Valid
			if !other {
				var err error
				if other, err = p.anotherAt(ctx, v, k.FileID); err != nil {
					return err
				}
			}
			if !other {
				continue
			}
			if p.leftFor == nil {
				p.leftFor = map[string]bool{}
			}
			p.leftFor[v.Disk+"\x00"+key] = true
			if err := p.readsGone(ctx, v.Disk, s, k.Path, replaced); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pass) changedBeside(disk string, id int64) bool {
	for on, seen := range p.seen {
		if s := watch.SeenOf(seen, id); on != disk && s != nil && (s.Verdict == solver.VerdictEdited || s.Verdict == solver.VerdictReplaced) {
			return true
		}
	}
	return false
}

func (p *pass) replacedBefore(ops []catalog.ViewOp, name string, id int64, path string) bool {
	return slices.ContainsFunc(ops, func(v catalog.ViewOp) bool {
		key := v.Disk + "\x00" + v.FileKey
		return v.Kind == catalog.ViewReplace && !v.Folder && v.State == catalog.OpDone && v.Path2 == name &&
			p.keyFiles[key] != id && p.savedKeys[key] != id && p.replacedFile(&v, id, path)
	})
}

// goneThenTaken reads each copy that the view sent to the trash from the name it presented its file at then
// (goneFromItsPath), another than the one the catalog places that copy at, which holds something else since: that copy
// is gone, a deletion of its file or its replacement, and what is at the name the catalog knows is no version of that
// file, which had left it, but a file of its own, the next pass's at once (specs.md §15.12, §21.2; the second gap of
// flaw 145's remedy, "two files", conformance/models/README.md). It had left that name with its folder, which the view
// renamed, no pass having taken that in; or it is behind, its file having followed a rename from another disk. Before, it
// read as the copy replaced: a film put at the old name of one deleted through the view took the name the folder's
// rename had given that one, on every disk. What is put at the very name a file was deleted from is that file made
// again, its next version; but not where the view replaced its version there, then renamed the one it put away from that
// name: the copy the replacement sent to the trash is gone, and what is at the name since is another file (flaw 185).
func (p *pass) goneThenTaken(ctx context.Context) error {
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		key, disk := sentToTrash(&open[i]), open[i].TrashDisk()
		if key == "" {
			continue
		}
		known, err := catalog.KnownCopiesByKey(ctx, p.db, disk, []string{key})
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		for _, k := range known {
			s := watch.SeenOf(p.seen[disk], k.FileID)
			if s == nil || s.Verdict != solver.VerdictReplaced {
				continue
			}
			if k.Path == open[i].Path2OrPath() {
				if !carriedAwaySince(open, i) {
					continue
				}
			} else if !p.goneFromItsPath(k.FileID, k.FilePath, disk, key) {
				continue
			}
			if p.takenSince == nil {
				p.takenSince = map[string]bool{}
			}
			p.takenSince[disk+"\x00"+key] = true
			if err := p.readsGone(ctx, disk, s, k.Path, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pass) goneThenSavedOver(ctx context.Context) error {
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		v := &open[i]
		if v.Folder || v.State != catalog.OpDone || v.FileKey == "" || v.Kind != catalog.ViewRename && v.Kind != catalog.ViewReplace || !p.walked[v.Disk] {
			continue
		}
		at, err := catalog.CopiesPlacedAt(ctx, p.db, v.Disk, v.Path2)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		for _, k := range at {
			s := watch.SeenOf(p.seen[v.Disk], k.FileID)
			if s == nil || s.Verdict != solver.VerdictReplaced || !k.FileKey.Valid || v.TrashDisk() == v.Disk && sentToTrash(v) == k.FileKey.String {
				continue
			}
			if k.FileKey.String == v.FileKey {
				reused, err := inodeReused(ctx, p.db, p.madeSince, v.Disk, v.FileKey, k.FileID)
				if err != nil {
					return err
				}
				if !reused {
					continue
				}
			}
			if v.Kind == catalog.ViewReplace && p.replacedFile(v, k.FileID, k.FilePath) ||
				v.Kind == catalog.ViewRename && p.presentedWhen(k.FilePath, v.ID) == v.Path2 {
				continue
			}
			if p.takenSince == nil {
				p.takenSince = map[string]bool{}
			}
			p.takenSince[v.Disk+"\x00"+k.FileKey.String] = true
			if err := p.readsGone(ctx, v.Disk, s, k.Path, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func carriedAwaySince(open []catalog.ViewOp, i int) bool {
	v, at := &open[i], open[i].Path2
	disk, key := v.Disk, v.FileKey
	if v.Kind != catalog.ViewReplace || v.Folder || v.FileKey == "" {
		return false
	}
	for j := i + 1; j < len(open); j++ {
		u := &open[j]
		if u.State != catalog.OpDone {
			continue
		}
		if to, ok := carriedBy(u, at, disk); ok && (u.Folder || u.FileKey == key) {
			at = to
		} else if at == v.Path2 && u.Kind == catalog.ViewReplace && u.Path2 == at && u.FileKey != "" {
			disk, key = u.Disk, u.FileKey
		}
	}
	return at != v.Path2
}

// readsGone has a copy a look read otherwise read as gone, what is at its place, if anything, being a file of its own,
// which no row holds. Its file is decided in this pass, though no look found another copy of it moved or gone.
func (p *pass) readsGone(ctx context.Context, disk string, s *watch.CopySeen, place string, taken bool) error {
	s.Verdict, s.Overwritten = solver.VerdictGone, false
	if taken {
		p.noRow[disk] = append(p.noRow[disk], place)
	}
	if !p.apply {
		return nil
	}
	clock := []catalog.CopyClock{{FileID: s.FileID, Kind: string(solver.VerdictGone)}}
	if err := catalog.StartClocks(ctx, p.db, disk, p.now, clock); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// anotherAt says that a replacement of the view landed on a name where the view presented another file than the one
// whose copy it sent to the trash: the view replaces only what it presents, and answers a rename onto a name it
// presents nothing at, which a disk holds, as across two filesystems. What the view presented there had gone elsewhere
// through the view before the replacement; or another file came there through the view before it; or a disk walked
// holds there a file the catalog does not know; or the catalog holds another file at that name. Otherwise it presented
// the file itself there, whose path a pass changed since, deciding a rename a user made directly on another disk: the
// replacement is that file's, which follows its rename (flaw 140).
func (p *pass) anotherAt(ctx context.Context, v *catalog.ViewOp, fileID int64) (bool, error) {
	if p.presentedWhen(v.Path2, v.ID) != v.Path2 {
		return true, nil
	}
	for i := range p.viewOps {
		u := &p.viewOps[i]
		if u.ID >= v.ID {
			break
		}
		if u.State == catalog.OpDone && !u.Folder && broughtTo(u) == v.Path2 {
			return true, nil
		}
	}
	for disk, names := range p.noRow {
		if disk != v.Disk && slices.Contains(names, v.Path2) {
			return true, nil
		}
	}
	f, err := catalog.FileAt(ctx, p.db, v.Path2)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return f != nil && f.ID != fileID, nil
}

// broughtTo gives the name an operation of the view put a file at, "" for one that put none.
func broughtTo(u *catalog.ViewOp) string {
	switch u.Kind {
	case catalog.ViewCreate, catalog.ViewSymlink, catalog.ViewMove:
		return u.Path
	case catalog.ViewRename, catalog.ViewReplace, catalog.ViewLink:
		return u.Path2
	}
	return ""
}
