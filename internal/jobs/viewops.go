package jobs

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/watch"
)

// What a pass makes of the operations of Atoll's own view (specs.md §21.2): it waits at the paths of those under way,
// as at an operation of its own left planned; a copy the view sent to the trash is gone by the user, which propagates
// whatever deletes.direct says; an empty folder the view removed goes from the disks where it was not empty yet; an
// extended attribute it changed on a copy goes to the file's other copies; and each operation the catalog now presents
// as the view does is taken in.

// readViewOps reads the view's operations no pass has taken in.
func (p *pass) readViewOps(ctx context.Context) error {
	open, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if err := catalog.PresentNow(ctx, p.db, open, p.apply); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.viewOps = open
	if p.madeSince, err = catalog.MadeThroughView(ctx, p.db, open); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if p.keyFiles, err = keyFilesOf(ctx, p.db, open, p.madeSince); err != nil {
		return err
	}
	if p.savedKeys, err = savedKeysOf(ctx, p.db, open, p.keyFiles, p.takenOut); err != nil {
		return err
	}
	if p.replacements, err = replacementsOf(ctx, p.db, open, p.takenOut, p.takenOut); err != nil {
		return err
	}
	if err = p.readBeside(ctx); err != nil {
		return err
	}
	p.throughView, p.trashedAt = throughViewOf(standingOps(open, p.replacements))
	p.throughViewOp, p.trashedAtOp = throughViewOpsOf(standingOps(open, p.replacements))
	p.unreplacedAt = unreplacedOf(open, p.replacements)
	if p.adopted, err = p.adoptedOf(ctx); err != nil {
		return err
	}
	if p.trashedOwner, err = p.trashedOwnerOf(ctx); err != nil {
		return err
	}
	if len(p.throughView)+len(p.trashedAt) > 0 {
		if p.asideStates, err = p.diskStates(ctx); err != nil {
			return err
		}
	}
	if p.viewNext, err = catalog.NextViewOp(ctx, p.db); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.viewSince = p.viewNext
	for i := range open {
		if open[i].State == catalog.OpPlanned {
			p.viewSince = min(p.viewSince, open[i].ID)
		}
	}
	return nil
}

// viewFolderMoves gives a disk, as a folder renamed there, a folder's rename through the view that no walk finds
// (specs.md §15.12, §21.2; conformance/models/README.md, observation 5, the maintainer's choice, 2026-11-24): done, no
// pass has taken it in, the last operation of the view at its names, on the disk its journal names, which this pass
// walked and found holding the folder the journal names by its inode at the new name, where that disk's entry already
// holds it, as no walk of that disk found it at the old name in between. A rename back made on that disk alone does
// that: the catalog still holds the files below the old name, from the first rename, and the other disks hold them
// there. The rename then goes on to the disks it missed, as any folder renamed: the files follow, the copies of that
// disk already there, and each other disk gets a job. Only while the catalog holds a file below the old name, or
// another disk a copy or an entry below it with no such job; never while that disk's entries hold a folder at the old
// name too, or a folder this pass found renamed on that disk, or at neither name, is at, below or above either name.
// It reads the rows as the walks left them, before any decision of this pass: one that a decision of this pass makes
// true waits for the next pass, and meanwhile no copy goes against it (viewKeeps). It also gives those operations whose
// disk holds the folder they name at the new name, which viewKeeps reads.
func (p *pass) viewFolderMoves(ctx context.Context) error {
	// The holders that made a rename and hold a folder at its old name again, a user's, as the walks left them
	// (madeOn): left out of what it missed and of what follows it.
	p.made = map[int64]map[string]bool{}
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind != catalog.ViewRename || !v.Folder || len(v.HolderKeys) == 0 {
			continue
		}
		made, err := p.madeOn(ctx, v)
		if err != nil {
			return err
		}
		p.made[v.ID] = made
	}
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind != catalog.ViewRename || !v.Folder || v.State != catalog.OpDone || v.FileKey == "" || !p.walked[v.Disk] {
			continue
		}
		// The last of its chain, which nothing else of the view touches: it stands at the chain's end, from any name the
		// chain passed to its old name, and a disk that missed it follows it there in one rename (specs.md §21.2;
		// conformance/models/README.md, flaws 44 and 45, the maintainer's remedy of 2026-12-05, "wait then follow").
		// With no later rename, at its new name, as before.
		chain := catalog.ViewChainOf(p.viewOps, v)
		if !chain.Whole || chain.End == chain.From {
			continue
		}
		st, there, looked, err := p.statLooked(ctx, v.Disk, chain.End)
		if err != nil {
			return err
		}
		if !looked || !there || st.Kind != fsx.KindDir || !isFolder(&st, v.FileKey, v.AtNS) {
			continue
		}
		// Nor while a folder's job of that disk takes it back from the chain's end to its old name, a rename back
		// carried there or decided from another disk (takesBack; flaw 50, "back-carried"; StandsV in ViewNames.tla).
		if p.takesBack(p.backJobs[v.Disk], v.Path, chain.End) {
			continue
		}
		for _, name := range chain.Names {
			p.kept = append(p.kept, watch.FolderMove{From: chain.From, To: name})
		}
		p.keptOps = append(p.keptOps, standing{op: v, chain: chain})
		// Observation 5's own: the last operation of the view at its names.
		if chain.Last != v.ID {
			continue
		}
		touches := func(path string) bool { return touchesEither(v, path) }
		if slices.ContainsFunc(p.moves[v.Disk], func(m watch.FolderMove) bool { return touches(m.From) || touches(m.To) }) ||
			slices.ContainsFunc(p.unfound[v.Disk], touches) {
			continue
		}
		known, born, hasBorn, err := catalog.EntryFolderAt(ctx, p.db, v.Disk, v.Path2)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		again, err := catalog.EntryKeyAt(ctx, p.db, v.Disk, v.Path)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if known != v.FileKey || hasBorn && born > v.AtNS || again != "" {
			continue
		}
		missed, err := p.missedBy(ctx, v)
		if err != nil {
			return err
		}
		if missed {
			p.viewMoves[folderKey{v.Disk, v.Path}] = v.Path2
			p.moves[v.Disk] = append(p.moves[v.Disk], watch.FolderMove{From: v.Path, To: v.Path2})
		}
	}
	return nil
}

// readBackJobs reads the folders' jobs queued for each disk, before the pass decides anything (takesBack, carriedBack).
func (p *pass) readBackJobs(ctx context.Context) error {
	p.backJobs = map[string][]catalog.FolderJob{}
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		jobs, err := catalog.FolderJobs(ctx, p.db, id)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		p.backJobs[id] = jobs
	}
	return nil
}

// takesBack says that one of a disk's folders' jobs takes a rename found there back: from at or below the job's new
// name to at or below its old name. Such a rename, a folder's or a copy's, waits for that job, which takes it back where
// the catalog holds it: a rename back carried to that disk, from where the view took the folder, as a user renamed it
// back directly on another disk (carriedBack; specs.md §21.2; conformance/models/README.md, flaw 50, the maintainer's
// remedy of 2026-12-06, "back-carried"; JobBack in ViewNames.tla). Before, a disk back decided the view's rename its
// walk found there, and the others followed it there, undoing the user's rename back. A folder's rename of the view
// does not stand either while such a job of its disk takes it back (viewFolderMoves, standsNow). A job that carries out
// a rename of the view of its own, done and not taken in, from its old name to its new one, takes nothing back: the
// view's rename back of that folder holds it, and it goes (catalog.ViewHold.Back; flaw 38's case, "back-pair").
func (p *pass) takesBack(jobs []catalog.FolderJob, place, target string) bool {
	return slices.ContainsFunc(jobs, func(j catalog.FolderJob) bool {
		return isAtOrBelow(place, j.To) && isAtOrBelow(target, j.From) && !p.carriesOut(j)
	})
}

// carriesOut says that a folder's job carries out a rename of the view the pass read when it began, done, from the
// job's old name to its new one.
func (p *pass) carriesOut(j catalog.FolderJob) bool {
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind == catalog.ViewRename && v.State == catalog.OpDone && v.Path == j.From && v.Path2 == j.To {
			return true
		}
	}
	return false
}

// queuedFolderJobs gives the folders' jobs queued for a disk as they stand now: in the catalog, or, in a dry run, in its
// plan, which holds what the dry run decided so far.
func (p *pass) queuedFolderJobs(ctx context.Context, disk string) ([]catalog.FolderJob, error) {
	if !p.apply {
		return p.planOf(disk).folders, nil
	}
	jobs, err := catalog.FolderJobs(ctx, p.db, disk)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return jobs, nil
}

// carriedBack gives the disks a folder found renamed on a disk carries a folder's rename of the view back to: each other
// disk with a folder's job queued from that rename's old name to the end of its chain, which are the move's new name
// and old name, so that the move makes both names of the job equal, on a holder that rename keyed, which held the folder
// when the view renamed it. The view took the folder there to the chain's end, where the job would have taken it: it
// gets the job from there back to the old name, as a user renamed the folder back directly on the disk that found it,
// rather than none (specs.md §21.2; conformance/models/README.md, flaw 50, the maintainer's remedy of 2026-12-06,
// "back-carried"; CarriedBackOn in ViewNames.tla). Before, the job went; that holder, back, held the folder at the
// chain's end, which its walk read as the view's rename, and the others followed it there, undoing the user's rename
// back. Nothing of that rename's chain holds the job then (catalog.ViewHold.Back). The jobs are those queued when the
// pass began: a decision of its files may have ended that one already, a copy of that holder below the old name being
// at its file's path again (catalog.dropJobsAbove), though that holder, unseen, holds the folder at the chain's end.
func (p *pass) carriedBack(disk string, move watch.FolderMove) []string {
	var back []string
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind != catalog.ViewRename || !v.Folder || v.State != catalog.OpDone || v.Path != move.To {
			continue
		}
		if chain := catalog.ViewChainOf(p.viewOps, v); !chain.Whole || chain.End != move.From {
			continue
		}
		for _, other := range slices.Sorted(maps.Keys(keyedHolders(v))) {
			if other == disk || slices.Contains(back, other) {
				continue
			}
			if slices.ContainsFunc(p.backJobs[other], func(j catalog.FolderJob) bool { return j.From == move.To && j.To == move.From }) {
				back = append(back, other)
			}
		}
	}
	return back
}

// readViewLater reads the operations of the view journaled since the pass began, once its walks ran and before it
// decides: what a walk found at their names may be their doing, which the operations the pass read when it began do
// not explain (specs.md §21.2; flaw 43, the maintainer's remedy of 2026-12-05, "journaled-since").
func (p *pass) readViewLater(ctx context.Context) error {
	open, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.viewLater = slices.DeleteFunc(open, func(v catalog.ViewOp) bool { return v.ID < p.viewNext })
	return nil
}

// touchedSince says whether an operation of the view journaled since the pass began is at, below or above a name of a
// file: its path, where the view presents it, where a copy sits or where a walk found it. Such a file waits for the
// next pass, which reads that operation: decided now, a copy the view moved since would read as a user's move, and the
// file would split in two (specs.md §21.2; flaw 43, the maintainer's remedy of 2026-12-05, "journaled-since").
func (p *pass) touchedSince(f *catalog.FileRow) bool {
	if len(p.viewLater) == 0 {
		return false
	}
	names := []string{f.Path, p.viewPath(f.Path)}
	for i := range f.Copies {
		c := &f.Copies[i]
		names = append(names, c.Place(f))
		if s := p.verdictOf(f, c); s.Verdict == solver.VerdictMoved {
			names = append(names, s.Target)
		}
	}
	return slices.ContainsFunc(p.viewLater, func(v catalog.ViewOp) bool {
		return slices.ContainsFunc(names, func(name string) bool { return touchesEither(&v, name) })
	})
}

// touchesEither says whether a path is at, below or above either name of an operation of the view.
func touchesEither(v *catalog.ViewOp, path string) bool {
	return slices.ContainsFunc([]string{v.Path, v.Path2}, func(name string) bool {
		return name != "" && (isAtOrBelow(path, name) || isAtOrBelow(name, path))
	})
}

// standing is a folder's rename of the view that stands, with its chain (viewFolderMoves).
type standing struct {
	op    *catalog.ViewOp
	chain catalog.ViewChain
}

// atOrAbove says whether an operation of the view renames, removes or makes something at or above either name of
// another: a later one so makes that one not the last there. One strictly below them, a file made, written, deleted or
// renamed inside the folder, does not, nor does a write or an extended attribute, which change no name (specs.md
// §21.2; the maintainer's remedy, 2026-12-04: before, an operation inside the folder let a rename back that a disk
// missed go, and that disk's folder then took the catalog back to the name the user left).
func atOrAbove(w, v *catalog.ViewOp) bool {
	return atOrAboveAny(w, []string{v.Path, v.Path2})
}

// atOrAboveAny says whether an operation of the view renames, removes or makes something at or above one of names.
func atOrAboveAny(w *catalog.ViewOp, names []string) bool {
	if w.Kind == catalog.ViewWrite || w.Kind == catalog.ViewXattr {
		return false
	}
	return slices.ContainsFunc([]string{w.Path, w.Path2}, func(path string) bool {
		return path != "" && slices.ContainsFunc(names, func(name string) bool {
			return name != "" && isAtOrBelow(name, path)
		})
	})
}

// underWay says that a later operation of the view is at or above the old name of a folder's rename of the view or a
// name its chain passed, under way, or journaled since the pass began, which the pass did not read: the rename waits
// for it, as what it leaves on the disks is not known yet (specs.md §21.2; conformance/models/README.md, flaws 44 and
// 45, the maintainer's remedy of 2026-12-05, "wait then follow"; TUnder in ViewNames.tla). Before, a pass took in a
// folder renamed twice in a row by its first rename alone, its file left where no disk held it.
func (p *pass) underWay(open []catalog.ViewOp, v *catalog.ViewOp) bool {
	chain := catalog.ViewChainOf(open, v)
	names := append([]string{v.Path}, chain.Names...)
	at := func(w *catalog.ViewOp) bool { return w.ID > v.ID && atOrAboveAny(w, names) }
	return slices.ContainsFunc(open, func(w catalog.ViewOp) bool { return w.State == catalog.OpPlanned && at(&w) }) ||
		slices.ContainsFunc(p.viewNow, func(w catalog.ViewOp) bool { return w.ID >= p.viewNext && at(&w) })
}

// folderTrail gives the places a folder's path takes through the folders' renames of the view among ops later than
// after, each made on the disk as it journaled it a holder, at or above the path, in their order, the path first
// (Trail in ViewNames.tla).
func folderTrail(ops []catalog.ViewOp, path, disk string, after int64) []string {
	trail := []string{path}
	for i := range ops {
		w := &ops[i]
		if w.ID <= after || w.Kind != catalog.ViewRename || !w.Folder || w.Path2 == "" || !w.HeldOn(disk) || !isAtOrBelow(path, w.Path) {
			continue
		}
		path = w.Path2 + path[len(w.Path):]
		trail = append(trail, path)
	}
	return trail
}

// missedBy says whether a folder's rename through the view has something left to take: a file of the folder the
// catalog holds below the old name (heldBelow), or a copy or an entry another disk that held the folder holds below it
// with no job of that rename. A holder that made the rename, holding at the new name the folder the journal names for
// it, and at the old name another, missed nothing: what it holds below the old name is a user's, made there since,
// which stays where they made it (madeOn; specs.md §21.2; conformance/models/README.md, flaw 42, the maintainer's
// remedy of 2026-12-05, "holder-keys").
func (p *pass) missedBy(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	made := p.made[v.ID]
	if below, err := p.heldBelow(ctx, v, made, nil); err != nil || below {
		return below, err
	}
	others, err := catalog.DisksBelow(ctx, p.db, v.Path, v.Disk)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	// Nor a disk whose folder at the old name Atoll made itself: what it holds there, heldBelow read, its file's.
	for _, other := range slices.DeleteFunc(others, func(id string) bool { _, again := made[id]; return !v.HeldOn(id) || again }) {
		jobs, err := catalog.FolderJobs(ctx, p.db, other)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if !slices.ContainsFunc(jobs, func(j catalog.FolderJob) bool { return j.From == v.Path && j.To == v.Path2 }) {
			return true, nil
		}
	}
	return false, nil
}

// viewKeeps says that a copy's rename would take it from at or below the new name of a folder's rename through the
// view to at or below its old name, while that rename, done and not taken in, is the last operation of the view at its
// names and its disk holds there the folder it names: the rename stands on that disk, and the catalog comes to it,
// the copy waiting where it is meanwhile (specs.md §15.12; conformance/models/README.md, observation 5, the
// maintainer's choice, 2026-11-24). Not one on a disk that holds a folder made at the old name since (madeOn), where a
// user took it back, or the catalog, once another copy was: that rename waits for it there, and it for the rename, which
// neither ended (flaw 123, the maintainer's remedy of 2026-12-19, "a user's move is decided").
func (p *pass) viewKeeps(disk, place, target string) bool {
	return slices.ContainsFunc(p.kept, func(m watch.FolderMove) bool {
		return isAtOrBelow(place, m.To) && isAtOrBelow(target, m.From) && !p.madeAgain(disk, m.From)
	})
}

