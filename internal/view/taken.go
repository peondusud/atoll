package view

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
)

// NodeOfStat presents what a look found on a disk, as the view presents what it made or wrote there (specs.md §21.2):
// a folder with one link, a symbolic link with its target, anything else as a file, of its inode as a walk records its
// file key.
func NodeOfStat(disk string, st *fsx.Stat, target string) *Node {
	n := &Node{Kind: NodeFile, Disk: disk, Mode: st.Mode, UID: st.Uid, GID: st.Gid, Size: st.Size,
		MtimeNS: st.Mtime.Sec*1_000_000_000 + st.Mtime.Nsec, Nlink: int64(st.Nlink), FileKey: strconv.FormatUint(st.Ino, 10)}
	switch st.Kind {
	case fsx.KindDir:
		n.Kind, n.Nlink, n.FileKey = NodeDir, 1, ""
	case fsx.KindSymlink:
		n.Kind, n.Target, n.Size, n.FileKey = NodeSymlink, target, int64(len(target)), ""
	case fsx.KindFile, fsx.KindOther:
	}
	return n
}

// OpOf is an operation of the view's journal as Resolve reads it: a move planned whose copy is not at its name yet
// presents the disk it leaves (specs.md §21.2).
func OpOf(r *catalog.ViewOp) Op {
	return Op{Kind: r.Kind, Disk: r.Disk, Path: r.Path, Path2: r.Path2, Folder: r.Folder, Disk2: r.Disk2, Planned: r.AtSource(),
		Holders: slices.Clone(r.Holders)}
}

// Look is what a pass finds on a disk at a path: nil when nothing is there, and false when it did not look, as on a
// disk it did not walk.
type Look func(ctx context.Context, disk, path string) (*Node, bool, error)

// TakenIn says which of the view's operations no pass has taken in a pass takes in (specs.md §21.2): each done, in the
// order of their ids, once the catalog alone presents at each path it touched what the view presents with all of them,
// or at one the view emptied what took that name since (refilled), and for a folder once every disk the pass could read
// was walked, so that nothing presented changes then. One that is not taken in holds back each later one at, below or above one of its paths. cacheInView says that the view presents
// the cache disks, as with view.engine = "atoll" (specs.md §19): what it made there, the catalog presents too. moot
// names those a user undid directly on a disk, which the pass takes in as they are, whatever the catalog presents, the
// catalog then presenting what the disks hold (conformance/models/README.md, flaws 20 and 21, the maintainer's remedy,
// 2026-11-24). apart names those among them done on a disk never read again, which the operations before them are
// compared without: what they left went with that disk, or is on the others, where the catalog alone presents it.
// Before, the view presented the name from that disk, no look reads it, and neither they nor any operation before them
// there were taken in: the view hid what the other disks hold at that name, for good (flaw 134). One of those is taken
// in even where an operation before it waits at the name of a file in conflict, which stands until someone resolves
// it: the view presents nothing of its own, and laid over the others it presented that name from a disk never read
// again, which answered an error until the conflict was resolved (flaw 155, the maintainer's remedy of 2026-12-21, "as
// flaw 132"). Any other wait holds it back, as a pass reads from it, while it is open, what it left on the others.
// Nor does what the catalog holds on a disk failed count in what is compared, as one retired presents nothing: no pass
// changes that, so nothing at that name waits for it. Before, a film's copy left on such a disk alone, which the catalog
// presents last, never agreed with a name the view had emptied or taken on another disk (a gap of flaw 134's remedy).
func TakenIn(ctx context.Context, db *sql.DB, open []catalog.ViewOp, walkedAll, cacheInView bool, look Look, moot, apart map[int64]bool) ([]int64, error) {
	t := &Tree{db: db, cacheInView: cacheInView}
	disks, err := t.disks(ctx)
	if err != nil {
		return nil, err
	}
	for i := range disks {
		if disks[i].State == solver.DiskFailed {
			disks[i].State = solver.DiskRetired
		}
	}
	ops := make([]Op, 0, len(open))
	laid := make([]catalog.ViewOp, 0, len(open))
	for i := range open {
		undone := moot[open[i].ID] && !open[i].Folder && (open[i].Kind == catalog.ViewReplace || open[i].Kind == catalog.ViewRename)
		if !apart[open[i].ID] && !undone {
			ops, laid = append(ops, OpOf(&open[i])), append(laid, open[i])
		}
	}
	if t.unheld, err = unheldOf(ctx, db, open); err != nil {
		return nil, err
	}
	// held holds the paths of the operations not taken in, and hard those of them not at the name of a file in
	// conflict, which alone hold back an operation done on a disk never read again (flaw 155).
	var held, hard []string
	var taken []int64
	for i := range open {
		v := &open[i]
		paths := []string{v.Path}
		if v.Path2 != "" {
			paths = append(paths, v.Path2)
		}
		holding := held
		if apart[v.ID] {
			holding = hard
		}
		blocked := slices.ContainsFunc(paths, func(p string) bool {
			return slices.ContainsFunc(holding, func(h string) bool { return at(p, h) || at(h, p) })
		})
		ok := !blocked && v.State == catalog.OpDone && (!v.Folder || walkedAll)
		compare := paths
		if !v.Folder {
			compare = carriedOn(open[i+1:], paths)
		}
		for j := 0; ok && !moot[v.ID] && j < len(compare); j++ {
			if ok, err = t.agrees(ctx, disks, ops, compare[j], look); err != nil {
				return nil, err
			}
			if !ok {
				if ok, err = t.refilled(ctx, disks, laid, compare[j], look); err != nil {
					return nil, err
				}
			}
		}
		if ok {
			taken = append(taken, v.ID)
			continue
		}
		held = append(held, paths...)
		if len(apart) == 0 {
			continue
		}
		conflict, err := t.atConflict(ctx, paths)
		if err != nil {
			return nil, err
		}
		if !conflict {
			hard = append(hard, paths...)
		}
	}
	return taken, nil
}