func (p *pass) awayKeeps(disk, place, target string) bool {
	return slices.ContainsFunc(p.viewOps, func(v catalog.ViewOp) bool {
		return v.Kind == catalog.ViewRename && v.Folder && v.State == catalog.OpDone && !p.looked(v.Disk) && !p.takenOut(v.Disk) &&
			isAtOrBelow(place, v.Path2) && isAtOrBelow(target, v.Path) && !p.madeAgain(disk, v.Path)
	})
}

// madeAgain says that a disk holds a folder made, by a user or by the view for one, at the old name of a folder's rename
// of the view since that rename (madeOn).
func (p *pass) madeAgain(disk, from string) bool {
	return slices.ContainsFunc(p.remade(from), func(v *catalog.ViewOp) bool { return p.made[v.ID][disk] })
}

// missedViewOps gives the folders' renames through the view no pass may take in yet, though the catalog may present
// what the view does (specs.md §21.2; conformance/models/README.md, observation 5, the maintainer's choice,
// 2026-11-24): one a disk that holds the folder, by the catalog's entries at either name, was not looked at by this
// pass, as it may have missed it; and the last operation of the view at its names, done on the disk its journal names,
// which another disk missed: that disk holds at the old name the folder its entry records at either name, and nothing
// at the new; and one whose old name the catalog still holds a file below, no user having undone it, as the take-in
// compares the folder's names alone (conformance/models/README.md, flaw 23, the maintainer's remedy, 2026-11-24): a
// disk that missed it is still to follow, and the rename then goes on to the catalog (viewFolderMoves). A disk
// failed is never read again, and holds nothing back. byFiles names those held by the files below the old name alone,
// which takeInViewOps may take in with their rename back (flaws 38 and 42, "back-pair").
func (p *pass) missedViewOps(ctx context.Context, open []catalog.ViewOp) (held, byFiles map[int64]bool, err error) {
	held, byFiles = map[int64]bool{}, map[int64]bool{}
	failed := map[string]bool{}
	for i := range p.config.Disks {
		if p.config.Disks[i].State == config.DiskFailed {
			failed[p.config.Disks[i].ID] = true
		}
	}
	for i := range open {
		v := &open[i]
		if v.Kind != catalog.ViewRename || !v.Folder || v.State != catalog.OpDone {
			continue
		}
		if p.underWay(open, v) {
			held[v.ID] = true
			continue
		}
		holders := []string{v.Disk}
		for _, path := range []string{v.Path, v.Path2} {
			disks, err := catalog.FolderDisks(ctx, p.db, path)
			if err != nil {
				return nil, nil, fmt.Errorf("catalog: %w", err)
			}
			holders = append(holders, disks...)
		}
		// A disk that held none of the folder when the view renamed it never follows it: a folder at the old name
		// there is a user's, made since, and missed nothing (the maintainer's remedy, 2026-12-04).
		holders = slices.DeleteFunc(holders, func(d string) bool { return !v.HeldOn(d) })
		if slices.ContainsFunc(holders, func(d string) bool { return d != "" && !failed[d] && p.configured(d) && !p.looked(d) }) {
			held[v.ID] = true
			continue
		}
		missed, err := p.missedOn(ctx, open, v, holders)
		if err != nil {
			return nil, nil, err
		}
		if missed {
			held[v.ID] = true
			continue
		}
		// Nor while the catalog holds a file below the old name, which the view presents at the new one, but as a user
		// undid it (flaw 23).
		below, err := p.filesBelow(ctx, v)
		if err != nil {
			return nil, nil, err
		}
		if below {
			held[v.ID] = true
			byFiles[v.ID] = true
			continue
		}
		decided, err := p.movesDecided(ctx, v)
		if err != nil {
			return nil, nil, err
		}
		if !decided {
			held[v.ID] = true
		}
	}
	return held, byFiles, nil
}

// backRenames renames, on a disk, each folder's rename of the view that stands, which that disk missed (backRenamesOn;
// specs.md §15.12, §21.2; conformance/models/README.md, flaw 23, the maintainer's remedy, 2026-11-24). The pass that
// finds it makes it, as a folder's job it runs at once (runFolderJob), after the jobs of that disk, never queued: a job
// could outlive the rename it carries out, which a later rename back undoes. Meanwhile, a folder found renamed and a
// copy found moved against that rename wait (viewKeeps).
func (p *pass) backRenames(ctx context.Context, d *config.Disk, handle *ops.Disk) error {
	jobs, err := p.backRenamesOn(ctx, d)
	if err != nil {
		return err
	}
	for i := range jobs {
		if !p.session.Writable(d.ID) {
			return nil
		}
		made := p.folderRenames
		if err := p.runFolderJob(ctx, d, handle, &jobs[i]); err != nil {
			return err
		}
		// One it could not make yet, as a copy below the old name whose file's path another file holds, which this pass
		// may send to the trash, is the next pass's, at once when this one took something further (nextGoesOn; specs.md
		// §15.12; conformance/models/README.md, flaw 151, the maintainer's remedy of 2026-12-21, "rename at once").
		// Before, the passes came to rest, and the disk kept the folder at its old name until the rescan.
		if p.folderRenames == made {
			p.waits = true
		}
	}
	return nil
}

// backRenamesOn gives the folders' renames of the view that stand which a disk this pass walked missed: it holds at the
// old name the folder its entry records at either name, and nothing at the new. The last of a chain, to the chain's
// end in one rename, which the chain's operations do not hold (flaws 44 and 45, the maintainer's remedy of
// 2026-12-05, "wait then follow").
func (p *pass) backRenamesOn(ctx context.Context, d *config.Disk) ([]catalog.FolderJob, error) {
	var jobs []catalog.FolderJob
	for _, s := range p.keptOps {
		v := s.op
		// Nor one whose old name holds a folder made there again on that disk (madeOn, observation 2).
		if v.Disk == d.ID || !v.HeldOn(d.ID) || p.made[v.ID][d.ID] {
			continue
		}
		stands, err := p.standsNow(ctx, s)
		if err != nil {
			return nil, err
		}
		if !stands {
			continue
		}
		old, found, looked, err := p.statLooked(ctx, d.ID, s.chain.From)
		if err != nil {
			return nil, err
		}
		if !looked || !found || old.Kind != fsx.KindDir {
			continue
		}
		end, taken, _, err := p.statLooked(ctx, d.ID, s.chain.End)
		if err != nil {
			return nil, err
		}
		// A folder a removal of the view keyed there and left does not hold the chain's end: the rename, a folder's
		// job, takes it away first (folderReady, leftGoesFirst; the maintainer's choice of 2026-12-17, observation 23 of
		// conformance/models/README.md, "left-first" for these renames too: before, the rename was not made while that
		// folder held the name, and once the copies' clocks were due they followed one by one into it, leaving the old
		// folder there empty, which the view presented).
		if taken && p.leftRemovalAt(d.ID, s.chain.End, &end) == nil {
			continue
		}
		own, err := p.ownSince(ctx, watch.FolderMove{From: s.chain.From})
		if err != nil {
			return nil, err
		}
		if own[d.ID] {
			continue
		}
		records, err := p.recordsAny(ctx, d.ID, &old, append([]string{v.Path, s.chain.From}, s.chain.Names...))
		if err != nil {
			return nil, err
		}
		if records {
			jobs = append(jobs, catalog.FolderJob{From: s.chain.From, To: s.chain.End, Chain: true})
		}
	}
	return jobs, nil
}

// standsNow says that a folder's rename of the view the pass found standing stands still, as a rename of a disk that
// missed it is about to be made: its disk holds the folder it names at the chain's end, and no folder's job of that disk
// takes it back. The jobs of that disk, which may run first, or a decision of this pass, which may carry the rename back
// there, may have left it since the pass looked (specs.md §21.2; StandsV in ViewNames.tla, read when BackRename runs;
// conformance/models/README.md, flaw 50, the maintainer's remedy of 2026-12-06, "back-carried"). Before, a holder that
// held the folder at the old name, where a user renamed it back directly, got flaw 23's rename to the chain's end in
// the pass whose job took the rename's own disk's folder back.
func (p *pass) standsNow(ctx context.Context, s standing) (bool, error) {
	v := s.op
	st, there, looked, err := p.statLooked(ctx, v.Disk, s.chain.End)
	if err != nil {
		return false, err
	}
	if !looked || !there || st.Kind != fsx.KindDir || !isFolder(&st, v.FileKey, v.AtNS) {
		return false, nil
	}
	queued, err := p.queuedFolderJobs(ctx, v.Disk)
	if err != nil {
		return false, err
	}
	return !p.takesBack(queued, v.Path, s.chain.End), nil
}

// madeOn gives the disks that hold a folder at the old name of a folder's rename of the view again: at the old name,
// walked or spared by this pass, another folder than the one the journal names for that holder by its inode, a
// user's, made there since, whose files stay where they made them, and which follows nothing of that rename (specs.md
// §21.2; conformance/models/README.md, flaw 42, the maintainer's remedy of 2026-12-05, "holder-keys"). On every holder
// the journal keyed, the one that made the rename and the one that missed it alike (observation 2 of 2026-12-05, the
// maintainer's remedy that day, "holder-keys" read on every holder: before, only on a holder that held the folder at
// the new name, and a folder a user made again at the old name on a holder that missed the rename was taken there to
// the new name, as the one it missed). A holder that holds nothing at the old name, or the folder the journal keyed,
// is not among them: what the catalog holds of it there is the folder's, still to follow. On a holder the journal
// never keyed, as one the view held no handle on as it renamed, a folder at the old name born after the rename was
// journaled, by its creation time, is a user's too; one born before, at that very time, or with no creation time to
// read, is taken for the folder the rename missed there, as nothing else tells them apart (conformance/models/README.md,
// flaw 47, the maintainer's remedy of 2026-12-06, "born-after"). And a disk of the pool that held none of the folder
// when the view renamed it: whatever folder is at the old name there came since, renamed there with an older creation
// time included (flaw 121, "put there since", its form on such a disk). None for a rename from before migration 0029.
func (p *pass) madeOn(ctx context.Context, v *catalog.ViewOp) (map[string]bool, error) {
	made := map[string]bool{}
	if len(v.HolderKeys) == 0 {
		return made, nil
	}
	keys := maps.Clone(v.HolderKeys)
	for _, disk := range v.Holders {
		if _, keyed := keys[disk]; !keyed {
			keys[disk] = ""
		}
	}
	for i := range p.config.Disks {
		if disk := p.config.Disks[i].ID; !v.HeldOn(disk) {
			keys[disk] = ""
		}
	}
	for _, disk := range slices.Sorted(maps.Keys(keys)) {
		old, found, looked, err := p.statLooked(ctx, disk, v.Path)
		if err != nil {
			return nil, err
		}
		if !looked || !found || old.Kind != fsx.KindDir {
			continue
		}
		if v.HeldOn(disk) && (keys[disk] == "" || keys[disk] == strconv.FormatUint(old.Ino, 10)) && !bornAfter(&old, v.AtNS) {
			continue
		}
		// Nor a folder Atoll made there itself, for a copy's rename of its own that followed the catalog below the old
		// name: no user's, and what it holds follows the rename (TLC, FlawViewFolderBackLostLive, 2026-12-05).
		key, own, err := catalog.OwnFolder(ctx, p.db, disk, v.Path)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		made[disk] = !own || key != strconv.FormatUint(old.Ino, 10)
	}
	return made, nil
}

// isFolder says that a look found the folder a key the journal recorded at a time names: its inode, born no later than
// that time when the look gives a creation time. A filesystem hands a freed inode out again, ext4 often at once, and a
// folder made since at the name of one removed may hold it: born after, it is another, whatever its inode (the
// maintainer's remedy of 2026-12-06, "born-after" everywhere a folder is known by its inode: before, a user's folder
// made so followed the view's rename of the one removed, with what the user put in it).
func isFolder(st *fsx.Stat, key string, atNS int64) bool {
	return strconv.FormatUint(st.Ino, 10) == key && !bornAfter(st, atNS)
}

// entryRecords gives the inode a disk's entry at a path records, as its last walk found it, and whether that is the
// folder a look found: its inode, born no later than the entry says when both give a creation time (isFolder).
func (p *pass) entryRecords(ctx context.Context, disk, path string, st *fsx.Stat) (string, bool, error) {
	known, born, hasBorn, err := catalog.EntryFolderAt(ctx, p.db, disk, path)
	if err != nil {
		return "", false, fmt.Errorf("catalog: %w", err)
	}
	if !hasBorn {
		return known, known == strconv.FormatUint(st.Ino, 10), nil
	}
	return known, isFolder(st, known, born), nil
}

// bornAfter says that a look found a creation time after a time in nanoseconds: false with none to read.
func bornAfter(st *fsx.Stat, atNS int64) bool {
	born, ok, err := solver.CreationTimeNS(st.Birth.Sec, st.Birth.Nsec)
	return st.HasBirth && err == nil && ok && born > atNS
}

// filesBelow says that the catalog holds a file of the folder below the old name of a folder's rename of the view no
// user undid (heldBelow). A holder that made the rename and holds at its old name a folder a later operation of the view
// made there holds below it the view's own, made for the user after the rename: none of the folder's, which stay where
// the user put them (madeOn, viewMadeAt; flaw 44's cases at the old name, the maintainer's remedy of 2026-12-05,
// "made-past"); but only what the catalog took in there after the rename was journaled: a copy it held there from
// before is the folder's, which the rename waits for (conformance/models/README.md, flaw 53, the maintainer's remedy of
// 2026-12-06, "own-since": before, a walk that read the old name as waiting left the folder's files there in the
// catalog, and the rename was taken in while the view presented them where no disk held them).
func (p *pass) filesBelow(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	past := map[string]bool{}
	for disk, made := range p.made[v.ID] {
		past[disk] = made && p.viewMadeAt(v, disk, v.Path)
	}
	below, err := p.heldBelow(ctx, v, past, func(c *catalog.CopyRow, path string) bool {
		return c.FirstSeenNS < v.AtNS && !p.broughtBelow(v, c.Disk, path)
	})
	if err != nil || !below {
		return false, err
	}
	undone, err := p.folderUndone(ctx, v)
	if err != nil {
		return false, err
	}
	return !undone, nil
}

// broughtBelow says that an operation of the view after a folder's rename, not taken in, brought a file to a path below
// its old name on a disk: a folder's rename that held that disk, to a name at or above the path and at or below the old
// name, or a file's rename or replacement there, which renamed each copy. What it brought is the view's own, whenever the catalog
// first saw it: the catalog took it in there after the rename was journaled ("own-since", the maintainer's remedy of
// 2026-12-06; before, a folder the view renamed to the old name of a rename back held that rename back for good, its
// files older than the rename back).
func (p *pass) broughtBelow(v *catalog.ViewOp, disk, path string) bool {
	return slices.ContainsFunc(p.viewOps, func(w catalog.ViewOp) bool {
		if w.ID <= v.ID || w.Kind != catalog.ViewRename && w.Kind != catalog.ViewReplace || !isAtOrBelow(w.Path2, v.Path) {
			return false
		}
		if w.Folder {
			return w.HeldOn(disk) && isAtOrBelow(path, w.Path2)
		}
		return w.Path2 == path
	})
}

// heldBelow says that the catalog holds a file below the old name of a folder's rename of the view with a copy on a
// disk that held the folder when the view renamed it: one a disk that held none of it alone holds was made there
// since, a user's, and stays where it is (specs.md §21.2; the maintainer's remedy, 2026-12-04); so is one a holder
// that made the rename alone holds, made names those (madeOn), but a copy folders says is the folder's ("own-since",
// filesBelow); with folders nil, none; and so is a file put there since (putSince), on every disk that holds it.
func (p *pass) heldBelow(ctx context.Context, v *catalog.ViewOp, made map[string]bool, folders func(c *catalog.CopyRow, path string) bool) (bool, error) {
	reader := catalog.NewFileReader(p.db)
	for {
		page, err := catalog.FilesBelow(ctx, reader, v.Path)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			return false, nil
		}
		for i := range page {
			f := &page[i]
			if !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
				return v.HeldOn(c.Disk) && (!made[c.Disk] || folders != nil && folders(&c, f.Path))
			}) {
				continue
			}
			since, err := p.putSince(ctx, v, f)
			if err != nil {
				return false, err
			}
			if !since {
				return true, nil
			}
		}
	}
}

// putSince says that a file below the old name of a folder's rename of the view was put there since: a look finds a copy
// of it there, by its inode, in a folder a user, or the view for one, made at that name since (madeOn), on a disk that
// made the rename or on one that held none of the folder. It stays there with its other copies, those below a folder Atoll made itself at that name for them included,
// and holds nothing of the rename (specs.md §21.2; conformance/models/README.md, flaw 121, the maintainer's remedy of
// 2026-12-19, "put there since": before, that folder of Atoll's read as the one renamed, which its disk had missed: the
// file followed the rename to the folder's new name on every disk, or, its own folder made through the view, held the
// rename for good, every later operation of the view at those names with it).
func (p *pass) putSince(ctx context.Context, v *catalog.ViewOp, f *catalog.FileRow) (bool, error) {
	for i := range f.Copies {
		c := &f.Copies[i]
		if !p.made[v.ID][c.Disk] || c.Place(f) != f.Path || !c.FileKey.Valid {
			continue
		}
		st, found, _, err := p.statLooked(ctx, c.Disk, f.Path)
		if err != nil {
			return false, err
		}
		if found && st.Kind == fsx.KindFile && strconv.FormatUint(st.Ino, 10) == c.FileKey.String {
			return true, nil
		}
	}
	return false, nil
}

// remade gives the folders' renames of the view, not taken in, from a name a folder was made at again since, by a user or
// by the view for one (madeOn): the only ones a file can be put there since of.
func (p *pass) remade(from string) []*catalog.ViewOp {
	var list []*catalog.ViewOp
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Folder && v.Kind == catalog.ViewRename && v.Path == from && slices.Contains(slices.Collect(maps.Values(p.made[v.ID])), true) {
			list = append(list, v)
		}
	}
	return list
}

// putSinceMove says that a file below the name a folder was found renamed from was put there since the view renamed that
// folder (putSince): it stays there.
func (p *pass) putSinceMove(ctx context.Context, move watch.FolderMove, f *catalog.FileRow) (bool, error) {
	for _, v := range p.remade(move.From) {
		if since, err := p.putSince(ctx, v, f); err != nil || since {
			return since, err
		}
	}
	return false, nil
}

// ownSince gives the disks where the folder at the name a folder was found renamed from is one Atoll made itself, with a
// copy of a file put there since in it (putSince): a job would carry that copy away. What the folder renamed left there
// follows copy by copy.
func (p *pass) ownSince(ctx context.Context, move watch.FolderMove) (map[string]bool, error) {
	own := map[string]bool{}
	for _, v := range p.remade(move.From) {
		reader := catalog.NewFileReader(p.db)
		for {
			page, err := catalog.FilesBelow(ctx, reader, v.Path)
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			if len(page) == 0 {
				break
			}
			for i := range page {
				since, err := p.putSince(ctx, v, &page[i])
				if err != nil {
					return nil, err
				}
				for j := range page[i].Copies {
					disk := page[i].Copies[j].Disk
					if made, again := p.made[v.ID][disk]; since && again && !made {
						own[disk] = true
					}
				}
			}
		}
	}
	return own, nil
}

// viewHolders gives the disks that may follow a folder found renamed, as the view's renames of that folder from that
// name to that one journaled them, those no pass has taken in: the disks that held it then, but those that made it
// and hold a folder at the old name again, a user's (madeOn; the maintainer's remedy of 2026-12-05, "holder-keys").
// journaled is false when none did, as for a folder a user renamed directly on a disk, or a rename from before
// migration 0028: every disk may then (specs.md §21.2; the maintainer's remedy, 2026-12-04).
func (p *pass) viewHolders(move watch.FolderMove) (holders []string, journaled bool) {
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind != catalog.ViewRename || !v.Folder || v.Path != move.From || v.Path2 != move.To {
			continue
		}
		if v.Holders == nil {
			return nil, false
		}
		journaled = true
		for _, disk := range v.Holders {
			if !p.made[v.ID][disk] {
				holders = append(holders, disk)
			}
		}
	}
	return holders, journaled
}

// heldOnly leaves out of a list the disks that may not follow a folder found renamed (viewHolders).
func (p *pass) heldOnly(move watch.FolderMove, disks []string) []string {
	holders, journaled := p.viewHolders(move)
	if !journaled {
		return disks
	}
	return slices.DeleteFunc(disks, func(id string) bool { return !slices.Contains(holders, id) })
}

// takenOut says whether a disk is never read again: failed, or no longer in the pool.
func (p *pass) takenOut(disk string) bool {
	return p.failed(disk) || !p.configured(disk)
}

// startTakenOut starts the clock of each copy that the view's operations of files done on a disk never read again,
// which no pass took in, did something to (carriedOut), as a walk of that disk would have found it gone from its name:
// the file is then decided as one with a copy moved or gone, once that clock is due, and the pass carries the operation
// out on the other disks (the maintainer's remedy of 2026-12-11, "carried out on the other disks"). A dry run writes
// nothing, and decides those files all the same (carried). A copy found at the operation's names by the file at that
// path: one behind, of another file, follows its own file.
func (p *pass) startTakenOut(ctx context.Context) error {
	clocks := map[string][]catalog.CopyClock{}
	seen := map[string]bool{}
	clocked := map[string]bool{}
	// carry starts the clock of a disk's copy of a file as what the view did to it reads (carriedOut), once.
	carry := func(disk string, f *catalog.FileRow, at int) {
		c := &f.Copies[at]
		key := disk + "\x00" + strconv.FormatInt(f.ID, 10)
		if clocked[key] || c.GoneNS.Valid {
			return
		}
		kind := string(solver.VerdictMoved)
		if s := p.carriedOut(f, c); s != nil {
			kind = string(s.Verdict)
		} else if !p.goesOnward(f, c) {
			return
		}
		clocked[key] = true
		if p.carried == nil {
			p.carried = map[int64]bool{}
		}
		p.carried[f.ID] = true
		clocks[disk] = append(clocks[disk], catalog.CopyClock{FileID: f.ID, Kind: kind})
	}
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.State != catalog.OpDone || v.Folder ||
			v.Kind != catalog.ViewRename && v.Kind != catalog.ViewReplace && v.Kind != catalog.ViewUnlink {
			continue
		}
		// The places such an operation emptied or filled on a disk never read again: its own disk's, and for a
		// replacement across two disks, the new name on the disk whose trash took the copy it replaced (flaw 79).
		type at struct{ disk, path string }
		var places []at
		if p.takenOut(v.Disk) {
			places = append(places, at{v.Disk, v.Path}, at{v.Disk, v.Path2})
		}
		if v.Kind == catalog.ViewReplace && v.OpDisk != "" && v.OpDisk != v.Disk && p.takenOut(v.OpDisk) {
			places = append(places, at{v.OpDisk, v.Path2})
		}
		for _, disk := range slices.Sorted(maps.Keys(p.replacedLost[v.ID])) {
			places = append(places, at{disk, v.Path2})
		}
		for _, pl := range places {
			// And where the catalog still holds it below a folder the view renamed on that disk before (flaw 160).
			for _, path := range slices.Compact([]string{pl.path, p.beforeFolders(i, pl.disk, pl.path)}) {
				if path == "" || seen[pl.disk+"\x00"+path] {
					continue
				}
				seen[pl.disk+"\x00"+path] = true
				at, err := catalog.CopiesPlacedAt(ctx, p.db, pl.disk, path)
				if err != nil {
					return fmt.Errorf("catalog: %w", err)
				}
				for _, k := range at {
					f, err := catalog.FileByID(ctx, p.db, k.FileID)
					if err != nil {
						return fmt.Errorf("catalog: %w", err)
					}
					carry(pl.disk, f, slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == pl.disk }))
				}
			}
		}
	}
	if err := p.carryFolders(ctx, carry); err != nil {
		return err
	}
	if err := p.lostBelow(ctx, func(disk string, f *catalog.FileRow) {
		key := disk + "\x00" + strconv.FormatInt(f.ID, 10)
		if clocked[key] {
			return
		}
		clocked[key] = true
		if p.carried == nil {
			p.carried = map[int64]bool{}
		}
		p.carried[f.ID] = true
		clocks[disk] = append(clocks[disk], catalog.CopyClock{FileID: f.ID, Kind: string(solver.VerdictMoved)})
	}); err != nil {
		return err
	}
	if !p.apply {
		return nil
	}
	if err := p.dropDeletedTakenOut(ctx); err != nil {
		return err
	}
	for _, disk := range slices.Sorted(maps.Keys(clocks)) {
		if err := catalog.StartClocks(ctx, p.db, disk, p.now, clocks[disk]); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
	}
	return nil
}

func (p *pass) lostBelow(ctx context.Context, carried func(string, *catalog.FileRow)) error {
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if !v.Folder || v.Kind != catalog.ViewRename || v.State != catalog.OpDone || p.takenOut(v.Disk) ||
			v.Holders != nil && !slices.ContainsFunc(v.Holders, func(d string) bool { return !p.configured(d) }) {
			continue
		}
		reader := catalog.NewFileReader(p.db)
		for {
			page, err := catalog.FilesBelow(ctx, reader, v.Path)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if len(page) == 0 {
				break
			}
			for j := range page {
				f := &page[j]
				target := p.viewPathOf(f)
				for k := range f.Copies {
					c := &f.Copies[k]
					if target != f.Path && !p.configured(c.Disk) && v.HeldOn(c.Disk) && c.OldPath == nil && !c.GoneNS.Valid && p.viewMoved(f, c, target) {
						carried(c.Disk, f)
					}
				}
			}
		}
	}
	return nil
}

// beforeFolders gives a name an operation of the view, the i-th, found on a disk, as it was before the folders' renames
// of the view done before it on that disk that held them: where the catalog still holds a copy there that no pass
// moved along yet.
func (p *pass) beforeFolders(i int, disk, path string) string {
	for j := i - 1; j >= 0; j-- {
		v := &p.viewOps[j]
		if v.Folder && v.Kind == catalog.ViewRename && v.State == catalog.OpDone && v.HeldOn(disk) && strings.HasPrefix(path, v.Path2+"/") {
			path = v.Path + path[len(v.Path2):]
		}
	}
	return path
}

// dropDeletedTakenOut drops the copies of files deleted on a disk failed or taken out of the pool, whose trash jobs no
// pass can run, with those jobs; a file goes once no copy of it is left, and the name it held is free for the file a
// move put there (specs.md §15.4; the maintainer's remedy of 2026-12-12, "gone with its disk, deletions too", flaw 82
// of conformance/models/README.md: before, such a copy kept its file, and its name, for good, its job ending
// disk-unavailable at every pass). The copy stays on that disk as it is. What waited for that file to go, as a copy a
// walk of this pass left with no row at its name, or an operation of the view whose trash it held, the next pass, at
// once, takes in, as this pass's walks came first (the random test of the passes, seed 140088: before, a save through
// the view waited in one copy for the next whole pass).
func (p *pass) dropDeletedTakenOut(ctx context.Context) error {
	list, err := catalog.QueuedDeletions(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	for _, q := range list {
		if !p.takenOut(q.Disk) {
			continue
		}
		dropped, err := catalog.DropDeletedCopy(ctx, p.db, q.FileID, q.Disk)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if dropped {
			p.asksNext()
		}
	}
	return nil
}

// carryFolders reads, on a disk failed that held a folder the view renamed or removed, done, which no pass took in,
// what its walk would have found, as the view did it on every disk that held the folder: at the new name, the copies
// below it moved along (carriedOut), their clocks started, and the folder found renamed there, which the pass decides
// as one of the view's, the disk's entries following it and no other disk getting a job for it; or gone, its row
// with it, where that row records the folder the removal keyed there (specs.md §21.2; the maintainer's remedy of
// 2026-12-12, "carried out, folders too", flaw 81 of conformance/models/README.md: before, the disk's entries stayed
// at the old names, each pass queued it a folder's job and a rename that ended disk-unavailable, and the operation
// stayed open for good). A disk taken out of the pool settles as it did: its rows, which it keeps, count nowhere.
func (p *pass) carryFolders(ctx context.Context, carry func(string, *catalog.FileRow, int)) error {
	// What this pass already moved of the disks' entries, as the operations come in the order of their ids.
	moved := map[string]string{}
	keyAt := func(disk, name string) (string, error) {
		if key, ok := moved[disk+"\x00"+name]; ok {
			return key, nil
		}
		key, err := catalog.EntryKeyAt(ctx, p.db, disk, name)
		if err != nil {
			return "", fmt.Errorf("catalog: %w", err)
		}
		return key, nil
	}
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if !v.Folder || v.State != catalog.OpDone || v.Kind != catalog.ViewRename && v.Kind != catalog.ViewRmdir {
			continue
		}
		for j := range p.config.Disks {
			disk := p.config.Disks[j].ID
			if !p.failed(disk) || !v.HeldOn(disk) {
				continue
			}
			key, err := keyAt(disk, v.Path)
			if err != nil {
				return err
			}
			if key == "" || v.HolderKeys[disk] != "" && key != v.HolderKeys[disk] {
				continue
			}
			moved[disk+"\x00"+v.Path] = ""
			if v.Kind == catalog.ViewRmdir {
				if p.apply {
					if err := catalog.DropFolderEntry(ctx, p.db, disk, v.Path, key); err != nil {
						return fmt.Errorf("catalog: %w", err)
					}
				}
				continue
			}
			moved[disk+"\x00"+v.Path2] = key
			p.viewMoves[folderKey{disk, v.Path}] = v.Path2
			p.moves[disk] = append(p.moves[disk], watch.FolderMove{From: v.Path, To: v.Path2})
			reader := catalog.NewFileReader(p.db)
			for {
				page, err := catalog.FilesBelow(ctx, reader, v.Path)
				if err != nil {
					return fmt.Errorf("catalog: %w", err)
				}
				if len(page) == 0 {
					break
				}
				for k := range page {
					f := &page[k]
					if c := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool {
						return c.Disk == disk && strings.HasPrefix(c.Place(f), v.Path+"/")
					}); c >= 0 {
						carry(disk, f, c)
					}
				}
			}
		}
	}
	return nil
}

// carriedOut gives what the view's operations of files done on a disk never read again, failed or taken out of the
// pool, which no pass took in, did to a copy there, as a walk of that disk would have found it, in the order of their
// ids: moved, along the renames and replacements from its place, to the last new name, with its row's change time and
// links; or gone, sent to the trash by a deletion, or by a replacement onto its place, an overwriting move. None when
// they did nothing to it, or the disk is read: no look can tell it otherwise, and the pass carries those operations
// out on the other disks from the journal, the file going to its new name there as a disk behind follows a rename, or
// deleted, then takes them in (specs.md §21.2; the maintainer's remedy of 2026-12-11, "carried out on the other
// disks"). Before, they stayed open for good, the file at its old name on the other disks. A replacement across two
// disks, made on another disk and its copy replaced sent to this one's trash first, is read here too: that copy gone,
// an overwriting move, as this disk's walk would have read it: remedy (a) of flaw 79 of conformance/models/README.md,
// "the trash's disk too", the maintainer's remedy of 2026-12-12; before, it read unknown, and the file renamed waited
// for a name taken, for good. A copy that came to the name since, the file the replacement put there among them, is not
// the one that went (went): it stays.
func (p *pass) carriedOut(f *catalog.FileRow, c *catalog.CopyRow) *watch.CopySeen {
	if !p.takenOut(c.Disk) {
		return nil
	}
	place, moved := c.Place(f), false
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if r := p.replacements[v.ID]; r.onward && r.of != f.ID && v.Disk == c.Disk && v.Path == place {
			return nil
		}
		// A replacement whose version went with its disk replaced nothing (flaw 132, "the version before stays").
		if v.State != catalog.OpDone || p.replacements[v.ID].leaves(f.ID) {
			continue
		}
		if r := p.replacements[v.ID]; r.onward && r.of == f.ID && v.Disk == c.Disk && v.Path2 == place && c.FirstSeenNS >= v.AtNS &&
			(!c.FileKey.Valid || c.FileKey.String == v.FileKey) {
			return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictGone}
		}
		if v.Folder {
			// A folder's rename of the view, done on every disk that held the folder, this one among them, failed since,
			// carried the copy below it along (carryFolders; flaw 81, "carried out, folders too"). On a disk taken out of
			// the pool, which settles as it did, it moves nothing alone, but what the view did below it after, at its new
			// names, is carried out all the same (flaw 160, "in order").
			if v.Kind == catalog.ViewRename && v.HeldOn(c.Disk) && strings.HasPrefix(place, v.Path+"/") {
				place, moved = v.Path2+place[len(v.Path):], moved || p.failed(c.Disk)
			}
			continue
		}
		if v.Disk == c.Disk && v.Path2OrPath() == place && p.itsSaveCameAfter(v, f.ID) {
			continue
		}
		if v.Disk != c.Disk {
			key, lost := p.replacedLost[v.ID][c.Disk]
			if v.Kind == catalog.ViewReplace && v.Path2 == place &&
				(lost && !changedAfter(v, key, c.FileKey.String, c.CtimeNS, c.FirstSeenNS) && !p.cameAfter(v, place, c, key) || v.OpDisk == c.Disk && wentForFile(v, f, c) && !p.cameAfter(v, place, c, sentToTrash(v))) {
				return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictGone}
			}
			continue
		}
		switch {
		case v.Kind == catalog.ViewReplace && v.Path2 == place && wentForFile(v, f, c) && !p.cameAfter(v, place, c, sentToTrash(v)):
			return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictGone, Overwritten: p.replacements[v.ID].holds}
		case v.Kind == catalog.ViewUnlink && v.Path == place && wentForFile(v, f, c) && !p.cameAfter(v, place, c, sentToTrash(v)):
			return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictGone}
		case (v.Kind == catalog.ViewRename || v.Kind == catalog.ViewReplace) && v.Path == place && !p.cameAfter(v, place, c, v.FileKey) &&
			!p.movedAnother(v, f.ID, c.FileKey.String) && !changedAfter(v, v.FileKey, c.FileKey.String, c.CtimeNS, c.FirstSeenNS):
			place, moved = v.Path2, true
		}
	}
	// A chain of renames that brings the copy back to its place leaves it there, as that disk's walk would have found it
	// (the maintainer's remedy of 2026-12-12, "there and back", flaw 83 of conformance/models/README.md).
	if !moved || place == c.Place(f) {
		if p.sentOnItsWay(f, c) {
			return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictGone}
		}
		return nil
	}
	return &watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictMoved, Target: place, CtimeNS: c.CtimeNS.Int64, Nlink: c.Nlink.Int64,
		SameDate: true}
}