// atConflict says whether one of an operation's paths is the name of a file the catalog holds in conflict, which stands
// until someone resolves it: what it holds back at its paths, an operation done on a disk never read again passes
// (TakenIn; flaw 155).
func (t *Tree) atConflict(ctx context.Context, paths []string) (bool, error) {
	rows, err := catalog.ViewRowsOf(ctx, t.db, paths)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return slices.ContainsFunc(paths, func(p string) bool {
		return rows[p].File != nil && rows[p].File.State == string(solver.StateConflict)
	}), nil
}

// carriedOn gives the paths of a file's operation of the view and each place the later folders' renames of the view
// carried them to, in their order (ComparedAt in ViewNames.tla): the view presents the file's names there, which the
// catalog alone must present too before the operation is taken in. Before, a file renamed through the view inside a
// folder renamed and back agreed at names the rename back left empty, and a pass took it in while the catalog still
// held the file at its old name, which the view presented then, the user's rename undone, from a disk that held it at
// its new name (conformance/models/README.md, the ViewReadable candidate of 2026-12-05).
func carriedOn(later []catalog.ViewOp, paths []string) []string {
	var places []string
	for _, path := range paths {
		places = append(places, path)
		for i := range later {
			if w := &later[i]; w.Kind == catalog.ViewRename && w.Folder && w.Path2 != "" && at(path, w.Path) {
				path = w.Path2 + path[len(w.Path):]
				places = append(places, path)
			}
		}
	}
	return places
}

// unheld is a folder's rename or removal of the view that journaled the disks that held the folder: its old name, or
// the name it removed, and those disks.
type unheld struct {
	from    string
	holders []string
}