func (p *pass) itsSaveCameAfter(v *catalog.ViewOp, fileID int64) bool {
	return sentToTrash(v) != "" && slices.ContainsFunc(p.viewOps, func(w catalog.ViewOp) bool {
		return w.ID > v.ID && w.Disk == v.Disk && w.Path2 == v.Path2OrPath() && w.State == catalog.OpDone && !w.Folder &&
			(w.Kind == catalog.ViewRename || w.Kind == catalog.ViewReplace) && p.savedKeys[w.Disk+"\x00"+w.FileKey] == fileID
	})
}

func (p *pass) goesOnward(f *catalog.FileRow, c *catalog.CopyRow) bool {
	place := c.Place(f)
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if p.replacements[v.ID].onward && v.Disk == c.Disk && v.Path == place {
			return true
		}
		if v.Folder && v.Kind == catalog.ViewRename && v.State == catalog.OpDone && v.HeldOn(c.Disk) && strings.HasPrefix(place, v.Path+"/") {
			place = v.Path2 + place[len(v.Path):]
		}
	}
	return false
}

func (p *pass) sentOnItsWay(f *catalog.FileRow, c *catalog.CopyRow) bool {
	return c.FileKey.String != "" && slices.ContainsFunc(p.viewOps, func(v catalog.ViewOp) bool {
		return v.State == catalog.OpDone && (v.TrashDisk() == c.Disk && sentToTrash(&v) == c.FileKey.String || p.replacedLost[v.ID][c.Disk] == c.FileKey.String) &&
			!p.replacements[v.ID].leaves(f.ID) && p.ledTo(&v) == c.Place(f)
	})
}

func (p *pass) ledTo(v *catalog.ViewOp) string {
	trail := trailIn(p.viewOps, v.Path2OrPath(), "", v.ID, true)
	return trail[len(trail)-1]
}

func (p *pass) cameAfter(v *catalog.ViewOp, place string, c *catalog.CopyRow, acted string) bool {
	return broughtAfter(p.viewOps, v, c.Disk, place, c.FileKey.String, acted)
}

func changedAfter(v *catalog.ViewOp, acted, key string, ctime sql.NullInt64, firstSeen int64) bool {
	return key != acted && (ctime.Valid && ctime.Int64 > v.AtNS || firstSeen > v.AtNS)
}

func broughtAfter(ops []catalog.ViewOp, v *catalog.ViewOp, disk, place, key, acted string) bool {
	if key == "" || key == acted {
		return false
	}
	return slices.ContainsFunc(ops, func(w catalog.ViewOp) bool {
		return w.ID > v.ID && w.State == catalog.OpDone && !w.Folder && (w.Kind == catalog.ViewRename || w.Kind == catalog.ViewReplace) &&
			w.Disk == disk && w.Path2 == place && w.FileKey == key
	})
}

func (p *pass) movedAnother(v *catalog.ViewOp, fileID int64, key string) bool {
	if v.FileKey == "" || key == v.FileKey {
		return false
	}
	if id, ok := p.keyFiles[v.Disk+"\x00"+v.FileKey]; ok {
		return id != fileID
	}
	if key == "" {
		return false
	}
	if slices.ContainsFunc(p.viewOps, func(w catalog.ViewOp) bool {
		return w.ID > v.ID && w.State == catalog.OpDone && !w.Folder && w.Disk == v.Disk && w.FileKey == key && w.Path != v.Path2
	}) {
		return true
	}
	at := ""
	for i := range p.viewOps {
		w := &p.viewOps[i]
		if w.ID >= v.ID {
			break
		}
		if w.State != catalog.OpDone || w.Kind != catalog.ViewRename && w.Kind != catalog.ViewReplace {
			continue
		}
		if !w.Folder && w.Disk == v.Disk && w.FileKey == v.FileKey {
			at = w.Path2
		} else if to, ok := carriedBy(w, at, v.Disk); ok && w.Folder && at != "" {
			at = to
		}
	}
	return at == v.Path && p.savedKeys[v.Disk+"\x00"+v.FileKey] != fileID
}

// failed says whether a disk of the pool is failed: never read again, it holds nothing back.
func (p *pass) failed(disk string) bool {
	return slices.ContainsFunc(p.config.Disks, func(d config.Disk) bool { return d.ID == disk && d.State == config.DiskFailed })
}

// configured says whether a disk is one of the pool's.
func (p *pass) configured(disk string) bool {
	return slices.ContainsFunc(p.config.Disks, func(d config.Disk) bool { return d.ID == disk })
}

// missedOn says that a folder's rename through the view, the last operation of the view at its names and done on the
// disk its journal names, was missed by another disk that holds it: see missedViewOps. The last of its chain among
// open, at the chain's end: a later rename of the view that carried it on leaves it missed by a disk that holds the
// folder at its old name, and nothing at that end (flaw 44, the maintainer's remedy of 2026-12-05, "wait then
// follow").
func (p *pass) missedOn(ctx context.Context, open []catalog.ViewOp, v *catalog.ViewOp, holders []string) (bool, error) {
	chain := catalog.ViewChainOf(open, v)
	if v.FileKey == "" || !chain.Whole || chain.End == chain.From {
		return false, nil
	}
	st, there, looked, err := p.statLooked(ctx, v.Disk, chain.End)
	if err != nil || !looked || !there || st.Kind != fsx.KindDir || !isFolder(&st, v.FileKey, v.AtNS) {
		return false, err
	}
	for _, disk := range slices.Compact(slices.Sorted(slices.Values(holders))) {
		// A holder that holds at the old name a folder made there again missed nothing: that folder is a user's, made
		// since, which follows nothing of the rename (madeOn; observation 2 of 2026-12-05, "holder-keys" read on every
		// holder).
		if disk == v.Disk || p.made[v.ID][disk] {
			continue
		}
		old, found, looked, err := p.statLooked(ctx, disk, chain.From)
		if err != nil {
			return false, err
		}
		if !looked || !found || old.Kind != fsx.KindDir {
			continue
		}
		_, taken, _, err := p.statLooked(ctx, disk, chain.End)
		if err != nil {
			return false, err
		}
		if taken {
			continue
		}
		own, err := p.ownSince(ctx, watch.FolderMove{From: chain.From})
		if err != nil {
			return false, err
		}
		if own[disk] {
			continue
		}
		if records, err := p.recordsAny(ctx, disk, &old, append([]string{v.Path, chain.From}, chain.Names...)); err != nil || records {
			return records, err
		}
	}
	return false, nil
}

// recordsAny says whether a disk's entry at one of paths records a folder by its inode.
func (p *pass) recordsAny(ctx context.Context, disk string, folder *fsx.Stat, paths []string) (bool, error) {
	for _, path := range paths {
		_, records, err := p.entryRecords(ctx, disk, path, folder)
		if err != nil {
			return false, err
		}
		if records {
			return true, nil
		}
	}
	return false, nil
}

// sentToTrash gives the inode of the copy an operation of the view sent to the trash: a deletion's, and the one a
// replacement found at its new name, which its operation trash names (specs.md §21.2; conformance/models/README.md,
// flaw 18, the maintainer's remedy, 2026-11-24). Either is the user's deletion of that file, through the view.
func sentToTrash(v *catalog.ViewOp) string {
	switch {
	case v.OpID == 0:
		return ""
	case v.Kind == catalog.ViewUnlink:
		return v.FileKey
	case v.Kind == catalog.ViewReplace && v.OpKind == catalog.OpTrash:
		return v.OpFileKey
	}
	return ""
}

// viewPlannedOn gives the paths of the view's operations still under way on a disk: a move's on the disk it goes to and
// on the disk it leaves, and the name a replacement lands on, on the disk whose copy it sends to the trash, when that
// is another than its rename's (specs.md §21.2).
func (p *pass) viewPlannedOn(disk string) []string {
	var paths []string
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.State != catalog.OpPlanned || v.Kind == catalog.ViewPart {
			continue
		}
		switch {
		case v.Disk == disk, v.Kind == catalog.ViewMove && v.Disk2 == disk:
			paths = append(paths, v.Path)
			if v.Path2 != "" {
				paths = append(paths, v.Path2)
			}
		case v.TrashDisk() == disk:
			// A replacement's alone: of any other operation the trash's disk is its own, the case above.
			paths = append(paths, v.Path2)
		}
	}
	return paths
}

func (p *pass) viewNamedSince(ctx context.Context, disk string, before []catalog.Op) ([]string, error) {
	open, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	planned, err := catalog.PlannedOps(ctx, p.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	planned = slices.DeleteFunc(planned, func(op catalog.Op) bool {
		return slices.ContainsFunc(before, func(old catalog.Op) bool { return old.ID == op.ID })
	})
	paths := catalog.PlannedNamesOn(planned, disk)
	for i := range open {
		v := &open[i]
		if v.ID < p.viewNext || v.Folder {
			continue
		}
		switch v.Kind {
		case catalog.ViewCreate, catalog.ViewSymlink, catalog.ViewLink, catalog.ViewUnlink, catalog.ViewRename, catalog.ViewReplace, catalog.ViewMove:
			if v.Disk == disk || v.Disk2 == disk || v.TrashDisk() == disk {
				paths = append(paths, v.Path)
				if v.Path2 != "" {
					paths = append(paths, v.Path2)
				}
			}
		}
	}
	return paths, nil
}

// viewRenamedOn gives the renames of files the view made on a disk, its replacements' among them, done when the pass
// began and not taken in, in the order of their ids, each with the inode it renamed: a walk of that disk takes a copy
// gone from an old name for one the view moved when the new name holds that inode (watch.Look.ViewRenamed;
// conformance/models/README.md, flaw 78, the maintainer's remedy of 2026-12-12, "the source too").
func (p *pass) viewRenamedOn(disk string) []watch.ViewRename {
	var list []watch.ViewRename
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.State == catalog.OpDone && (v.Kind == catalog.ViewRename || v.Kind == catalog.ViewReplace) && !v.Folder &&
			v.Disk == disk && v.FileKey != "" {
			list = append(list, watch.ViewRename{ID: v.ID, From: v.Path, To: v.Path2, FileKey: v.FileKey})
		}
	}
	return list
}

// viewTrashedOn gives the copies of a disk the view sent to the trash, by the operations no pass has taken in, in the
// order of their ids (watch.Look.ViewTrashed; conformance/models/README.md, flaw 113, the maintainer's remedy of
// 2026-12-19, "trashed claims no name"): one still planned too, marked so, as a walk waits at its name, and for that
// copy wherever its row is, until it is told.
func (p *pass) viewTrashedOn(disk string) []watch.ViewTrash {
	var list []watch.ViewTrash
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if key := sentToTrash(v); key != "" && v.TrashDisk() == disk {
			list = append(list, watch.ViewTrash{ID: v.ID, Path: v.Path2OrPath(), FileKey: key, Planned: v.State == catalog.OpPlanned})
		}
	}
	// What it replaced on another disk than its replacement's, which the pass sent there for it (sendReplaced).
	for _, l := range p.replaced {
		if l.disk == disk {
			list = append(list, watch.ViewTrash{ID: l.by, Path: l.name, FileKey: l.key})
		}
	}
	return list
}

// viewTrail gives the places a path takes through the operations of the view no pass has taken in, later than after,
// in their order: on a disk, those made there, a file's rename or replacement on the disk it names, a folder's rename on
// the disks it journaled as holders; with no disk, every one. The path comes first, then each place a rename takes it
// to (conformance/models/README.md, flaws 36 and 37, the maintainer's remedy, 2026-12-04, "follow"; Trail in
// ViewNames.tla).
func (p *pass) viewTrail(path, disk string, after int64) []string {
	return p.trailOf(path, disk, after, false)
}

// trailOf gives a path's trail (viewTrail), through the renames done when the pass began alone when done says so.
func (p *pass) trailOf(path, disk string, after int64, done bool) []string {
	return trailIn(p.viewOps, path, disk, after, done)
}

// trailIn gives a path's trail (viewTrail) through some operations of the view, in the order of their ids.
func trailIn(open []catalog.ViewOp, path, disk string, after int64, done bool) []string {
	trail := []string{path}
	for i := range open {
		v := &open[i]
		if v.ID <= after || done && v.State != catalog.OpDone {
			continue
		}
		if to, ok := carriedBy(v, path, disk); ok {
			path = to
			trail = append(trail, path)
		}
	}
	return trail
}

// carriedBy gives the place an operation of the view takes a path to on a disk, on any with no disk: a file's rename or
// replacement on the disk it names, a folder's rename on the disks it journaled as holders; no other operation takes it
// anywhere.
func carriedBy(v *catalog.ViewOp, path, disk string) (string, bool) {
	switch {
	case !v.Folder && (v.Kind == catalog.ViewRename || v.Kind == catalog.ViewReplace) && (disk == "" || v.Disk == disk) && path == v.Path:
		return v.Path2, true
	case v.Folder && v.Kind == catalog.ViewRename && (disk == "" || v.HeldOn(disk)) && strings.HasPrefix(path, v.Path+"/"):
		return v.Path2 + path[len(v.Path):], true
	}
	return "", false
}

// carriedFrom gives the place an operation of the view took a path from, on any disk, as carriedBy says where it takes one.
func carriedFrom(v *catalog.ViewOp, path string) (string, bool) {
	switch {
	case !v.Folder && (v.Kind == catalog.ViewRename || v.Kind == catalog.ViewReplace) && path == v.Path2:
		return v.Path, true
	case v.Folder && v.Kind == catalog.ViewRename && strings.HasPrefix(path, v.Path2+"/"):
		return v.Path + path[len(v.Path2):], true
	}
	return "", false
}

// viewedAt gives the files the renames of the view no pass has taken in bring to a name, a copy of theirs found moved
// short of it, but those a page holds already. They are decided with what moved to that name, as the view's name is one
// they want: the pass would otherwise give it to the others on their page, and they would wait for it for good where no
// other copy of theirs comes there (solver.Decide's rivals and waitForDeletions; flaws 98 and 141 of
// conformance/models/README.md).
func (p *pass) viewedAt(ctx context.Context, name string, page map[string]*catalog.FileRow) ([]int64, error) {
	names := []string{name}
	for i := range slices.Backward(p.viewOps) {
		for _, at := range names {
			if from, ok := carriedFrom(&p.viewOps[i], at); ok && !slices.Contains(names, from) {
				names = append(names, from)
			}
		}
	}
	var out []int64
	for _, from := range names[1:] {
		if page[from] != nil {
			continue
		}
		f, err := catalog.FileAt(ctx, p.db, from)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f != nil && slices.Contains(targetsOf(p, f), name) {
			out = append(out, f.ID)
		}
	}
	return out, nil
}

// viewMoved says that a copy found moved went where the renames of the view no pass has taken in put it on its disk,
// from its row's place or from its file's path, or to a name they passed on the way there along a chain, none of them
// back to a name passed, every one done when the pass began, as on a disk that missed a later rename of the chain: the
// view's doing, not a user's, and its file goes where the view presents it, the copy following behind it (specs.md
// §15.12; conformance/models/README.md, flaws 36 and 37, the maintainer's remedy, 2026-12-04, "follow", and flaw 51,
// his remedy of 2026-12-06, "passed-behind"; Follows in ViewNames.tla). Flaw 23's rename then takes that disk's folder
// on to the chain's end (backRenamesOn). A name passed before a rename back is no chain's: what a disk that missed that
// rename back holds there is flaw 23's as before. Nor is a name passed by a rename still planned when the pass began,
// which may never be made: a copy there reads as a user's move, as before, and its file goes where it is (TLC,
// 2026-12-06, FlawViewFileTakenInEarly, the safest reading, to confirm: before, the file went where the view presented
// it while that rename was planned, which no disk held, and the view's renames were never taken in). A move no rename
// of the view made is a user's, as before.
func (p *pass) viewMoved(f *catalog.FileRow, c *catalog.CopyRow, target string) bool {
	return slices.ContainsFunc([]string{c.Place(f), f.Path}, func(from string) bool {
		trail := p.viewTrail(from, c.Disk, 0)
		return len(trail) > 1 && (trail[len(trail)-1] == target ||
			passedOnAChain(trail, target) && slices.Equal(p.trailOf(from, c.Disk, 0, true), trail))
	})
}

// passedOnAChain says that a trail of the view's renames passed a name on its way, every name it passed but once: a
// chain, which no rename takes back to a name it passed (specs.md §15.12).
func passedOnAChain(trail []string, name string) bool {
	return slices.Contains(trail[1:], name) && len(slices.Compact(slices.Sorted(slices.Values(trail)))) == len(trail)
}

// pastMove is a folder's rename of the view done, whose chain is whole, that a folder found renamed went past
// (readPast).
type pastMove struct {
	op    *catalog.ViewOp
	chain catalog.ViewChain
}