// unheldOf gives the folders' renames and removals among the view's operations that journaled their holders (specs.md
// §21.2): a removal since migration 0034 ("keyed-left", the maintainer's remedy of 2026-12-08), which takes away from a
// disk only the folder it keyed there, as a rename takes only the folder it held. A removal's name, and a rename's old
// name, keep too the disks a later operation of the view named at or below them, the open operations given in the order
// of their ids: what the view put there since is its own, which it presents from that disk and the catalog alone must
// present too. Before, a folder the view made again at that name on a disk the removal never held was left out there,
// and neither the make nor any operation before it at that name was taken in, for good (TLC, ViewNamesRmdirLive,
// 2026-12-08); at a rename's old name, the same (conformance/models/README.md, flaw 57, the maintainer's remedy of
// 2026-12-08, "later-own"). A removal leaves out too a disk it keyed a folder on whose entry at its name records
// another, by its inode, or born after the removal was journaled: one made there since, a user's, which the removal
// never takes, and which the catalog alone presents once it is taken in (conformance/models/README.md, flaw 101, the
// maintainer's remedy of 2026-12-16, "keyed-gone": before, the removal never agreed, and the view hid that folder, and
// every file below it, for good). The folder it keyed, left there, keeps that disk, and the removal waits for it as
// before (jobs.removeLeftAt, jobs.leftWaits). A removal done leaves out too a disk it keyed nothing on, as one it
// never reached: it held no handle there and neither the journal nor the catalog knew a folder there, or it found none
// there; what that disk holds at its name since is presented again (flaw 101's second form, found by TLC, the
// maintainer's remedy of 2026-12-17, "unkeyed-left": before, a folder a user made there directly while the view held no
// handle on it kept the removal open for good). One under way, or that waits (jobs.leftWaits), has not reached its
// holders yet, and keeps them. A removal done leaves out too a disk whose folder it keyed holds something a walk found
// below its name (filledOn).
func unheldOf(ctx context.Context, db *sql.DB, open []catalog.ViewOp) ([]unheld, error) {
	var list []unheld
	for i := range open {
		v := &open[i]
		if (v.Kind != catalog.ViewRename && v.Kind != catalog.ViewRmdir) || !v.Folder || v.Holders == nil {
			continue
		}
		holders := slices.Clone(v.Holders)
		if v.Kind == catalog.ViewRmdir {
			rows, err := catalog.ViewRowsOf(ctx, db, []string{v.Path})
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			filled, err := filledOn(ctx, db, open[:i], v)
			if err != nil {
				return nil, err
			}
			holders = slices.DeleteFunc(holders, func(disk string) bool {
				key := v.HolderKeys[disk]
				if key == "" {
					return v.State == catalog.OpDone
				}
				return slices.Contains(filled, disk) || slices.ContainsFunc(rows[v.Path].Entries, func(e catalog.ViewEntry) bool {
					return e.Disk == disk && (e.Key != key || e.BornNS.Valid && e.BornNS.Int64 > v.AtNS)
				})
			})
		}
		for j := i + 1; j < len(open); j++ {
			if w := &open[j]; at(w.Path, v.Path) || w.Path2 != "" && at(w.Path2, v.Path) {
				holders = append(append(holders, w.Disk, w.Disk2), w.Holders...)
			}
		}
		list = append(list, unheld{from: v.Path, holders: holders})
	}
	return list, nil
}

// filledOn gives the disks of a folder's removal of the view, done, whose folder it keyed holds something the catalog
// records a walk found below its name there: a user's, put there directly before the removal reached that disk, which
// refused it, not empty (catalog.FoundBelow). The removal's take-in leaves them out, and what they hold there is
// presented again, the folder and what it holds, as a removal those disks refused; its folders the other disks held,
// empty, go as before (specs.md §21.2; conformance/models/README.md, flaw 102, the maintainer's remedy of 2026-12-17,
// "filled-kept": before, that folder never emptied, no pass took it away, the removal was never taken in, and the view
// hid the folder, and the user's files in it, for good). None while an operation of the view before it is open below or
// above its name, those given: what that one deleted or moved from below it, which a pass has yet to take away, is no
// user's, and holds the removal back. One at its very name does not: the view's make of that folder, the user's
// answering it, waits for the removal, which would wait for it, for good (TLC, FlawViewRmdirFilledLive, 2026-12-17).
func filledOn(ctx context.Context, db *sql.DB, before []catalog.ViewOp, v *catalog.ViewOp) ([]string, error) {
	if v.State != catalog.OpDone {
		return nil, nil
	}
	near := func(p string) bool { return p != "" && p != v.Path && (at(p, v.Path) || at(v.Path, p)) }
	for i := range before {
		if w := &before[i]; near(w.Path) || near(w.Path2) {
			return nil, nil
		}
	}
	var filled []string
	for _, disk := range v.Holders {
		if v.HolderKeys[disk] == "" {
			continue
		}
		found, err := catalog.FoundBelow(ctx, db, disk, v.Path)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if found {
			filled = append(filled, disk)
		}
	}
	return filled, nil
}