// readPast finds the folders found renamed on a disk past where a folder's rename of the view left them: from the
// rename's old name, or from the end of its chain, to a name the chain did not pass, where the disk holds the folder
// the rename's journal keyed for that disk by its inode. The view renamed it to that end, or on with its chain, and a
// user then renamed it directly from there: a rename of the folder the view presents, which every disk that made the
// view's follows, from where the view left it there (pastCopy, pastJobs, pastRenames). Only a rename the pass read
// when it began, done then (specs.md §15.12, §21.2; conformance/models/README.md, observation 1 of 2026-12-05, the
// maintainer's remedy that day, "follow t1's direct rename"; PastView in ViewNames.tla). Before, each file below it
// split in two, the copy the view moved at the end of its chain, the other at the user's name, and the other disks
// never followed. A folder at a name the chain passed is a disk's that missed a later rename of the chain, which it
// follows (backRenamesOn), no user's rename: before, the other disks went back there as it went on to the end, each
// pass again (TLC, liveness, FlawViewFolderBackThenOnLive, 2026-12-05).
func (p *pass) readPast(ctx context.Context) error {
	p.past, p.pastRuns = map[folderKey]pastMove{}, map[string][]catalog.FolderJob{}
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		for _, move := range p.moves[id] {
			for j := range p.viewOps {
				v := &p.viewOps[j]
				if v.Kind != catalog.ViewRename || !v.Folder || v.State != catalog.OpDone || v.HolderKeys[id] == "" {
					continue
				}
				chain := catalog.ViewChainOf(p.viewOps, v)
				if !chain.Whole || slices.Contains(chain.Names, move.To) || move.From != v.Path && move.From != chain.End {
					continue
				}
				st, there, looked, err := p.statLooked(ctx, id, move.To)
				if err != nil {
					return err
				}
				if looked && there && st.Kind == fsx.KindDir && isFolder(&st, v.HolderKeys[id], v.AtNS) {
					p.past[folderKey{id, move.From}] = pastMove{op: v, chain: chain}
					break
				}
			}
		}
	}
	return nil
}

// pastCopy says that a copy found moved went with its folder past where a folder's rename of the view left it on its
// disk (readPast): the place the view's renames put it at, below the end of that rename's chain, at the same place
// below the folder's new name. Its file goes there, ahead of where the view presents it (solver.PropCopy.PastView;
// PastCopy in ViewNames.tla).
func (p *pass) pastCopy(f *catalog.FileRow, c *catalog.CopyRow, target string) bool {
	place := c.Place(f)
	trail := p.viewTrail(place, c.Disk, 0)
	at := trail[len(trail)-1]
	return slices.ContainsFunc(p.moves[c.Disk], func(move watch.FolderMove) bool {
		pm, ok := p.past[folderKey{c.Disk, move.From}]
		return ok && strings.HasPrefix(place, move.From+"/") && strings.HasPrefix(at, pm.chain.End+"/") &&
			target == move.To+at[len(pm.chain.End):]
	})
}

// pastJobs gives the renames that follow a folder found renamed on a disk past where a folder's rename of the view
// left it (readPast): on each other disk that made that rename, its holders but those that hold a folder at the old
// name again, a user's (madeOn), and whose entry holds the folder at the move's old name or at the chain's end, a
// rename from that end to the folder's new name, which pastRenames makes; none on a disk failed, never read again
// (PastJobs in ViewNames.tla).
func (p *pass) pastJobs(ctx context.Context, disk string, move watch.FolderMove) ([]catalog.FolderJob, error) {
	pm, ok := p.past[folderKey{disk, move.From}]
	if !ok {
		return nil, nil
	}
	var jobs []catalog.FolderJob
	for _, other := range pm.op.Holders {
		if other == disk || p.made[pm.op.ID][other] || p.failed(other) || !p.configured(other) {
			continue
		}
		held := false
		for _, name := range []string{move.From, pm.chain.End} {
			key, err := catalog.EntryKeyAt(ctx, p.db, other, name)
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			held = held || key != ""
		}
		if held {
			jobs = append(jobs, catalog.FolderJob{Src: disk, Dst: other, From: pm.chain.End, To: move.To, Past: true, Key: pm.op.HolderKeys[other], At: pm.op.AtNS})
		}
	}
	return jobs, nil
}

// pastRenames makes on a disk the renames that follow a folder renamed directly on another disk past where a folder's
// rename of the view left it (pastJobs), as folders' jobs it runs at once (runFolderJob), after the jobs of that disk
// and flaw 23's renames, never queued, as flaw 23's: a job could outlive the rename of the view it carries on. Each
// only on the folder the view's rename keyed for that disk, at the end of its chain (folderReady); that rename and the renames of
// its chain do not hold it, and any other operation of the view at, below or above its names does (ViewHold.Past).
// One not made leaves the copies behind to follow one by one, as any folder's job that goes (specs.md §15.12, §21.2;
// conformance/models/README.md, observation 1 of 2026-12-05, the maintainer's remedy that day, "follow t1's direct
// rename"; PastRename in ViewNames.tla).
func (p *pass) pastRenames(ctx context.Context, d *config.Disk, handle *ops.Disk) error {
	jobs := p.pastRuns[d.ID]
	delete(p.pastRuns, d.ID)
	for i := range jobs {
		if !p.session.Writable(d.ID) {
			return nil
		}
		if err := p.runFolderJob(ctx, d, handle, &jobs[i]); err != nil {
			return err
		}
	}
	return nil
}

// viewPath gives where the view presents a file: its path followed through every rename of the view no pass has taken
// in, on any disk.
func (p *pass) viewPath(path string) string {
	trail := p.viewTrail(path, "", 0)
	return trail[len(trail)-1]
}

// viewPathOf gives where the view presents a file (viewPath), but through no rename or replacement of a file that moved
// an inode the row of another file holds on its disk: that operation moved that other file, from a name this file came
// to since, by later operations of the view, and it takes this one nowhere (as for flaw 159, the maintainer's remedy of
// 2026-12-22, "by the inode"; the random test of the passes, seed 144564). Before, a file renamed through the view
// away from a name, then another renamed onto it, with their disk failed before the pass took the second in, was
// presented where the first went, and its rename waited for a name taken, for good. Nor through a replacement whose
// version went with its disk, which replaced nothing, as carriedOut reads it (flaw 132): before, a file renamed through
// the view, then renamed onto another, on a disk lost since, waited for the other's name, which nothing would free, for
// good (seed 202158).
func (p *pass) viewPathOf(f *catalog.FileRow) string {
	path, _ := p.viewPathBy(f)
	return path
}

func (p *pass) viewPathBy(f *catalog.FileRow) (path string, byFolder bool) {
	path = f.Path
	for i := p.cameBy(f); i < len(p.viewOps); i++ {
		v := &p.viewOps[i]
		if v.Kind == catalog.ViewReplace && (p.replacements[v.ID].lost || p.away[v.ID].lost || v.Presented.Valid && v.Presented.Int64 == f.ID) {
			continue
		}
		if !v.Folder && p.movesAnother(v, f.ID) {
			continue
		}
		if to, ok := carriedBy(v, path, ""); ok {
			path, byFolder = to, byFolder || v.Folder
		}
	}
	return path, byFolder
}

func (p *pass) movesAnother(v *catalog.ViewOp, fileID int64) bool {
	if v.FileKey == "" {
		return false
	}
	id, known := p.keyFiles[v.Disk+"\x00"+v.FileKey]
	if !known {
		id = p.savedKeys[v.Disk+"\x00"+v.FileKey]
	}
	return id != fileID && (known || id != 0)
}

const noFile = -1

func savedKeysOf(ctx context.Context, db *sql.DB, open []catalog.ViewOp, known map[string]int64, takenOut func(disk string) bool) (map[string]int64, error) {
	saved := map[string]int64{}
	for i := range open {
		v := &open[i]
		k := v.Disk + "\x00" + v.FileKey
		if _, ok := known[k]; ok || v.Folder || v.FileKey == "" || v.State != catalog.OpDone || v.Kind != catalog.ViewRename && v.Kind != catalog.ViewReplace {
			continue
		}
		if _, ok := saved[k]; ok {
			continue
		}
		saved[k] = 0
		if takenOut(v.Disk) {
			before, err := catalog.SavedFor(ctx, db, v)
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			saved[k] = before
		}
		if saved[k] != 0 || !v.Presented.Valid {
			continue
		}
		film, at := false, v.Path
		for j := i; j >= 0 && !film; j-- {
			from, ok := carriedFrom(&open[j], at)
			if j < i && !ok {
				continue
			}
			if j < i {
				at = from
				film = !open[j].Folder
			}
			f, err := catalog.FileAt(ctx, db, at)
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			placed, err := catalog.CopiesPlacedAt(ctx, db, v.Disk, at)
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			film = film || f != nil || len(placed) > 0
		}
		if !film {
			if saved[k] = presentedSince(open, v); saved[k] == 0 {
				made, err := catalog.CreatedThroughView(ctx, db, v)
				if err != nil {
					return nil, fmt.Errorf("catalog: %w", err)
				}
				if made {
					saved[k] = v.Presented.Int64
				}
			}
			if saved[k] == 0 && v.Kind == catalog.ViewReplace {
				saved[k] = noFile
			}
		}
	}
	return saved, nil
}

func presentedSince(open []catalog.ViewOp, v *catalog.ViewOp) int64 {
	place := v.Path2
	for i := range open {
		w := &open[i]
		if w.ID <= v.ID || w.State != catalog.OpDone {
			continue
		}
		if w.Kind == catalog.ViewReplace && w.Path2 == place {
			return w.Presented.Int64
		}
		if to, ok := carriedBy(w, place, ""); ok {
			place = to
		}
	}
	return 0
}

func (p *pass) takenAwayByTheView(f *catalog.FileRow) bool {
	return p.viewPathOf(f) != f.Path && slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		if c.OldPath != nil || p.takenOut(c.Disk) || p.verdictOf(f, &c).Verdict != solver.VerdictUnknown {
			return false
		}
		trail := p.viewTrail(f.Path, c.Disk, 0)
		return trail[len(trail)-1] != f.Path
	})
}

func (p *pass) cameBy(f *catalog.FileRow) int {
	for i := len(p.viewOps) - 1; i >= 0; i-- {
		v := &p.viewOps[i]
		if to, ok := carriedBy(v, v.Path, ""); ok && (to == f.Path || v.Path == f.Path) && !p.replacements[v.ID].lost && p.keyFiles[v.Disk+"\x00"+v.FileKey] == f.ID {
			return i
		}
	}
	return 0
}

// keyFilesOf gives the file whose row holds the inode each rename or replacement of a file the view journaled moved,
// by its disk and that inode, 0 where rows of more than one file hold it (viewPathOf).
func keyFilesOf(ctx context.Context, db *sql.DB, open []catalog.ViewOp, madeSince map[string]int64) (map[string]int64, error) {
	files := map[string]int64{}
	for i := range open {
		v := &open[i]
		if v.Folder || v.FileKey == "" || v.Kind != catalog.ViewRename && v.Kind != catalog.ViewReplace {
			continue
		}
		k := v.Disk + "\x00" + v.FileKey
		if _, ok := files[k]; ok {
			continue
		}
		known, err := catalog.KnownCopiesByKey(ctx, db, v.Disk, []string{v.FileKey})
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		for j := range known {
			reused, err := inodeReused(ctx, db, madeSince, v.Disk, v.FileKey, known[j].FileID)
			if err != nil {
				return nil, err
			}
			if reused {
				continue
			}
			if id, ok := files[k]; !ok {
				files[k] = known[j].FileID
			} else if id != known[j].FileID {
				files[k] = 0
			}
		}
		if _, ok := files[k]; ok {
			continue
		}
		id, err := madeAgainAs(ctx, db, open, v)
		if err != nil {
			return nil, err
		}
		if id != 0 {
			files[k] = id
		}
	}
	return files, nil
}

func madeAgainAs(ctx context.Context, db *sql.DB, open []catalog.ViewOp, first *catalog.ViewOp) (int64, error) {
	var trail []*catalog.ViewOp
	for i := range open {
		if v := &open[i]; !v.Folder && v.State == catalog.OpDone && v.Disk == first.Disk && v.FileKey == first.FileKey &&
			(v.Kind == catalog.ViewRename || v.Kind == catalog.ViewReplace) {
			trail = append(trail, v)
		}
	}
	for i := 0; i+1 < len(trail); i++ {
		id, err := catalog.CopyMadeAgainAt(ctx, db, first.Disk, trail[i].Path2, trail[len(trail)-1].Path2, trail[i].AtNS, trail[i+1].AtNS)
		if err != nil {
			return 0, fmt.Errorf("catalog: %w", err)
		}
		if id != 0 {
			return id, nil
		}
	}
	return 0, nil
}

func (p *pass) movedThere(v *catalog.ViewOp, f *catalog.FileRow, c *catalog.CopyRow) bool {
	return v.Kind == catalog.ViewReplace && v.Presented.Valid && c.OldPath == nil && p.presentedWhen(f.Path, v.ID) != v.Path2 && !p.replacedFile(v, f.ID, f.Path)
}

func inodeReused(ctx context.Context, db *sql.DB, madeSince map[string]int64, disk, key string, fileID int64) (bool, error) {
	made, ok := madeSince[disk+"\x00"+key]
	if !ok {
		return false, nil
	}
	seen, err := catalog.CopySeenSince(ctx, db, fileID, disk)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return seen < made, nil
}

// throughViewOf gives what the view sent to the trash, by the operations no pass has taken in: the copies by disk and
// inode, and the names by disk, those of the operations done (specs.md §21.2), each with when the view journaled it, the
// last time. Each on the disk of its trash: another
// than the operation's for a replacement whose disk held no copy at the new name (the maintainer's decision 8 of
// 2026-12-09).
func throughViewOf(open []catalog.ViewOp) (byKey, byName map[string]int64) {
	byKey, byName = map[string]int64{}, map[string]int64{}
	last := func(m map[string]int64, k string, at int64) {
		if before, ok := m[k]; !ok || before < at {
			m[k] = at
		}
	}
	for i := range open {
		v := &open[i]
		key := sentToTrash(v)
		if key == "" {
			continue
		}
		last(byKey, v.TrashDisk()+"\x00"+key, v.AtNS)
		// The name, once the operation is done and so what it found there in the trash; while it is planned, a walk
		// waits at that name on that disk (viewPlannedOn).
		if v.State == catalog.OpDone {
			last(byName, v.TrashDisk()+"\x00"+v.Path2OrPath(), v.AtNS)
		}
	}
	return byKey, byName
}

// throughViewOpsOf gives the same as throughViewOf, each with the id of the first operation that sent it, in the order
// of the view's journal (flaw 160, "in order").
func throughViewOpsOf(open []catalog.ViewOp) (byKey, byName map[string]int64) {
	byKey, byName = map[string]int64{}, map[string]int64{}
	for i := range open {
		v := &open[i]
		key := sentToTrash(v)
		if key == "" {
			continue
		}
		firstOp(byKey, v.TrashDisk()+"\x00"+key, v.ID)
		if v.State == catalog.OpDone {
			firstOp(byName, v.TrashDisk()+"\x00"+v.Path2OrPath(), v.ID)
		}
	}
	return byKey, byName
}

// firstOp records an operation's id at a key, unless one before it is there; 0, no operation, records nothing.
func firstOp(m map[string]int64, k string, id int64) {
	if before, ok := m[k]; id > 0 && (!ok || id < before) {
		m[k] = id
	}
}

// viewGoneOp gives the id of the first operation of the view that sent a copy to the trash (wentThroughView), 0 for
// none.
func (p *pass) viewGoneOp(disk, fileKey, place string) int64 {
	ids := []int64{p.trashedAtOp[disk+"\x00"+place]}
	if fileKey != "" {
		ids = append(ids, p.throughViewOp[disk+"\x00"+fileKey])
	}
	var out int64
	for _, id := range ids {
		if id > 0 && (out == 0 || id < out) {
			out = id
		}
	}
	return out
}

func (p *pass) wentWhereShown(op int64, f *catalog.FileRow) bool {
	return slices.ContainsFunc(p.viewOps, func(v catalog.ViewOp) bool {
		return v.ID == op && v.Kind == catalog.ViewReplace && v.Path2 == p.presentedWhen(f.Path, v.ID) && v.Path2 != f.Path && p.replacedFile(&v, f.ID, f.Path)
	})
}

func (p *pass) wentThere(op int64, viewPath string) bool {
	place, found := "", false
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.ID == op {
			place, found = v.Path2OrPath(), true
		} else if to, ok := carriedBy(v, place, ""); found && ok && v.Folder && v.State == catalog.OpDone {
			place = to
		}
	}
	return found && place == viewPath
}

// wentThroughView says whether a copy went through the view to the trash: its inode is the one an operation of the
// view no pass has taken in sent there, or its place is the name where such an operation, done, sent a copy there, on
// its disk, whatever inode its row holds. A file a program saved at that name directly on the disk, which no pass
// recorded, is another inode than its row's, and the view sent that one: before, its copy read as removed directly,
// made again under deletes.direct = "restore", and the view's operation was never taken in, the view presenting
// another tree than the disks held for good (conformance/models/README.md, flaw 75, the maintainer's remedy of
// 2026-12-11, "the name too").
func (p *pass) wentThroughView(f *catalog.FileRow, c *catalog.CopyRow) bool {
	_, went := p.viewGone(c.Disk, p.keyOfCopy(f, c), c.Place(f))
	return went && !p.sentAnother(f, c)
}

func (p *pass) keyOfCopy(f *catalog.FileRow, c *catalog.CopyRow) string {
	if c.FileKey.Valid || c.State == string(solver.CopyPending) {
		return c.FileKey.String
	}
	key, place := "", c.Place(f)
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.AtNS > c.FirstSeenNS && key != "" {
			break
		}
		if v.State != catalog.OpDone || v.Disk != c.Disk || v.Folder {
			continue
		}
		moves := v.Kind == catalog.ViewRename || v.Kind == catalog.ViewReplace
		switch {
		case moves && v.Path2 == place:
			key = v.FileKey
		case (moves || v.Kind == catalog.ViewUnlink) && v.Path == place:
			key = ""
		}
	}
	return key
}

func (p *pass) sentAnother(f *catalog.FileRow, c *catalog.CopyRow) bool {
	inode := p.keyOfCopy(f, c)
	key, name := c.Disk+"\x00"+inode, c.Disk+"\x00"+c.Place(f)
	if p.wentVersion[key] || p.wentVersion[name] {
		return false
	}
	made, reused := p.madeSince[key]
	reused = reused && made > c.FirstSeenNS
	another := false
	for _, v := range standingOps(p.viewOps, p.replacements) {
		sent := sentToTrash(&v)
		if sent == "" || v.TrashDisk() != c.Disk {
			continue
		}
		keyed := sent == inode
		named := v.State == catalog.OpDone && v.Path2OrPath() == c.Place(f)
		if keyed && !reused && !p.movedThere(&v, f, c) || named && (c.OldPath != nil || p.presentedWhen(f.Path, v.ID) == f.Path) {
			return false
		}
		another = another || keyed || named
	}
	return another
}

// viewGone gives when the view journaled the deletion of a copy that went through it (wentThroughView), and whether it
// did.
func (p *pass) viewGone(disk, fileKey, place string) (int64, bool) {
	byKey, keyed := int64(0), false
	if fileKey != "" {
		byKey, keyed = p.throughView[disk+"\x00"+fileKey]
	}
	byName, named := p.trashedAt[disk+"\x00"+place]
	switch {
	case keyed && named:
		return max(byKey, byName), true
	case keyed:
		return byKey, true
	}
	return byName, named
}

// goneFromItsPath says that a copy went to the trash from the name the view presented its file at then: the file's own
// path, or the one the renames of the view made before took it to. The view deleted that very file there, or replaced it,
// by an operation no pass has taken in. The catalog may place the copy at another name, one the file has left: its
// folder was renamed through the view since the catalog wrote it; or the copy is behind, as a pass that found the
// operation half done said nothing of it, while its file followed that rename from another disk. Its going is a
// deletion of the file, as of a copy at its file's path (specs.md §15.12, §21.2): before, one behind read as gone from a
// name the file had left, and the file, replaced through the view, was kept, in conflict with the one that took its name.
// A replacement whose journal names another file as the one the view presented there replaced that one, and this file is
// kept. A copy behind that went from the name it was left at is no such copy, and its file is kept: the view swept it
// there for another file, or its user deleted it there while renaming the file directly on another disk, a rename, which
// keeps a file.
func (p *pass) goneFromItsPath(id int64, path, disk, fileKey string) bool {
	return fileKey != "" && slices.ContainsFunc(standingOps(p.viewOps, p.replacements), func(v catalog.ViewOp) bool {
		return sentToTrash(&v) == fileKey && v.TrashDisk() == disk && p.presentedWhen(path, v.ID) == v.Path2OrPath() &&
			(v.Kind != catalog.ViewReplace || p.replacedFile(&v, id, path))
	})
}

func (p *pass) deletedOnItsWay(f *catalog.FileRow, c *catalog.CopyRow) bool {
	path, deleted := c.Place(f), false
	for _, v := range standingOps(p.viewOps, p.replacements) {
		if v.State != catalog.OpDone {
			continue
		}
		by, moved := p.keyFiles[v.Disk+"\x00"+v.FileKey]
		deleted = deleted || v.Kind == catalog.ViewUnlink && v.Path == path ||
			v.Kind == catalog.ViewReplace && v.Path2 == path && moved && by != f.ID && p.replacedFile(&v, f.ID, path)
		if deleted && path == f.Path {
			return true
		}
		if to, ok := carriedBy(&v, path, ""); ok {
			path = to
		}
	}
	return deleted && path == f.Path
}

// deletedThroughView says whether the view deleted the file at a path, or replaced it, which no pass has taken in yet:
// its deletion stands whatever deletes.direct says (specs.md §21.2). The file is followed from its path along the
// view's renames of it and of its folders, in the order of their ids, to the name that deletion names (flaw 114, the
// maintainer's remedy of 2026-12-19, "deleted at the name it had"): before, a file renamed, then deleted through the
// view, with deletes.direct = "restore", was made again at its old name on every disk, the view hiding it.
func (p *pass) deletedThroughView(f *catalog.FileRow) bool {
	return p.deletedByView(f.Path, f.ID) != nil
}

func (p *pass) deletedByView(path string, file int64) *catalog.ViewOp {
	for i := range p.viewOps {
		v := &p.viewOps[i]
		beside := p.besides[v.ID]
		if sentToTrash(v) != "" && v.Path2OrPath() == path && !p.replacements[v.ID].leaves(file) && (beside == 0 || file != 0 && beside != file) {
			return v
		}
		if to, ok := carriedBy(v, path, ""); ok && v.State == catalog.OpDone {
			path = to
		}
	}
	return nil
}

// takeInViewOps removes from the disks where it was not empty an empty folder the view removed, then takes in each
// operation of the view the catalog now presents as the view does.
func (p *pass) takeInViewOps(ctx context.Context) error {
	if len(p.viewOps) == 0 {
		return nil
	}
	if err := p.removeLeftFolders(ctx); err != nil {
		return err
	}
	walkedAll := true
	for i := range p.config.Disks {
		d := &p.config.Disks[i]
		if !p.looked(d.ID) && p.session.Readable(d.ID) {
			walkedAll = false
		}
	}
	settings, err := p.config.Cache()
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	// An extended attribute is taken in once the other copies of its file hold what the copy changed holds; one that
	// waits holds back the later operations at its path, as one under way does.
	waiting, err := p.giveXattrs(ctx)
	if err != nil {
		return err
	}
	// A part written in parallel is taken in by the job that adopts it, or as the pass drops it, never as what the
	// catalog presents: it is no name of the root.
	if err := p.settleParts(ctx); err != nil {
		return err
	}
	open := slices.DeleteFunc(slices.Clone(p.viewOps), func(v catalog.ViewOp) bool { return v.Kind == catalog.ViewPart })
	// The journal as it stands now, those journaled since the pass began among them, which a folder's rename waits for
	// and follows (underWay, folderUndone).
	if p.viewNow, err = catalog.OpenViewOps(ctx, p.db); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	// A folder's rename a disk may have missed waits, as one under way does, whatever the catalog presents.
	missed, byFiles, err := p.missedViewOps(ctx, open)
	if err != nil {
		return err
	}
	if err := p.replacedUndecided(ctx); err != nil {
		return err
	}
	undecided, err := p.goneUndecided(ctx)
	if err != nil {
		return err
	}
	for i := range open {
		trashed, err := p.trashWaits(ctx, &open[i])
		if err != nil {
			return err
		}
		onward, err := p.carriedOnward(ctx, &open[i])
		if err != nil {
			return err
		}
		away, err := p.movedOnAway(ctx, &open[i])
		if err != nil {
			return err
		}
		unread, err := p.changeWaits(ctx, &open[i])
		if err != nil {
			return err
		}
		if trashed || onward || away || undecided[open[i].ID] || unread || waiting[open[i].ID] || missed[open[i].ID] || p.foundWaits(&open[i]) || p.leftWaits(&open[i]) || p.replacedWaits(&open[i]) || p.carriedUnread(&open[i]) {
			open[i].State = catalog.OpPlanned
		}
		if trashed {
			for j := range open[:i] {
				if w := &open[j]; !w.Folder && w.Disk == open[i].TrashDisk() && w.FileKey == sentToTrash(&open[i]) {
					w.State = catalog.OpPlanned
				}
			}
		}
	}
	moot, apart, err := p.mootViewOps(ctx, open)
	if err != nil {
		return err
	}
	// A folder's rename held by the files the catalog holds below its old name alone, which are its rename back's, is
	// taken in as moot with that rename back once this pass takes that one in as moot, as a user's undoing: the catalog
	// holds what the two leave together (conformance/models/README.md, flaws 38 and 42, the maintainer's remedy,
	// 2026-12-04, "back-pair"; before, each waited for the other for good). Held so alone: one whose new name the
	// catalog already took in leaves the rename back nothing to pair.
	for i := range open {
		v := &open[i]
		if !byFiles[v.ID] {
			continue
		}
		if w := renameBack(open, i); w != nil && moot[w.ID] {
			v.State = catalog.OpDone
			moot[v.ID] = true
			continue
		}
		p.heldByFiles = append(p.heldByFiles, v.Path)
	}
	taken, err := view.TakenIn(ctx, p.db, open, walkedAll, settings.InView, p.lookForView, moot, apart)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	if err := catalog.TakeViewOps(ctx, p.db, taken, p.now); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.viewOpsTaken = len(taken) > 0
	// A copy a walk of this pass left with no row may have waited for these operations of the view, as their journal
	// said it was a version of another file or that file still to come there (catalog.savedForAnother, deletedThere):
	// the next pass, at once, takes it in, as nothing else may bring that pass (specs.md §15.12). Before, where the
	// name still held another file's row, a copy whose record that copy no longer was, the copy waited for the next
	// whole pass (the random test of the passes, seed 121560).
	if len(taken) > 0 && slices.ContainsFunc(slices.Collect(maps.Values(p.noRow)), func(names []string) bool { return len(names) > 0 }) {
		p.asksNext()
	}
	return nil
}

// foundWaits says that a folder's rename of the view waits for a disk it names as a holder that has a move of that
// folder, from its old name to its new, found by this pass and not decided, as it waits for a file whose move no
// decision took: taken in before, that move, decided later, would read as a user's, which every disk follows, and undo
// a rename back the view made since (conformance/models/README.md, flaw 54, the maintainer's remedy of 2026-12-06,
// "found-waits"); and for one that has that move put off by its walk, from a name that waits, which the next walk finds
// (watch.Report.PutOff; the maintainer's remedy of 2026-12-07, "put-off-waits", built on 2026-12-08 with "keyed-left",
// which together close flaw 54's last form). A disk failed, whose move the pass reads from the journal (carryFolders),
// holds nothing back.
func (p *pass) foundWaits(v *catalog.ViewOp) bool {
	if v.Kind != catalog.ViewRename || !v.Folder {
		return false
	}
	move := watch.FolderMove{From: v.Path, To: v.Path2}
	return slices.ContainsFunc(p.config.Disks, func(d config.Disk) bool {
		return v.HeldOn(d.ID) && !p.failed(d.ID) && (slices.Contains(p.undue[d.ID], move) || slices.Contains(p.putOff[d.ID], move))
	})
}

// leftWaits says that a folder's removal of the view, done, waits for a disk it keyed a folder on, of the pool and not
// failed, that this pass did not look at: only a pass that looks at that disk takes away the folder the removal left
// there (removeLeftAt), and taken in before, the removal left it there for good, which the view presented again
// (specs.md §21.2; conformance/models/README.md, flaw 97, the maintainer's remedy of 2026-12-16, "left-waits"). A
// folder's rename waits so for its holders (missedViewOps). A disk failed is never read again, and holds nothing back:
// its entry goes with the removal (carryFolders).
func (p *pass) leftWaits(v *catalog.ViewOp) bool {
	if v.Kind != catalog.ViewRmdir || v.State != catalog.OpDone {
		return false
	}
	for _, disk := range slices.Sorted(maps.Keys(v.HolderKeys)) {
		if v.HolderKeys[disk] != "" && !p.failed(disk) && p.configured(disk) && !p.looked(disk) {
			return true
		}
	}
	return false
}

// removeLeftFolders takes an empty folder the view removed, done, away from each disk this pass looked at where it was
// not empty yet, once the catalog holds nothing of that disk below it (specs.md §21.2), but from a disk where a later
// operation of the view, the journal as it stands now, left something at its name: the view's own, made for the user
// after the removal, which stays (madeSince; an observation of 2026-12-06, the safest reading, to confirm: before, a
// folder the view made again at that name was taken away too, as what the removal left there). A removal journaled
// since migration 0034 takes away only the folder it keyed on each disk (removeLeftAt; the maintainer's remedy of
// 2026-12-08, "keyed-left").
func (p *pass) removeLeftFolders(ctx context.Context) error {
	var now []catalog.ViewOp
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind != catalog.ViewRmdir || v.State != catalog.OpDone {
			continue
		}
		if v.Holders != nil {
			for _, disk := range slices.Sorted(maps.Keys(v.HolderKeys)) {
				if _, err := p.removeLeftAt(ctx, v, disk); err != nil {
					return err
				}
			}
			continue
		}
		if now == nil {
			var err error
			if now, err = catalog.OpenViewOps(ctx, p.db); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		}
		left, err := catalog.FolderDisks(ctx, p.db, v.Path)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		for _, disk := range left {
			if p.looked(disk) && !madeSince(now, v, disk, v.Path, nil) {
				if err := p.session.RemoveUserFolder(ctx, disk, v.Path, ""); err != nil {
					return fmt.Errorf("%w", err)
				}
			}
		}
	}
	return nil
}

// removeLeftAt takes away from a disk this pass looked at the folder a removal of the view, done, keyed there and left,
// as it held no handle on that disk: only that folder, at the removal's name, by its inode, and not born after the
// removal was journaled (isFolder), once it is empty, whatever the catalog holds of that disk below its name and
// whatever a later operation of the view named there, as none of them made that folder, but one that keyed that very
// inode there (keyedSince); a folder made at that name since, a user's or the view's, stays (specs.md §21.2;
// conformance/models/README.md, flaw 54 and observation 13, the maintainer's remedy of 2026-12-08, "keyed-left"). It
// says whether it went.
func (p *pass) removeLeftAt(ctx context.Context, v *catalog.ViewOp, disk string) (bool, error) {
	key := v.HolderKeys[disk]
	if key == "" {
		return false, nil
	}
	st, there, looked, err := p.statLooked(ctx, disk, v.Path)
	if err != nil || !looked || !there || st.Kind != fsx.KindDir || !isFolder(&st, key, v.AtNS) {
		return false, err
	}
	// The journal as it stands now, read after the look: a make of the view journals before it makes its folder.
	now, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if keyedSince(now, v, disk, key) {
		return false, nil
	}
	if err := p.session.RemoveUserFolder(ctx, disk, v.Path, key); err != nil {
		return false, fmt.Errorf("%w", err)
	}
	if st, there, _, err = p.statLooked(ctx, disk, v.Path); err != nil {
		return false, err
	}
	return !there || st.Kind != fsx.KindDir || !isFolder(&st, key, v.AtNS), nil
}

// keyedSince says that an operation of the view later than a folder's removal, in a journal, and not undone, keyed at
// the removal's name on a disk the folder with the inode the removal keyed there: a make there, or a folder's rename onto
// that name that held the disk; and that a make there is planned, which may have made its folder before keying it. That
// folder is the later operation's, the inode handed out again once the removal's folder went, on a disk that gives no
// creation time to tell the two apart, or the removal's folder itself, renamed back onto the name through the view: it
// stays (specs.md §21.2; a hardening of "keyed-left", the maintainer's remedy of 2026-12-08, found by
// TestAFolderTheViewMakesAgainAfterItsRemovalStays, which the remedy's first build failed: a removal reached its folder,
// and the view's make at that name since, given the same inode, went at the next pass).
func keyedSince(journal []catalog.ViewOp, v *catalog.ViewOp, disk, key string) bool {
	for i := range journal {
		w := &journal[i]
		if w.ID <= v.ID || w.State == catalog.OpUndone {
			continue
		}
		switch {
		case w.Kind == catalog.ViewMkdir && w.Disk == disk && w.Path == v.Path:
			if w.State == catalog.OpPlanned || w.HolderKeys[disk] == key {
				return true
			}
		case w.Kind == catalog.ViewRename && w.Folder && w.Path2 == v.Path && w.HolderKeys[disk] == key:
			return true
		}
	}
	return false
}

// leftGoesFirst takes away, before a folder's job whose new name holds it on its disk, the folder a removal of the
// view, done, keyed there and left (removeLeftAt): the job then takes that name, as one operation, where that folder,
// the view's own made there while the disk's walk waited, refused it, and the copies, following one by one, went into
// it (the maintainer's remedies of 2026-12-07, "left-first", and of 2026-12-08, "keyed-left"; conformance/models/
// README.md, flaw 54); flaw 23's renames on the spot among those jobs (backRenamesOn; observation 23, 2026-12-17). It
// says whether it went.
func (p *pass) leftGoesFirst(ctx context.Context, disk, name string, st *fsx.Stat) (bool, error) {
	if v := p.leftRemovalAt(disk, name, st); v != nil {
		return p.removeLeftAt(ctx, v, disk)
	}
	return false, nil
}

// leftRemovalAt gives the removal of the view, done, that keyed on a disk the folder a look found at its name, which it
// left there (leftGoesFirst), or nil.
func (p *pass) leftRemovalAt(disk, name string, st *fsx.Stat) *catalog.ViewOp {
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.Kind != catalog.ViewRmdir || v.State != catalog.OpDone || v.Path != name || v.HolderKeys[disk] == "" {
			continue
		}
		if st.Kind == fsx.KindDir && isFolder(st, v.HolderKeys[disk], v.AtNS) {
			return v
		}
	}
	return nil
}