// dropUnheld leaves out of the catalog's rows at or below the old name of a folder's rename of the view what a disk
// that held none of that folder then holds: a folder or a file made there since, a user's, which the rename never
// takes, and which the catalog alone presents once the rename is taken in, as the view does not before (specs.md §21.2;
// the maintainer's remedy, 2026-12-04). So at the name of a folder's removal of the view, which takes away nothing a
// disk that held none of that folder holds there, a folder a walk that waited there recorded only since, or one a user
// made there after: before, the removal never agreed, and the view hid that folder for good (keyed-left, the
// maintainer's remedy of 2026-12-08; conformance/models/README.md, observation 13).
func (t *Tree) dropUnheld(rows map[string]catalog.ViewAt) {
	for path, row := range rows {
		for _, u := range t.unheld {
			if !at(path, u.from) {
				continue
			}
			kept := func(disk string) bool { return slices.Contains(u.holders, disk) }
			row.Entries = slices.DeleteFunc(slices.Clone(row.Entries), func(e catalog.ViewEntry) bool { return !kept(e.Disk) })
			if row.File != nil {
				f := *row.File
				f.Copies = slices.DeleteFunc(slices.Clone(f.Copies), func(c catalog.ViewCopy) bool { return !kept(c.Disk) })
				row.File = &f
				if len(f.Copies) == 0 {
					row.File = nil
				}
			}
		}
		rows[path] = row
	}
}

// refilled says whether a name the view emptied is another's since, given it directly on a disk: the last operation of
// the view at that name is a file's rename, replacement or deletion, done, that took the file away from it, and the
// catalog presents there what its disk holds, a file's copies all settled, none moved, gone or on its way to the trash,
// and the one on the operation's disk, if any, the inode found there, as a pass records it of a file in conflict too
// (jobs.recordVersions). Nothing of the operation is left to wait for at that name (specs.md §21.2;
// conformance/models/README.md, flaw 111, the maintainer's remedy of 2026-12-19, "refilled").
// Before, as the view presents nothing at a name it emptied, where the catalog holds that file, the operation was never
// taken in: the view hid the file, and refused a folder's rename above it, for good.
func (t *Tree) refilled(ctx context.Context, disks []Disk, open []catalog.ViewOp, path string, look Look) (bool, error) {
	var v *catalog.ViewOp
	for i := range open {
		if at(path, open[i].Path) || at(path, open[i].Path2) {
			v = &open[i]
		}
	}
	emptied := v != nil && v.Path == path && !v.Folder && v.State == catalog.OpDone &&
		slices.Contains([]string{catalog.ViewRename, catalog.ViewReplace, catalog.ViewUnlink}, v.Kind)
	if !emptied {
		return false, nil
	}
	rows, err := catalog.ViewRowsOf(ctx, t.db, []string{path})
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	alone, err := t.present(disks, Source{Kind: FromCatalog, Paths: []string{path}}, path, rows)
	if err != nil || alone == nil {
		return false, err
	}
	held := map[string]string{alone.Disk: alone.FileKey}
	if f := rows[path].File; f != nil {
		for i := range f.Copies {
			c := &f.Copies[i]
			if neverRead(disks, c.Disk) {
				continue
			}
			if c.GoneKind != "" || c.Deleted {
				return false, nil
			}
			if c.Disk == v.Disk {
				held[c.Disk] = c.FileKey
			}
		}
	}
	for disk, key := range held {
		live, looked, err := look(ctx, disk, path)
		if err != nil || !looked || live == nil || live.Kind != alone.Kind {
			return false, err
		}
		if live.FileKey != key {
			return false, nil
		}
	}
	return true, nil
}

// neverRead says that a disk is failed or out of the pool: what its rows say of a copy there waits for nothing.
func neverRead(disks []Disk, id string) bool {
	at := slices.IndexFunc(disks, func(d Disk) bool { return d.ID == id })
	return at < 0 || disks[at].State == solver.DiskFailed || disks[at].State == solver.DiskRetired
}

// isLost says that every copy of a file is on a disk never read again.
func isLost(disks []Disk, file *catalog.ViewFile) bool {
	return !slices.ContainsFunc(file.Copies, func(c catalog.ViewCopy) bool { return !neverRead(disks, c.Disk) })
}