// mootViewOps gives the operations of the view done that a user undid directly on a disk this pass looked at, which it
// takes in as they are, the catalog then presenting what the disks hold (specs.md §21.2; conformance/models/README.md,
// flaws 20 and 21, the maintainer's remedy, 2026-11-24): a rename or a replacement of a file whose new name its disk
// no longer holds the inode of; and a folder's rename that every disk whose entry holds the folder at either name no
// longer holds at the new name, the disk the journal names by the inode it names, another by any folder there, or whose
// old name a disk holds a folder at again that no job of that disk will move, on the disk the journal names another
// than the one of its inode, or one the catalog holds nothing of that disk below. And a folder's make whose disk missed
// a later folder's rename of the view from its name (makeMissed).
//
// apart holds those among them done on a disk never read again, gone with it or carried out on the others: the view
// presents nothing of theirs, and an operation before one at its name is compared without it (view.TakenIn; flaw 134).
//
// A judgment that looked at a disk did so after the journal was read: an operation of the view journaled since may be
// what it found, which no user undid. While the journal holds one, those judgments wait for the next pass, asked at
// once, which reads it with them (lookedSince; specs.md §21.2; flaw 135, the maintainer's remedy of 2026-12-20, "waits
// for its trash": one made during the pass undoes nothing).
func (p *pass) mootViewOps(ctx context.Context, open []catalog.ViewOp) (moot, apart map[int64]bool, err error) {
	moot, apart = map[int64]bool{}, map[int64]bool{}
	var looked []int64
	for i := range open {
		v := &open[i]
		if v.State != catalog.OpDone {
			continue
		}
		var undone, gone, looks bool
		l := p.replacedOf(v)
		switch {
		case p.replacements[v.ID].lost:
			// Its version went with its disk, and it replaced nothing (flaw 132).
			undone, gone = true, true
		case p.replacements[v.ID].of != 0:
			undone, err = p.replacedGone(ctx, v)
			gone = true
		case l != nil && p.takenOut(l.last().disk):
			// What it put there was replaced on a disk never read again, where no look shows what the view presents: it is
			// carried out once the catalog holds no copy of its own disk at the name (carriedOutAll).
			undone, err = p.carriedOutAll(ctx, v)
		case p.takenOut(v.Disk) && goneWithDisk(v), v.Kind == catalog.ViewCreate && p.movedToTakenOut(open, v):
			// What the view made or wrote on a disk never read again went with it, and no walk will show it: remedy
			// (a) of flaw 80 of conformance/models/README.md, "gone with its disk", the maintainer's of 2026-12-12;
			// before, it stayed open for good, holding back the later operations at its paths.
			undone, gone = true, true
		case p.takenOut(v.Disk) && (v.Kind == catalog.ViewReplace || v.Kind == catalog.ViewUnlink || v.Kind == catalog.ViewRename && !v.Folder):
			undone, err = p.carriedOutAll(ctx, v)
			gone = true
		case v.Kind == catalog.ViewReplace, v.Kind == catalog.ViewRename && !v.Folder:
			undone, err = p.fileUndone(ctx, v)
			looks = true
		case v.Kind == catalog.ViewRename:
			undone, err = p.folderUndone(ctx, v)
			looks = true
		case v.Kind == catalog.ViewMkdir:
			undone, err = p.makeMissed(ctx, v)
			looks = true
		}
		if err != nil {
			return nil, nil, err
		}
		if undone {
			moot[v.ID] = true
			if gone {
				apart[v.ID] = true
			}
			if looks {
				looked = append(looked, v.ID)
			}
		}
	}
	for i := len(open) - 1; i >= 0; i-- {
		v := &open[i]
		if moot[v.ID] || !p.replacedByMoot(v, open, moot, apart) {
			continue
		}
		gone, err := p.leftNothing(ctx, v)
		if err != nil {
			return nil, nil, err
		}
		if gone {
			moot[v.ID] = true
			looked = append(looked, v.ID)
		}
	}
	if len(looked) > 0 {
		since, err := p.lookedSince(ctx)
		if err != nil {
			return nil, nil, err
		}
		if since {
			for _, id := range looked {
				delete(moot, id)
				delete(apart, id)
			}
			p.asksNext()
		}
	}
	return moot, apart, nil
}

// lookedSince says that the journal holds an operation of the view journaled since the take-in read it (viewNow): the
// looks that came after that read may have found its doing (mootViewOps). Before, a deletion through the view made
// between that read and the look at a rename's new name read as a user's undoing of that rename, which was taken in,
// and its file came back at its first name on every disk (flaw 135; the random test's seed 65564).
func (p *pass) lookedSince(ctx context.Context) (bool, error) {
	now, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return slices.ContainsFunc(now, func(w catalog.ViewOp) bool {
		return !slices.ContainsFunc(p.viewNow, func(v catalog.ViewOp) bool { return v.ID == w.ID })
	}), nil
}

// makeMissed says that the view's make of a folder is moot: a later folder's rename of the view, done, from the make's
// name keyed on the make's disk the folder the make made there, by its inode, or keyed nothing there, and that disk,
// which this pass looked at, holds it there still, born no later than that rename was journaled, no later folder's
// rename of the view not undone having keyed it at another name, the journal as it stands now: the disk missed the
// rename, and the make, compared with every later operation of the view laid over the catalog, would never agree
// there, the rename having carried that name away from the view while the disk holds the view's own folder there
// (specs.md §21.2; conformance/models/README.md, flaw 55 and observation 11, the maintainer's remedy of 2026-12-08,
// "make-moot": before, the make, the rename and its rename back were held for good, and the walk of that disk waited
// at those names). A rename that keyed nothing on the make's disk skipped it, the view holding no handle there, or
// found no folder of its own there to rename: a rename that disk missed too (observation 14, the maintainer's remedy
// of 2026-12-08, "make-moot-unkeyed": before, the make and the renames were held for good so as well). Taken in as it
// is, the next walk looks at that name, where a rename back then reads as undone, and is taken in as moot with its
// rename (back-pair). A make that keyed nothing, from before migration 0034 or resolved by a reprise, is never moot so.
func (p *pass) makeMissed(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	key := v.HolderKeys[v.Disk]
	if key == "" {
		return false, nil
	}
	var missed *catalog.ViewOp
	for i := range p.viewNow {
		w := &p.viewNow[i]
		if w.ID <= v.ID || w.Kind != catalog.ViewRename || !w.Folder || w.State == catalog.OpUndone {
			continue
		}
		switch w.HolderKeys[v.Disk] {
		case key:
			if w.Path != v.Path {
				// Keyed at another name: the folder left the make's name through the view.
				return false, nil
			}
		case "":
			if w.Path != v.Path {
				continue
			}
		default:
			continue
		}
		if missed == nil && w.State == catalog.OpDone {
			missed = w
		}
	}
	if missed == nil {
		return false, nil
	}
	st, found, looked, err := p.statLooked(ctx, v.Disk, v.Path)
	if err != nil || !looked {
		return false, err
	}
	return found && st.Kind == fsx.KindDir && isFolder(&st, key, missed.AtNS), nil
}

// goneWithDisk says that an operation of the view made or wrote something on its disk alone, which goes with that disk
// once it is never read again: a file made, a folder made, a symbolic or a hard link, a write, an extended attribute,
// a new file moved there for room (flaw 80 of conformance/models/README.md, the maintainer's remedy of 2026-12-12).
func goneWithDisk(v *catalog.ViewOp) bool {
	switch v.Kind {
	case catalog.ViewCreate, catalog.ViewMkdir, catalog.ViewSymlink, catalog.ViewLink, catalog.ViewWrite, catalog.ViewXattr,
		catalog.ViewMove:
		return true
	}
	return false
}

// movedToTakenOut says that a file the view made was then moved by the view for room, done, to a disk never read again:
// it went with that disk, and its make is moot as the move is (goneWithDisk).
func (p *pass) movedToTakenOut(open []catalog.ViewOp, v *catalog.ViewOp) bool {
	return slices.ContainsFunc(open, func(w catalog.ViewOp) bool {
		return w.ID > v.ID && w.Kind == catalog.ViewMove && w.State == catalog.OpDone && w.Path == v.Path && w.Disk2 == v.Disk &&
			p.takenOut(w.Disk)
	})
}

// carriedOutAll says that a file's operation of the view on a disk never read again is carried out, the catalog
// holding no copy on that disk at the name it emptied, its old name, as the pass decided it from the journal
// (carriedOut): taken in as it is, as the view's tree, laid over the catalog, would look for it on a disk no look reads,
// and it was never taken in (the maintainer's remedy of 2026-12-11, "carried out on the other disks"). Or a rename whose
// copy the later ones of the view on that disk bring back to that name, which is where it is (cameBack): before, neither
// rename of a file renamed and back was ever taken in, their names closed to a folder's operation of the view for good
// (the maintainer's remedy of 2026-12-12, "there and back", flaw 83 of conformance/models/README.md). A copy behind at
// that name follows its own file, which took another name, and what the view did to it goes with its disk
// (startTakenOut): before, such an operation was never taken in either, and the view presented the file at its new name
// from that disk, where nobody could open it, for good (flaw 142).
func (p *pass) carriedOutAll(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	there, err := catalog.FileHeldOn(ctx, p.db, v.Disk, v.Path)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if !there || p.cameBack(v) {
		return true, nil
	}
	at, err := catalog.CopiesPlacedAt(ctx, p.db, v.Disk, v.Path)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	own := slices.DeleteFunc(at, func(k catalog.KnownCopy) bool { return k.FilePath != v.Path })
	return len(own) > 0 && !slices.ContainsFunc(own, func(k catalog.KnownCopy) bool {
		return !broughtAfter(p.viewOps, v, v.Disk, v.Path, k.FileKey.String, v.FileKey) && !p.movedAnother(v, k.FileID, k.FileKey.String) &&
			!changedAfter(v, v.FileKey, k.FileKey.String, k.CtimeNS, k.FirstSeenNS)
	}), nil
}

func (p *pass) replacedGone(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	f, err := catalog.FileByID(ctx, p.db, p.replacements[v.ID].of)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if f == nil || len(f.Copies) == 0 || f.Path != v.Path2 {
		return true, nil
	}
	return p.carriedOutAll(ctx, v)
}

// cameBack says that the view's renames and replacements of files done on the disk of a rename, after it, take what it
// moved, from its new name, back to its old one at last, a replacement onto it or a deletion of it ending the chain
// short.
func (p *pass) cameBack(v *catalog.ViewOp) bool {
	if v.Kind != catalog.ViewRename && v.Kind != catalog.ViewReplace {
		return false
	}
	place := v.Path2
	moved, known := p.keyFiles[v.Disk+"\x00"+v.FileKey]
	for i := range p.viewOps {
		w := &p.viewOps[i]
		// A replacement whose version went with its disk replaced nothing, as carriedOut reads it (flaw 132).
		if w.ID <= v.ID || w.State != catalog.OpDone || w.Folder || w.Disk != v.Disk || p.replacements[w.ID].lost {
			continue
		}
		switch {
		case w.Kind == catalog.ViewReplace && w.Path2 == place, w.Kind == catalog.ViewUnlink && w.Path == place:
			return false
		case (w.Kind == catalog.ViewRename || w.Kind == catalog.ViewReplace) && w.Path == place && (place != v.Path || !known || !p.movesAnother(w, moved)):
			place = w.Path2
		}
	}
	return place == v.Path
}

// fileUndone says that the new name of a file's rename or replacement, on its disk, no longer holds the inode it moved,
// nor any place the later renames of the view put that name on that disk: a folder's rename above it carries it along
// (conformance/models/README.md, flaw 36, the maintainer's remedy, 2026-12-04, "follow": before, a file renamed
// through the view, then its folder, read as undone by a user). The journal as it stands now, as the looks are: one
// the view made while the pass ran is no user's undoing (flaw 135).
func (p *pass) fileUndone(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	if v.FileKey == "" {
		return false, nil
	}
	trail := trailIn(p.viewNow, v.Path2, v.Disk, v.ID, false)
	// A later replacement or deletion of the view, not undone, that sent to the trash of that disk the copy at a place
	// the new name took undid nothing a user did: the view's own trash is no undoing, and the rename waits, compared as
	// any, until the walks and the decisions bring the catalog to it (conformance/models/README.md, flaw 87, the
	// maintainer's remedy of 2026-12-14: before, it was taken in while its copy's row still held the old name, which the
	// view presented until the next walk). The journal as it stands now, as the trash may follow the pass's start.
	if slices.ContainsFunc(p.viewNow, func(w catalog.ViewOp) bool {
		return w.ID > v.ID && w.State != catalog.OpUndone && (w.Kind == catalog.ViewReplace || w.Kind == catalog.ViewUnlink) &&
			w.TrashDisk() == v.Disk && slices.Contains(trail, w.Path2OrPath())
	}) {
		return false, nil
	}
	// Nor did a later replacement on another disk, whose older version this pass sent to the trash for it (flaw 117).
	if p.replacedOf(v) != nil {
		return false, nil
	}
	return p.leftPlaces(ctx, v, trail)
}

func (p *pass) leftPlaces(ctx context.Context, v *catalog.ViewOp, trail []string) (bool, error) {
	for _, place := range trail {
		st, found, looked, err := p.statLooked(ctx, v.Disk, place)
		if err != nil || !looked {
			return false, err
		}
		if found && strconv.FormatUint(st.Ino, 10) == v.FileKey {
			return false, nil
		}
	}
	return true, nil
}

func (p *pass) replacedByMoot(v *catalog.ViewOp, open []catalog.ViewOp, moot, apart map[int64]bool) bool {
	if v.State != catalog.OpDone || v.Folder || v.FileKey == "" || (v.Kind != catalog.ViewReplace && v.Kind != catalog.ViewRename) || p.takenOut(v.Disk) {
		return false
	}
	trail := trailIn(p.viewNow, v.Path2, v.Disk, v.ID, false)
	return slices.ContainsFunc(open, func(w catalog.ViewOp) bool {
		return w.ID > v.ID && w.Kind == catalog.ViewReplace && moot[w.ID] && (!apart[w.ID] || w.TrashDisk() == v.Disk) && slices.Contains(trail, w.Path2)
	})
}

func (p *pass) leftNothing(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	known, err := catalog.KnownCopiesByKey(ctx, p.db, v.Disk, []string{v.FileKey})
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if len(known) > 0 {
		return false, nil
	}
	return p.leftPlaces(ctx, v, trailIn(p.viewNow, v.Path2, v.Disk, v.ID, false))
}

// leftAtOldName says that a disk holds at the old name of a folder's rename of the view the folder its catalog entry
// records there: the folder the rename left, on a disk it keyed nothing on (folderUndone; flaw 96).
func (p *pass) leftAtOldName(ctx context.Context, v *catalog.ViewOp, disk string) (bool, error) {
	st, found, _, err := p.statLooked(ctx, disk, v.Path)
	if err != nil || !found {
		// A disk not looked at gives nothing found.
		return false, err
	}
	if st.Kind != fsx.KindDir {
		return false, nil
	}
	known, records, err := p.entryRecords(ctx, disk, v.Path, &st)
	return known != "" && records, err
}

// folderUndone says that a folder's rename is undone directly on the disks: see mootViewOps.
func (p *pass) folderUndone(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	holders := map[string]bool{v.Disk: true}
	for _, path := range []string{v.Path, v.Path2} {
		disks, err := catalog.FolderDisks(ctx, p.db, path)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		for _, disk := range disks {
			holders[disk] = true
		}
	}
	// A disk that held none of the folder when the view renamed it undid nothing: a folder there is a user's, made
	// since (the maintainer's remedy, 2026-12-04).
	maps.DeleteFunc(holders, func(disk string, _ bool) bool { return !v.HeldOn(disk) })
	// Nor at any place the later renames of the view put its new name on that disk, but the old name, where a rename
	// back leaves it (flaws 44 and 45, the maintainer's remedy of 2026-12-05, "wait then follow": before, a folder
	// renamed twice in a row read as undone by its first rename alone). Nor, on a disk read by any folder, one a later
	// operation of the view put at such a place since, past the chain, which left it: the view's own, no folder it
	// renamed ("made-past" read at the chain's places, conformance/models/README.md, flaw 46, 2026-12-05: before, a
	// folder the view made at the new name of a rename it renamed back, on a disk other than the rename's, held the
	// rename standing there, which its rename back, no longer moot, paired never, the operations never taken in).
	// On a disk the rename keyed, only the folder it keyed there, born no later than the rename was journaled: one a user
	// made at the new name, which the rename then found taken there, holds nothing it put there; and on one it keyed
	// nothing, none while that disk holds at the old name the folder its entry records there, which the rename left
	// (conformance/models/README.md, flaw 96, the maintainer's remedy of 2026-12-15, "keyed-new": before, a folder a
	// user made at the new name on one holder held the rename standing for good once the other renamed it back, the
	// view presenting at the new name what no disk held, nothing at the old, and refusing a rename there). And that
	// folder, on a holder other than the disk its journal names, only while the catalog places something of that disk
	// below it, or may (catalog.PlacedBelow): one the copies of that disk left one by one, following a user's undoing
	// of the rename, holds nothing the rename put there, and stays, empty, as an old folder whose copies followed one
	// by one (conformance/models/README.md, flaw 103, the maintainer's remedy of 2026-12-17, "empty-new": before, it
	// held the rename standing for good, the view presenting the folder's files at the new name and nothing at the old,
	// where the disks held them).
	gone := true
	for _, disk := range slices.Sorted(maps.Keys(holders)) {
		left, leftLooked := false, false
		for _, place := range folderTrail(p.viewNow, v.Path2, disk, v.ID) {
			if place == v.Path {
				continue
			}
			st, found, looked, err := p.statLooked(ctx, disk, place)
			if err != nil {
				return false, err
			}
			var held bool
			if found && st.Kind == fsx.KindDir {
				switch key := v.HolderKeys[disk]; {
				case disk == v.Disk && v.FileKey != "":
					held = strconv.FormatUint(st.Ino, 10) == v.FileKey
				case key != "":
					if held = isFolder(&st, key, v.AtNS) && !p.viewMadeAt(v, disk, place); held {
						if held, err = catalog.PlacedBelow(ctx, p.db, disk, place); err != nil {
							return false, fmt.Errorf("catalog: %w", err)
						}
					}
				default:
					if !leftLooked {
						if left, err = p.leftAtOldName(ctx, v, disk); err != nil {
							return false, err
						}
						leftLooked = true
					}
					held = !left && !p.viewMadeAt(v, disk, place)
				}
			}
			if !looked || held {
				gone = false
				break
			}
		}
		if !gone {
			break
		}
	}
	if gone {
		return true, nil
	}
	made, err := p.madeOn(ctx, v)
	if err != nil {
		return false, err
	}
	for i := range p.config.Disks {
		// Nor by what a disk that held none of the folder holds there, but a folder made there since, a user's (madeOn):
		// Atoll's own folder on a holder, for the copies of what was put in that one, would hold the rename for good
		// (flaw 121, "put there since", its form on such a disk).
		disk := p.config.Disks[i].ID
		if !v.HeldOn(disk) && !made[disk] {
			continue
		}
		st, found, looked, err := p.statLooked(ctx, disk, v.Path)
		if err != nil {
			return false, err
		}
		if !looked || !found || st.Kind != fsx.KindDir {
			continue
		}
		jobs, err := catalog.FolderJobs(ctx, p.db, disk)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if slices.ContainsFunc(jobs, func(j catalog.FolderJob) bool { return j.From == v.Path }) {
			continue
		}
		// Only once the catalog's entry there records that folder: while it records another, the folder the view
		// renamed found moved from there and not yet decided, the rename waits for that decision, which its holders
		// bound; taken in before, the move would read as a user's own, which every disk follows (the maintainer's
		// remedy, 2026-12-04, "Journal the holders").
		_, records, err := p.entryRecords(ctx, disk, v.Path, &st)
		if err != nil {
			return false, err
		}
		if !records {
			continue
		}
		// Nor a folder a later operation of the view made at the old name on that disk: the view's own, made for the
		// user after the rename, no undoing of it (specs.md §21.2; flaw 44's cases at the old name, the maintainer's
		// remedy of 2026-12-05, "made-past"). What the user puts in it stays there (madeOn).
		if p.viewMadeAt(v, disk, v.Path) {
			continue
		}
		// The disk the journal names, holding at the old name another folder than the one it keyed, undid it. So does a
		// holder that made the rename, holding at the new name the folder the journal names for it: it holds at the old
		// name a user's, made since, whatever they put in it (madeOn; conformance/models/README.md, flaw 42, the
		// maintainer's remedy of 2026-12-05, "holder-keys").
		undone := made[disk] || disk == v.Disk && v.FileKey != "" && !isFolder(&st, v.FileKey, v.AtNS)
		if !undone {
			left, err := catalog.MadeBelow(ctx, p.db, disk, v.Path)
			if err != nil {
				return false, fmt.Errorf("catalog: %w", err)
			}
			undone = left == 0
		}
		// Each, the disk the journal names included, only once the other holders' moves are decided (keyedDecided;
		// conformance/models/README.md, flaw 56 and observation 12, the maintainer's remedy (a) of 2026-12-07, a
		// hardening: before, the disk the journal names read as undone at once).
		if undone {
			decided, err := p.keyedDecided(ctx, v, disk)
			if err != nil {
				return false, err
			}
			if decided {
				if decided, err = p.movesDecided(ctx, v); err != nil {
					return false, err
				}
			}
			if decided {
				return true, nil
			}
		}
	}
	return false, nil
}

func (p *pass) movesDecided(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	for i := range p.config.Disks {
		disk := p.config.Disks[i].ID
		if !v.HeldOn(disk) || p.failed(disk) {
			continue
		}
		moved, err := catalog.MovedFrom(ctx, p.db, disk, v.Path)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		for _, id := range moved {
			target, seen := p.lastSeenAt[broughtKey{id, disk}]
			if !seen {
				return false, nil
			}
			f, err := catalog.FileByID(ctx, p.db, id)
			if err != nil {
				return false, fmt.Errorf("catalog: %w", err)
			}
			if at := copyAt(f, disk); at >= 0 && p.viewMoved(f, &f.Copies[at], target) {
				return false, nil
			}
		}
	}
	return true, nil
}

// keyedDecided says that no holder of a folder's rename of the view but disk holds the catalog's entry at the old
// name on the folder the journal keyed for it there: the move of each holder that made the rename is decided. Taken
// in before, as undone by what disk holds at the old name, such a move would read as a user's own, which every disk
// follows, disk's folder included (observation 2's remedy, a part its build needed, found by TLC on 2026-12-05,
// conformance/models/README.md). A disk failed, never read again, or no longer in the pool decides nothing and holds
// nothing back, as for missedViewOps.
func (p *pass) keyedDecided(ctx context.Context, v *catalog.ViewOp, disk string) (bool, error) {
	keys := keyedHolders(v)
	for _, other := range slices.Sorted(maps.Keys(keys)) {
		if other == disk || keys[other] == "" || !p.configured(other) || p.failed(other) {
			continue
		}
		known, born, hasBorn, err := catalog.EntryFolderAt(ctx, p.db, other, v.Path)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if known == keys[other] && (!hasBorn || born <= v.AtNS) {
			return false, nil
		}
	}
	return true, nil
}

// keyedHolders gives the holders a folder's rename of the view keyed, each with the inode of the folder it keyed there:
// those its journal keyed (view_holders.folder_key), and the disk it names, by the inode it names, when the journal
// keyed none there, as for a rename from before migration 0029.
func keyedHolders(v *catalog.ViewOp) map[string]string {
	keys := maps.Clone(v.HolderKeys)
	if keys == nil {
		keys = map[string]string{}
	}
	if _, ok := keys[v.Disk]; !ok && v.FileKey != "" {
		keys[v.Disk] = v.FileKey
	}
	return keys
}

// viewMadeAt says that the operations of the view later than a folder's rename, the journal as it stands now, leave at
// a name on a disk something they put there: made there, or renamed there, and not taken away since (catalog.MadePast;
// made-past and its extension, the maintainer's remedies of 2026-12-05). The name is that rename's old name, or a place
// its chain passed (folderUndone). An operation reaches the disk it names, a folder's rename every disk it journaled as
// a holder, and a folder's removal every disk. The renames of the rename's chain are none of it: a rename back puts the
// folder itself at the old name, no thing of the view's own (catalog.ViewChainOf).
func (p *pass) viewMadeAt(v *catalog.ViewOp, disk, name string) bool {
	return madeSince(p.viewNow, v, disk, name, catalog.ViewChainOf(p.viewNow, v).Steps)
}

// madeSince says that the operations of the view later than one, in a journal, leave at a name on a disk something
// they put there: made there, or renamed there, and not taken away since (catalog.MadePast). An operation reaches the
// disk it names, a folder's rename every disk it journaled as a holder, and a folder's removal every disk; one undone
// reaches none, and those skip names are none of it.
func madeSince(journal []catalog.ViewOp, v *catalog.ViewOp, disk, name string, skip []int64) bool {
	made := false
	for i := range journal {
		w := &journal[i]
		if w.ID <= v.ID || w.State == catalog.OpUndone || slices.Contains(skip, w.ID) {
			continue
		}
		if w.Disk == disk || w.Kind == catalog.ViewRmdir || w.Kind == catalog.ViewRename && w.Folder && w.HeldOn(disk) {
			_, made, _ = catalog.MadePast(w.Kind, w.Path, w.Path2, name, made)
		}
	}
	return made
}

// statLooked looks at a path on a disk this pass walked or spared; looked is false on another.
func (p *pass) statLooked(ctx context.Context, disk, path string) (st fsx.Stat, found, looked bool, err error) {
	if !p.looked(disk) {
		return st, false, false, nil
	}
	handle, err := p.session.Handle(ctx, disk)
	if err != nil || handle == nil {
		return st, false, false, err //nolint:wrapcheck // the session says what failed
	}
	if st, found, err = handle.StatRoot(path); err != nil {
		return st, false, false, fmt.Errorf("%w", err)
	}
	return st, found, true, nil
}

func (p *pass) madeWithNoRow(ctx context.Context, disk string) ([]watch.Named, error) {
	if !p.moved && !p.viewOpsTaken {
		return nil, nil
	}
	open, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	var names []watch.Named
	for i := range open {
		v := &open[i]
		makes := v.Kind == catalog.ViewCreate || v.Kind == catalog.ViewReplace || (v.Kind == catalog.ViewRename && !v.Folder)
		path := v.Path2
		if v.Kind == catalog.ViewCreate {
			path = v.Path
		}
		if v.Disk != disk || v.State != catalog.OpDone || !makes || slices.Contains(names, watch.Named{Path: path}) {
			continue
		}
		held, err := catalog.CopyPlacedOn(ctx, p.db, disk, path)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if held && !p.renamedTo[disk+"\x00"+path] {
			continue
		}
		node, _, err := p.lookForView(ctx, disk, path)
		if err != nil {
			return nil, err
		}
		if node != nil && node.Kind == view.NodeFile {
			names = append(names, watch.Named{Path: path})
		}
	}
	return names, nil
}

// lookForView looks at a path on a disk this pass walked or spared, for what the view presents of what it made there.
func (p *pass) lookForView(ctx context.Context, disk, path string) (*view.Node, bool, error) {
	if !p.looked(disk) {
		return nil, false, nil
	}
	handle, err := p.session.Handle(ctx, disk)
	if err != nil || handle == nil {
		return nil, false, err //nolint:wrapcheck // the session says what failed
	}
	st, target, found, err := handle.LookRoot(path)
	if err != nil {
		return nil, false, fmt.Errorf("%w", err)
	}
	if !found {
		return nil, true, nil
	}
	return view.NodeOfStat(disk, &st, target), true, nil
}

// renameBack gives the rename back of a folder's rename of the view: the next operation of the view at or above either
// of its names, past those strictly inside the folder, when it is a folder's rename from its new name to its old; nil
// when there is none. That it is done, the caller reads in moot, which holds only operations done; an operation with
// no second name touches by its first alone (specs.md §21.2; conformance/models/README.md, flaw 42's variant, the
// maintainer's remedy of 2026-12-05, "inside-past": before, a file made inside the folder between the two came first,
// and neither rename was ever taken in).
func renameBack(open []catalog.ViewOp, i int) *catalog.ViewOp {
	v := &open[i]
	for j := i + 1; j < len(open); j++ {
		w := &open[j]
		if !atOrAbove(w, v) {
			continue
		}
		if (viewNames{w.Kind, w.Folder, w.Path, w.Path2}) == (viewNames{catalog.ViewRename, true, v.Path2, v.Path}) {
			return w
		}
		return nil
	}
	return nil
}

// viewNames is what tells an operation of the view by its names: its kind, whether it is a folder's, and its two paths.
type viewNames struct {
	kind   string
	folder bool
	path   string
	path2  string
}

func (p *pass) goneUndecided(ctx context.Context) (map[int64]bool, error) {
	out := map[int64]bool{}
	for i := range p.viewOps {
		w := &p.viewOps[i]
		if w.State != catalog.OpDone || w.Folder || w.Kind != catalog.ViewUnlink && w.Kind != catalog.ViewReplace || p.replacements[w.ID].lost {
			continue
		}
		if p.replacements[w.ID].onward {
			out[w.ID] = true
			_, along := p.broughtBy(i, w.Path, w.Disk)
			for _, id := range along {
				out[id] = true
			}
		}
		disks := append(slices.Collect(maps.Keys(p.replacedLost[w.ID])), w.Disk, w.TrashDisk())
		slices.Sort(disks)
		for _, disk := range slices.Compact(disks) {
			if !p.takenOut(disk) {
				continue
			}
			if err := p.goneUndecidedOn(ctx, i, disk, out); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (p *pass) goneUndecidedOn(ctx context.Context, i int, disk string, out map[int64]bool) error {
	w := &p.viewOps[i]
	places, brought := p.broughtBy(i, w.Path2OrPath(), disk)
	places = append(places, p.ledTo(w))
	for k, place := range places {
		waits, err := p.lostReadsGone(ctx, w, disk, place)
		if err != nil {
			return err
		}
		if !waits {
			continue
		}
		out[w.ID] = true
		for _, id := range brought[:min(k, len(brought))] {
			out[id] = true
		}
		if w.Kind == catalog.ViewReplace && p.takenOut(w.Disk) {
			_, along := p.broughtBy(i, w.Path, w.Disk)
			for _, id := range along {
				out[id] = true
			}
		}
	}
	return nil
}

func (p *pass) broughtBy(i int, at, disk string) (places []string, by []int64) {
	places = []string{at}
	for j := i - 1; j >= 0; j-- {
		u := &p.viewOps[j]
		if from, ok := carriedFrom(u, at); ok && u.State == catalog.OpDone && (u.Folder && u.HeldOn(disk) || !u.Folder && u.Disk == disk) {
			at, places, by = from, append(places, from), append(by, u.ID)
		}
	}
	return places, by
}

func (p *pass) lostReadsGone(ctx context.Context, w *catalog.ViewOp, disk, place string) (bool, error) {
	at, err := catalog.CopiesPlacedAt(ctx, p.db, disk, place)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	for _, k := range at {
		if w.Presented.Valid && w.Presented.Int64 != 0 && w.Presented.Int64 != k.FileID {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, k.FileID)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if f == nil || f.ConflictHeld {
			continue
		}
		for i := range f.Copies {
			if s := p.carriedOut(f, &f.Copies[i]); f.Copies[i].Disk == disk && s != nil && s.Verdict == solver.VerdictGone {
				return true, nil
			}
		}
	}
	return false, nil
}

func (p *pass) movedOnAway(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	if v.State != catalog.OpDone || v.Folder || v.Kind != catalog.ViewRename && v.Kind != catalog.ViewReplace || p.takenOut(v.Disk) || p.session.Readable(v.Disk) ||
		!slices.ContainsFunc(p.viewOps, func(w catalog.ViewOp) bool {
			return w.ID > v.ID && w.Disk == v.Disk && w.FileKey == v.FileKey && w.Path == v.Path2 && w.State == catalog.OpDone && !w.Folder
		}) {
		return false, nil
	}
	at, err := catalog.CopiesPlacedAt(ctx, p.db, v.Disk, v.Path)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	for _, k := range at {
		if k.FileKey.String == v.FileKey {
			return true, nil
		}
	}
	return false, nil
}

func (p *pass) carriedOnward(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	if v.State != catalog.OpDone || v.Folder || v.Kind != catalog.ViewRename && v.Kind != catalog.ViewReplace || !p.takenOut(v.Disk) {
		return false, nil
	}
	at, err := catalog.CopiesPlacedAt(ctx, p.db, v.Disk, v.Path)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	for _, k := range at {
		if k.FileKey.String != v.FileKey {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, k.FileID)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		i := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == v.Disk })
		if i < 0 {
			continue
		}
		s := p.carriedOut(f, &f.Copies[i])
		if s == nil || s.Verdict == solver.VerdictMoved && (s.Target == f.Path || s.Target == v.Path2 && !slices.ContainsFunc(p.viewOps, func(w catalog.ViewOp) bool {
			return w.ID > v.ID && w.Disk == v.Disk && w.FileKey == v.FileKey && w.Path == v.Path2 && w.State == catalog.OpDone && !w.Folder
		})) {
			continue
		}
		if s.Verdict == solver.VerdictGone {
			return true, nil
		}
		if freed, err := p.freedByView(ctx, s.Target, f.ID); err != nil || freed {
			return freed, err
		}
	}
	return false, nil
}

func (p *pass) changeWaits(ctx context.Context, v *catalog.ViewOp) (bool, error) {
	id := p.keyFiles[v.Disk+"\x00"+v.FileKey]
	ctime, changed := p.lastChangedAt[broughtKey{id, v.Disk}]
	if v.Folder || !changed {
		return false, nil
	}
	f, err := catalog.FileByID(ctx, p.db, id)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	i := copyAt(f, v.Disk)
	return i >= 0 && f.Copies[i].CtimeNS.Int64 != ctime && p.touchedSince(f), nil
}

func (p *pass) carriedUnread(v *catalog.ViewOp) bool {
	if v.Kind != catalog.ViewReplace {
		return false
	}
	trail := trailIn(p.viewNow, v.Path2, v.Disk, v.ID, false)
	return len(trail) > 1 && slices.Contains(p.noRow[v.Disk], trail[len(trail)-1])
}