// agrees says whether the catalog alone presents at a path what the view presents with its operations, but for what
// a disk that held none of a folder the view renamed holds below its old name (dropUnheld).
func (t *Tree) agrees(ctx context.Context, disks []Disk, ops []Op, path string, look Look) (bool, error) {
	rows, err := catalog.ViewRowsOf(ctx, t.db, []string{path})
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	t.dropUnheld(rows)
	alone, err := t.present(disks, Source{Kind: FromCatalog, Paths: []string{path}}, path, rows)
	if err != nil {
		return false, err
	}
	s := Resolve(ops, path)
	switch s.Kind {
	case Absent:
		// A file the catalog holds there, a copy of which a look found moved and no pass has decided yet, has not left:
		// where it goes is still to decide (conformance/models/README.md, flaw 36, the maintainer's remedy, 2026-12-04,
		// "follow"). Its rows present nothing meanwhile, as the clock of that copy runs; a file renamed through the view,
		// then its folder, presents nothing at either of the file's names, and its rename was taken in before the move.
		return alone == nil && !moveUndecided(rows[path].File), nil
	case FromCatalog:
		over, err := catalog.ViewRowsOf(ctx, t.db, s.Paths)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		t.dropUnheld(over)
		with, err := t.present(disks, s, path, over)
		if err != nil {
			return false, err
		}
		return (with == nil) == (alone == nil) && (with == nil || with.Kind == alone.Kind && with.Disk == alone.Disk), nil
	case FromDisk:
	}
	live, looked, err := look(ctx, s.Disk, path)
	switch {
	case err != nil:
		return false, err
	case !looked:
		return false, nil
	case live == nil || alone == nil:
		return live == nil && alone == nil, nil
	case live.Kind != alone.Kind:
		return false, nil
	}
	switch live.Kind {
	// A folder or a link at the name of a file the catalog still holds there, one the view deleted, whose deletion no pass
	// has decided yet: what is left of it is still to take in (specs.md §21.2; conformance/models/README.md, flaw 116).
	// One that only disks never read again held leaves nothing to take in: its row says what they took along (flaw 138).
	case NodeDir:
		return rows[path].File == nil || isLost(disks, rows[path].File), nil
	case NodeSymlink:
		return live.Target == alone.Target && (rows[path].File == nil || isLost(disks, rows[path].File)), nil
	case NodeFile:
	}
	if alone.Size != live.Size {
		return false, nil
	}
	// The catalog may present another copy than the one the view wrote, as the original moved to a copy of the same
	// version with an older creation time, or the only one known: a part written in parallel, on a disk whose time of
	// creation statx gives, beside one where it gives none (ntfs-3g). Nothing presented changes in a byte then, once the
	// catalog holds the copy the view wrote in sync, at the size and time a look finds there, whatever time the copy it
	// presents holds: a copy of one version in sync may hold another, as one on NTFS holds it to 100 ns (specs.md §7,
	// §21.2). Before, that copy's time was compared first, and an operation of the view on another copy than the
	// original, at another time, was never taken in (internal/jobs/viewsince_test.go, the copies 4 ms apart).
	return alone.Disk == live.Disk && alone.MtimeNS == live.MtimeNS || inSyncOn(rows[path].File, live), nil
}

// moveUndecided says that the catalog holds a file a copy of which a look found moved, its clock still running: the
// catalog has not said yet where that file goes.
func moveUndecided(file *catalog.ViewFile) bool {
	return file != nil && slices.ContainsFunc(file.Copies, func(c catalog.ViewCopy) bool { return c.GoneKind == string(solver.VerdictMoved) })
}

// inSyncOn says whether the catalog holds a file's copy on a disk in sync, where it is, by the inode, the size and the
// time a look found there.
func inSyncOn(file *catalog.ViewFile, live *Node) bool {
	if file == nil {
		return false
	}
	for _, c := range file.Copies {
		if c.Disk != live.Disk {
			continue
		}
		return (c.State == string(solver.CopyOK) || c.State == string(solver.CopySurplus)) && c.GoneKind == "" && c.OldPath == "" &&
			c.FileKey == live.FileKey && c.Size.Valid && c.Size.Int64 == live.Size && c.MtimeNS.Valid && c.MtimeNS.Int64 == live.MtimeNS
	}
	return false
}
