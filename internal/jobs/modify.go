package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

// modify decides, once the other decisions are made, what a copy edited or replaced means for its file, by path in
// byte order, one file to a transaction (specs.md §15.4).
func (p *pass) modify(ctx context.Context) (err error) {
	if err := p.readUnread(ctx); err != nil {
		return err
	}
	ids := p.changedFiles()
	if len(ids) == 0 {
		return nil
	}
	// Every changed file is read here, even one the guard holds, at each pass while it holds.
	finder, err := catalog.NewFileFinder(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	defer func() {
		if closeErr := finder.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("catalog: %w", closeErr))
		}
	}()
	type named struct {
		id   int64
		path string
	}
	list := make([]named, 0, len(ids))
	for _, id := range ids {
		path, ok, err := finder.Path(ctx, id)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if ok {
			list = append(list, named{id: id, path: path})
		}
	}
	slices.SortFunc(list, func(a, b named) int { return strings.Compare(a.path, b.path) })
	positions, err := p.positions(ctx)
	if err != nil {
		return err
	}
	states, err := p.diskStates(ctx)
	if err != nil {
		return err
	}
	for _, n := range list {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("modify: %w", err)
		}
		if err := p.modifyFile(ctx, finder, n.id, positions, states); err != nil {
			return err
		}
		if p.sinkErr != nil {
			return nil
		}
	}
	return nil
}

func (p *pass) readUnread(ctx context.Context) error {
	if !p.apply || p.clockBehind || len(p.unread) == 0 {
		return nil
	}
	if p.later {
		for _, id := range p.unread {
			p.out.ToRead = append(p.out.ToRead, PendingRead{FileID: id, Unread: true})
		}
		return nil
	}
	readable := func(id string) bool {
		handle, err := p.session.Handle(ctx, id)
		return err == nil && handle != nil
	}
	wrote, err := watch.ReadUnverified(ctx, p.db, p.config, p.machine, p.now, readable, p.unread)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	if wrote {
		p.session.MarkChanged()
		p.asksNext()
	}
	return nil
}

// changedFiles gives the files a look found a copy of edited or replaced, by id. Sorted, rather than a map of
// them: a pass where every file changed holds 200,000 (specs.md §26).
func (p *pass) changedFiles() []int64 {
	var ids []int64
	for _, list := range p.seen {
		for i := range list {
			if s := &list[i]; s.Verdict == solver.VerdictEdited || s.Verdict == solver.VerdictReplaced {
				ids = append(ids, s.FileID)
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func isChanged(c *solver.ModCopy) bool {
	return c.Verdict == solver.VerdictEdited || (c.Verdict == solver.VerdictReplaced && !c.Other)
}

// modInput says what a modification needs of a file, but for the size a changed copy has now, which takes a look.
// What is not due yet counts in waiting.
func (p *pass) modInput(ctx context.Context, finder *catalog.FileFinder, f *catalog.FileRow, positions map[string]int, states map[string]solver.DiskState) (*solver.ModInput, map[string]int64, error) {
	running, err := p.isRunning(ctx, finder, f)
	if err != nil {
		return nil, nil, err
	}
	size := f.Size
	settle := p.config.Policy(f.Path, &size).Settle.Nanoseconds()
	in := &solver.ModInput{State: solver.State(f.State), Size: f.Size, Hash: f.Hash, Running: running}
	ctimes := map[string]int64{}
	// A copy set aside is one no read has verified: what it held before a change, nothing says (specs.md §7, §15.4).
	// It stays so here whatever the state of the disk of the copy that holds the file, one failed too.
	aside := watch.AsideDisksOfAChange(f, states)
	for i := range f.Copies {
		c := &f.Copies[i]
		// A pending copy is nothing on its disk yet (specs.md §14.1). A copy on a failed or retired disk is no copy for
		// a modification, as it is none for the original, the sources and the level: never the reference, nothing to
		// wait for (specs.md §15.4; flaw 85 of conformance/models/README.md, the maintainer's remedy of 2026-12-13,
		// "failed out"). It still keeps a copy a disk added brought set aside, above (observation 19). One that an
		// operation of the view not taken in deleted or replaced there has its file wait all the same, as one gone from a
		// disk present does, until what becomes of the file is decided, where a copy changed keeps it (specs.md §15.4,
		// §21.2; flaw 131, the maintainer's remedy of 2026-12-19, "the change stays": before, the change was decided first,
		// the copy changed then read as in sync, and the next pass deleted the file with it).
		if c.State == string(solver.CopyPending) {
			continue
		}
		if states[c.Disk] == solver.DiskFailed || states[c.Disk] == solver.DiskRetired {
			if s := p.carriedOut(f, c); s != nil && s.Verdict == solver.VerdictGone &&
				(c.OldPath == nil || p.goneFromItsPath(f.ID, f.Path, c.Disk, p.keyOfCopy(f, c))) {
				in.Copies = append(in.Copies, solver.ModCopy{
					Disk: c.Disk, Position: positions[c.Disk], Verdict: s.Verdict, State: solver.CopyState(c.State), Size: c.Size.Int64,
				})
			}
			continue
		}
		s := p.verdictOf(f, c)
		mc := solver.ModCopy{
			Disk: c.Disk, Position: positions[c.Disk], Verdict: s.Verdict, State: solver.CopyState(c.State), Size: c.Size.Int64,
			Readable:      p.looked(c.Disk) && p.session.Readable(c.Disk),
			StaleMetadata: c.State == string(solver.CopyStale) && c.VerifiedNS.Valid,
			OnlyCopy:      !slices.ContainsFunc(f.Copies, func(o catalog.CopyRow) bool { return o.Disk != c.Disk && o.State != string(solver.CopyPending) }),
		}
		if mc.Aside = slices.Contains(aside, c.Disk); mc.Aside {
			if mc.Chosen, err = p.chosen(ctx, f, c); err != nil {
				return nil, nil, err
			}
		}
		// The copy atoll trash restore put back in place, until the first pass that walks its disk takes it in, a
		// read that verifies it ending nothing (specs.md §15.4, §17.4; flaw 104 of conformance/models/README.md).
		mc.Restored = c.Restored
		// A row that says it moved, which this look could not get to, is decided nothing of yet.
		if p.isMovedOutOfReach(c, s.Verdict) {
			mc.Verdict = solver.VerdictUncertain
		}
		// A copy an overwriting move took the name of is gone, not replaced, from the walk on (specs.md §15.12).
		if s.Verdict == solver.VerdictReplaced {
			mc.Other = !s.Regular
		}
		if isChanged(&mc) {
			// Any change moves the change time forward, and no program sets it back; and a change after the look that
			// gave the row its change time is stamped after that look while the clock is right: one that is not came
			// before it, as a copy of before put back does, whatever change time the row holds, which a clock that was
			// behind may have stamped (specs.md §15.4; flaw 94 of conformance/models/README.md).
			mc.CtimeNotLater = c.CtimeNS.Valid && s.CtimeNS <= c.CtimeNS.Int64 || c.LookedNS.Valid && s.CtimeNS <= c.LookedNS.Int64
			ctimes[c.Disk] = s.CtimeNS
			due := s.CtimeNS + settle
			mc.Due = !p.apply || due <= p.now
			if !mc.Due {
				p.copiesWaiting++
				p.copiesDue = earliest(p.copiesDue, sql.NullInt64{Int64: due, Valid: true})
			}
		}
		in.Copies = append(in.Copies, mc)
	}
	return in, ctimes, nil
}

// chosen says that a copy set aside is one its user chose or made there, as the catalog tells, a write into which is
// an edit as for any copy, where any change of another copy set aside decides no modification (specs.md §15.4; the
// maintainer, 2026-12-10): the file made again while its deletion waits, whose row has no file key until its
// modification gives it its look (specs.md §15.10; the maintainer, 2026-12-08), or the copy an atoll trash restore
// --to made, whose row has the inode its operation journaled (specs.md §17.4; the maintainer, 2026-12-02).
func (p *pass) chosen(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow) (bool, error) {
	if !c.FileKey.Valid {
		return true, nil
	}
	restored, err := catalog.RestoredTo(ctx, p.db, c.Disk, c.Place(f), c.FileKey.String)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return restored, nil
}

func (p *pass) modifyFile(ctx context.Context, finder *catalog.FileFinder, id int64, positions map[string]int, states map[string]solver.DiskState) error {
	f, err := finder.ByID(ctx, id)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if f == nil {
		return nil
	}
	if f.State == string(solver.StateCorrupt) && !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.State == string(solver.CopyCorrupt) }) {
		p.asksNext()
		return nil
	}
	// Nothing changes for a file in conflict or corrupt, and what it has changed waits for nothing (specs.md §15.4).
	if f.State == string(solver.StateConflict) || f.State == string(solver.StateCorrupt) {
		return p.recordVersions(ctx, finder, f)
	}
	in, ctimes, err := p.modInput(ctx, finder, f, positions, states)
	if err != nil {
		return err
	}
	// What waits, or has nothing to decide, needs no look.
	if kind, err := solver.ModifyGate(in); err != nil || kind != solver.ModRead {
		if kind == solver.ModWait {
			p.unsettle(in)
			// What the view's journal alone says went from a disk never read again has it wait for the decision of the
			// file the view put there, which no look nor any job's end follows: the next pass comes at once where this
			// one takes something further (nextGoesOn; the random test of the passes, seed 209703).
			p.waits = p.waits || slices.ContainsFunc(in.Copies, func(c solver.ModCopy) bool {
				return c.Verdict == solver.VerdictGone && p.takenOut(c.Disk)
			})
		}
		if kind == solver.ModNone && !p.changeLeft(f) {
			p.decidedFile(f.ID)
		}
		return err
	}
	// The clock guard stands: no change time is judged, and nothing is read (specs.md §15.4, §15.6).
	if p.clockBehind {
		p.clockHolds(in)
		return nil
	}
	// Held by the mass-modification guard of its disk: nothing is read until someone answers (specs.md §15.6).
	first := firstChanged(in)
	if first != nil && p.heldBefore(first.Disk, ctimes[first.Disk]) {
		p.out.Held = true
		return nil
	}
	looks := map[string]*watch.FoundFile{}
	for i := range in.Copies {
		mc := &in.Copies[i]
		if !isChanged(mc) {
			continue
		}
		look, ok, err := p.lookAgain(ctx, f, copyOn(f, mc.Disk), ctimes[mc.Disk])
		if err != nil || !ok {
			p.unsettle(in)
			return err
		}
		mc.Size = look.Size
		// A row with no modification time bounds nothing: as one that moved.
		row := copyOn(f, mc.Disk)
		mc.MtimeMoved = !row.MtimeNS.Valid || look.MtimeNS != row.MtimeNS.Int64
		mc.TouchedNow = mc.MtimeMoved && solver.SameTime(look.MtimeNS, look.CtimeNS, p.session.TimePrecision(mc.Disk))
		// A replacement of the view replaced the version it presented, whatever that disk held (flaw 144).
		mc.ViewReplaced = mc.Verdict == solver.VerdictReplaced && p.replacedByView(f, row, look.FileKey)
		if mc.Verdict == solver.VerdictReplaced && !mc.ViewReplaced {
			// A replacement of the view journaled since this pass read the journal may be what the look found: the
			// file waits for the next pass, at once, which reads it.
			since, err := p.replacedSince(ctx, f, row)
			if err != nil || since {
				p.unsettle(in)
				if since {
					p.asksNext()
				}
				return err
			}
		}
		looks[mc.Disk] = look
	}
	p.markOnlyTouched(f, in, looks)
	beside, since, err := p.savedBeside(ctx, f, in, looks)
	if err != nil || since {
		p.unsettle(in)
		if since {
			p.asksNext()
		}
		return err
	}
	in.SavedBeside = beside
	if touched, err := p.recordViewTouched(ctx, f, in, looks); err != nil || touched {
		if touched {
			p.decidedFile(f.ID)
		}
		return err
	}
	chunks := map[string][]byte{}
	var d solver.ModDecision
	for {
		if d, err = solver.Modify(in); err != nil {
			return fmt.Errorf("%w", err)
		}
		if d.Kind != solver.ModRead {
			break
		}
		if p.later {
			// This pass reads no file whole: the file is decided by the slices that follow it (specs.md §15.13).
			pending := PendingRead{FileID: f.ID}
			if first != nil {
				pending.AnswerID = p.answerOver(first.Disk, ctimes[first.Disk])
			}
			p.out.ToRead = append(p.out.ToRead, pending)
			p.unsettle(in)
			return nil
		}
		for _, disk := range d.Read {
			at := slices.IndexFunc(in.Copies, func(c solver.ModCopy) bool { return c.Disk == disk })
			sum, list, got, err := p.readForModify(ctx, f, copyOn(f, disk), looks[disk])
			if err != nil || got == readNothing {
				return err
			}
			if got == readBad {
				// The copy a changed one is compared with has no look: it did not change.
				if looks[disk] == nil {
					return p.unreadReference(ctx, f, copyOn(f, disk))
				}
				// Nothing else is read: a changed copy that cannot be read decides its file.
				in.Copies[at].Unreadable = true
				break
			}
			in.Copies[at].Hash, chunks[disk] = sum, list
		}
	}
	if d.Kind == solver.ModWait {
		p.unsettle(in)
		if p.modWaited == nil {
			p.modWaited = map[int64]bool{}
		}
		p.modWaited[f.ID] = true
	}
	if d.Kind == solver.ModNone && !p.changeLeft(f) {
		p.decidedFile(f.ID)
	}
	if d.Kind == solver.ModNone || d.Kind == solver.ModWait {
		return nil
	}
	if len(d.Changed) == 0 {
		return p.recordTouchedBehind(ctx, f, &d, looks)
	}
	answered := false
	if d.Kind == solver.ModModified {
		var goes bool
		if goes, answered, err = p.guardModification(ctx, &d, ctimes[d.Changed[0]]); err != nil || !goes {
			return err
		}
	}
	if err := p.applyModification(ctx, f, in, &d, looks, chunks, answered); err != nil {
		return err
	}
	p.decidedFile(f.ID)
	// What the change made of it says whether another file that waits for its name may have it.
	p.moved = true
	return nil
}

// takeBack gives a file whose copies in sync are all gone, the last one taken by another file's move onto its name or
// lost with its disk, failed or out of the pool, its version before back: its newest stale copy this pass can read, as
// its walk found it where its row says, becomes its version, read again as an unverified copy, presented and
// replicated, and its copies of the version gone become stale (specs.md §15.4; conformance/models/README.md, flaws 153
// and 154, the maintainer's remedies of 2026-12-21, "the old one comes back", "the old one stays"). Before, that copy
// stayed hidden by Atoll's own view for good, or went to the trash for a refresh nothing could make. A file with a copy
// in sync on a disk that may come back, missing or read-only, waits for it; one in conflict keeps every version.
func (p *pass) takeBack(ctx context.Context) error {
	ids, err := catalog.FilesWithStale(ctx, p.db)
	if err != nil || len(ids) == 0 {
		return err
	}
	positions, err := p.positions(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		f, err := catalog.FileByID(ctx, p.db, id)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if f == nil || f.State == string(solver.StateConflict) {
			continue
		}
		if slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
			return (c.State == string(solver.CopyOK) || c.State == string(solver.CopySurplus) || c.State == string(solver.CopyCorrupt)) && !p.takenOut(c.Disk)
		}) {
			continue
		}
		best := -1
		for i := range f.Copies {
			c := &f.Copies[i]
			if c.State != string(solver.CopyStale) || !c.FileKey.Valid || !c.Size.Valid || !c.MtimeNS.Valid || c.GoneNS.Valid || c.OldPath != nil ||
				p.takenOut(c.Disk) || !p.session.Readable(c.Disk) || !p.looked(c.Disk) || !foundAtItsRow(p.verdictOf(f, c), c.Place(f)) {
				continue
			}
			if best < 0 || c.MtimeNS.Int64 > f.Copies[best].MtimeNS.Int64 ||
				c.MtimeNS.Int64 == f.Copies[best].MtimeNS.Int64 && positions[c.Disk] < positions[f.Copies[best].Disk] {
				best = i
			}
		}
		if best < 0 {
			continue
		}
		p.decided(Decision{Path: f.Path, Kind: string(solver.ModModified)})
		p.decidedFile(f.ID)
		if !p.apply {
			continue
		}
		disk := f.Copies[best].Disk
		slog.Warn("a file with no copy in sync left takes back its version before", "path", f.Path, "disk", disk)
		if err := catalog.TakeBack(ctx, p.db, p.now, f.ID, disk); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
	}
	return nil
}

// foundAtItsRow says that the look of this pass found a copy where its row now says it is: there, or moved to the name a
// rename this pass decided gave its file.
func foundAtItsRow(s *watch.CopySeen, place string) bool {
	return s.Verdict == solver.VerdictThere || s.Verdict == solver.VerdictMoved && s.Target == place
}

// refreshable says whether a stale copy of a file can go to the trash for its refresh now: a copy ok or surplus to
// make it again from is on a disk this pass can read, or there is none at all, and the job then goes (jobStands).
// Until then the stale copy may be the one version of its file the pool can read, and it waits (specs.md §17;
// conformance/models/README.md, flaw 154, the maintainer's remedy of 2026-12-21, "the old one stays").
func (p *pass) refreshable(f *catalog.FileRow) bool {
	sources := false
	for i := range f.Copies {
		o := &f.Copies[i]
		if o.State != string(solver.CopyOK) && o.State != string(solver.CopySurplus) {
			continue
		}
		if p.session.Readable(o.Disk) {
			return true
		}
		sources = true
	}
	return !sources
}

// changeLeft says that a copy of a file this pass's look found changed sits in no row of that file any more: a decision of
// this pass, a rename of the file, left it at its name, a file of its own. Its change is left to the next pass, which
// comes at once (leftChanged; specs.md §15.12, flaw 120's "next pass at once"); the file is not one whose change this
// pass decided. Before, it was: the passes came to rest, and the change, a save the view made, waited for the rescan,
// its version in one copy (the random test of the passes, seed 80349).
func (p *pass) changeLeft(f *catalog.FileRow) bool {
	for disk, list := range p.seen {
		if slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == disk }) {
			continue
		}
		if slices.ContainsFunc(list, func(s watch.CopySeen) bool {
			return s.FileID == f.ID && (s.Verdict == solver.VerdictEdited || s.Verdict == solver.VerdictReplaced)
		}) {
			return true
		}
	}
	return false
}

// gaveToAWait says that a job of this pass changed a copy of a file whose modification waited in it, for a copy in sync
// to compare its change with: a stale copy that went to the trash, or a copy made. That file still waits, and the pass
// took something further, so that the next pass comes at once and decides it (specs.md §15.12; flaw 152 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-21, "next pass at once"). Before, the passes came to
// rest, and the change waited for the rescan, its version in one copy.
func (p *pass) gaveToAWait(fileID int64, outcome string) {
	if p.modWaited[fileID] && (outcome == trash.OutcomeTrashed || outcome == OutcomeReplicated) {
		p.waits, p.moved = true, true
	}
}

// recordVersions records what each changed copy of a file nothing is decided of holds now, as a look finds it. Of a file
// in conflict, a copy that changed since is another version, whose row takes the look, its size and times what Atoll's
// own view presents and atoll conflicts list gives. Of a corrupt file, and of a copy corrupt by its row, its row takes
// the size alone, as a repair has yet to see that it changed (specs.md §15.4, §15.7, §16.1; flaw 125 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-19). As it decides nothing, it waits for no settle
// and no guard, and says nothing. A copy that changed again since its walk is left to the next look, and so is every
// copy while a job of the file runs or an operation is left planned at one's name. A dry run writes nothing.
func (p *pass) recordVersions(ctx context.Context, finder *catalog.FileFinder, f *catalog.FileRow) error {
	running, err := p.isRunning(ctx, finder, f)
	if err != nil || running {
		return err
	}
	conflict := f.State == string(solver.StateConflict) || f.ConflictHeld
	var versions, sized []catalog.ChangedCopy
	for i := range f.Copies {
		c := &f.Copies[i]
		s := p.verdictOf(f, c)
		changed := s.Verdict == solver.VerdictEdited || (s.Verdict == solver.VerdictReplaced && s.Regular)
		if !changed || c.State == string(solver.CopyPending) {
			continue
		}
		look, ok, err := p.lookAgain(ctx, f, c, s.CtimeNS)
		switch {
		case err != nil:
			return err
		case !ok:
		case conflict && c.State != string(solver.CopyCorrupt):
			versions = append(versions, changedCopy(c.Disk, look, s.Verdict == solver.VerdictReplaced))
		case look.Size != c.Size.Int64:
			sized = append(sized, changedCopy(c.Disk, look, s.Verdict == solver.VerdictReplaced))
		}
	}
	if len(versions)+len(sized) > 0 && p.apply {
		if err := catalog.RecordVersions(ctx, p.db, p.now, f.ID, versions, sized); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		p.session.MarkChanged()
	}
	p.decidedFile(f.ID)
	return nil
}

// isRunning says that a job of a file runs, or that an operation is left planned at or above the name of a copy of it:
// what is there, only a reprise can tell (specs.md §15.4, §17.2).
func (p *pass) isRunning(ctx context.Context, finder *catalog.FileFinder, f *catalog.FileRow) (bool, error) {
	running, err := finder.Running(ctx, f.ID)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	for i := range f.Copies {
		place := f.Copies[i].Place(f)
		running = running || slices.ContainsFunc(p.planned[f.Copies[i].Disk], func(name string) bool { return isAtOrBelow(place, name) })
	}
	return running, nil
}

// decidedFile records that this pass decided what a change of a file is, or found nothing to decide: which takes in
// the copies a restore put back in place that it walked (takeInRestored).
func (p *pass) decidedFile(id int64) {
	if p.decidedFiles == nil {
		p.decidedFiles = map[int64]bool{}
	}
	p.decidedFiles[id] = true
}

// takeInRestored ends the mark of each copy atoll trash restore put back in place that this pass took in: the first
// pass that walks its disk, its look reaching the copy, ends it once it decided the file, every disk of the file's
// copies looked at, as a change found decided, or none found; a pass that leaves the file waiting, held or to a slice
// of reads ends nothing, nor does a read that verifies the copy (specs.md §15.4, §17.4; flaw 104 of
// conformance/models/README.md, the maintainer's remedy restore-decided and its first pass, 2026-12-17).
func (p *pass) takeInRestored(ctx context.Context) error {
	if !p.apply {
		return nil
	}
	marked, err := catalog.RestoredCopies(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if len(marked) == 0 {
		return nil
	}
	states, err := p.diskStates(ctx)
	if err != nil {
		return err
	}
	changed := p.changedFiles()
	var taken []catalog.RestoredCopy
	for _, m := range marked {
		if _, found := slices.BinarySearch(changed, m.FileID); found && !p.decidedFiles[m.FileID] {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, m.FileID)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if f != nil && p.tookIn(f, m.Disk, states) {
			taken = append(taken, m)
		}
	}
	if err := catalog.TakeInRestored(ctx, p.db, taken); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// tookIn says that this pass's look reached a file's copy on a disk, found it there or changed, and looked at every
// disk of the file's copies but those that count for no modification (modInput).
func (p *pass) tookIn(f *catalog.FileRow, disk string, states map[string]solver.DiskState) bool {
	if !p.walked[disk] {
		return false
	}
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Disk == disk {
			place := c.Place(f)
			if p.partial[disk] && !slices.ContainsFunc(p.names[disk], func(name string) bool { return isAtOrBelow(place, name) }) {
				return false
			}
			if v := p.verdictOf(f, c).Verdict; v != solver.VerdictThere && v != solver.VerdictEdited && v != solver.VerdictReplaced {
				return false
			}
		}
		if c.State == string(solver.CopyPending) || states[c.Disk] == solver.DiskFailed || states[c.Disk] == solver.DiskRetired {
			continue
		}
		if !p.looked(c.Disk) {
			return false
		}
	}
	return true
}

// clockHolds counts the changed copies of a file the clock guard holds, each due, as waiting until the clock reaches
// the newest time the catalog saw (specs.md §15.4, §15.6). It marks no disk unsettled: as under the mass-modification
// guard, the wait may last, and the disks of the file's other copies stay in mergerfs's branches meanwhile.
func (p *pass) clockHolds(in *solver.ModInput) {
	for i := range in.Copies {
		if isChanged(&in.Copies[i]) {
			p.clockWaiting++
			p.copiesWaiting++
			p.copiesDue = earliest(p.copiesDue, sql.NullInt64{Int64: p.newestSeen, Valid: true})
			p.out.Held = true
		}
	}
}

// clockHoldsJob says that the clock guard stands as a job that writes a copy is about to run, a copy, the one that
// refreshes a stale copy among them, a transfer, a rename or the attributes given to a copy: none runs then, and each
// counts as waiting, due at the newest time the catalog saw, as a changed copy does. A copy written then takes a change
// time the kernel stamps from a clock that is behind, which its row keeps, and a copy of before put back later from an
// image would pass it as a user's change (flaw 93 of conformance/models/README.md, the maintainer's remedy "the copies
// wait", 2026-12-15; specs.md §15.6). A stale copy still goes to the trash, which writes no copy, as invariant 14 sends
// it there as soon as it is found.
func (p *pass) clockHoldsJob() bool {
	if !p.clockBehind {
		return false
	}
	p.clockWaiting++
	p.copiesWaiting++
	p.copiesDue = earliest(p.copiesDue, sql.NullInt64{Int64: p.newestSeen, Valid: true})
	p.out.Held = true
	return true
}

// unsettle records the disks of a changed file's copies there as their rows say, the change not decided by this pass:
// the daemon keeps such a disk, found again, out of mergerfs's branches until it is (branch-settled, the maintainer's
// remedy of 2026-12-08 for flaw 62 of conformance/models/README.md; specs.md §18, §21.1). A change the guard holds
// counts for none, as only an answer ends that wait, which may take days: the disk's branch comes back meanwhile.
func (p *pass) unsettle(in *solver.ModInput) {
	for i := range in.Copies {
		if c := &in.Copies[i]; c.Verdict == solver.VerdictThere {
			p.markUnsettled(c.Disk)
		}
	}
}

func (p *pass) markUnsettled(id string) {
	if p.unsettled == nil {
		p.unsettled = map[string]bool{}
	}
	p.unsettled[id] = true
}

// lookAgain looks at a changed copy before anything is read or decided of it: it must still be the file its walk
// found, with the same change time, or it waits for the next pass (specs.md §15.4).
func (p *pass) lookAgain(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow, ctime int64) (*watch.FoundFile, bool, error) {
	handle, err := p.session.Handle(ctx, c.Disk)
	if err != nil || handle == nil {
		return nil, false, err
	}
	place := c.Place(f)
	// The look's time, before the look: a change after it is stamped at it or later (specs.md §9, §15.4).
	stamp := fsx.StampTime()
	st, there, err := handle.StatRoot(place)
	switch {
	case errors.Is(err, ops.ErrDiskLost):
		return nil, false, p.loseRead(ctx, c.Disk, err)
	case err != nil:
		slog.Warn("a copy changed could not be looked at", "disk", c.Disk, "path", place, "error", err)
		return nil, false, nil
	case !there || st.Kind != fsx.KindFile:
		return nil, false, nil
	}
	found, err := watch.FileFrom(place, &st)
	if err != nil || found.CtimeNS != ctime {
		return nil, false, nil //nolint:nilerr // a time no row can hold is a look that says nothing yet
	}
	found.StampNS = stamp
	return &found, true, nil
}

// recordViewTouched records, unread, the changed copies of a file that the view only touched (viewTouchedOnly): what
// a look found of each, its change time and link count, each keeping its verification, which began before that change
// time, so that a mismatch a scrub finds in one later is a conflict, never rot (racy-conflict, specs.md §15.4, §16). It
// says false, recording nothing, unless every changed copy is such.
func (p *pass) recordViewTouched(ctx context.Context, f *catalog.FileRow, in *solver.ModInput, looks map[string]*watch.FoundFile) (bool, error) {
	m := &catalog.Modification{FileID: f.ID, Path: f.Path, Kind: string(solver.ModMetadata), Unread: true}
	for i := range in.Copies {
		mc := &in.Copies[i]
		if !isChanged(mc) {
			continue
		}
		look := looks[mc.Disk]
		only, err := p.viewTouchedOnly(ctx, f, copyOn(f, mc.Disk), mc, look)
		if err != nil || !only {
			return false, err
		}
		m.Changed = append(m.Changed, changedCopy(mc.Disk, look, false))
	}
	if len(m.Changed) == 0 {
		return false, nil
	}
	if p.apply {
		if err := catalog.ApplyModification(ctx, p.db, p.now, m); err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		p.session.MarkChanged()
	}
	p.decided(Decision{Path: f.Path, Kind: string(solver.ModMetadata)})
	return true, nil
}

func (p *pass) recordTouchedBehind(ctx context.Context, f *catalog.FileRow, d *solver.ModDecision, looks map[string]*watch.FoundFile) error {
	m := &catalog.Modification{FileID: f.ID, Path: f.Path, Kind: string(d.Kind), Gone: d.Gone}
	for _, disk := range d.Touched {
		m.Touched = append(m.Touched, changedCopy(disk, looks[disk], false))
	}
	if p.apply {
		if err := catalog.ApplyModification(ctx, p.db, p.now, m); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		p.session.MarkChanged()
	} else {
		for _, disk := range d.Gone {
			p.planOf(disk).dropped[f.ID] = true
		}
	}
	p.decided(Decision{Path: f.Path, Kind: string(d.Kind)})
	p.decidedFile(f.ID)
	return nil
}

// viewTouchedOnly says that what a look found changed of a copy is only what operations of the view made that touch
// nothing of its content: a hard link to it, or an extended attribute set on it or removed, done, keyed by its inode
// and journaled since the change time its row holds, with nothing else of the view on its disk at its path, above it,
// or at a name such a link gave it since, a write included; its size, modification time, mode and owner as its row
// says (the maintainer's list of 2026-12-07, item 13: before, such a copy was read whole, twice, as a touch is).
func (p *pass) viewTouchedOnly(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow, mc *solver.ModCopy, look *watch.FoundFile) (bool, error) {
	if mc.Verdict != solver.VerdictEdited || !changedAlone(c, look) {
		return false, nil
	}
	journal, err := catalog.ViewOpsOnSince(ctx, p.db, c.Disk, c.CtimeNS.Int64)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return touchedAlone(journal, c.Place(f), c.FileKey.String), nil
}

// changedAlone says that a look found of a copy what its row says, but a later change time, and what moves with it
// alone: its link count, its inode's attributes. A row that does not say one of those, as one recorded before modes
// were, gives no mode or owner to compare, and no change time or size or modification time to bound it by: such a copy
// is read.
func changedAlone(c *catalog.CopyRow, look *watch.FoundFile) bool {
	return c.CtimeNS.Valid && look.CtimeNS > c.CtimeNS.Int64 && c.Size.Valid && look.Size == c.Size.Int64 &&
		c.MtimeNS.Valid && look.MtimeNS == c.MtimeNS.Int64 && (!c.Mode.Valid || look.Mode == c.Mode.Int64) &&
		(!c.UID.Valid || int64(look.UID) == c.UID.Int64) && (!c.GID.Valid || int64(look.GID) == c.GID.Int64)
}

// touchedAlone says that a journal of the view's operations on a disk since a copy's row holds an operation at its
// place, and that each of them at that place, above it, or at a name a link gave it since, is a hard link from one of
// those names or an extended attribute's change at one, done and keyed by the copy's inode.
func touchedAlone(journal []catalog.ViewOp, place, key string) bool {
	names := []string{place}
	touched := false
	for i := range journal {
		w := &journal[i]
		touches := slices.ContainsFunc([]string{w.Path, w.Path2}, func(path string) bool {
			return path != "" && slices.ContainsFunc(names, func(name string) bool { return isAtOrBelow(name, path) })
		})
		if !touches {
			continue
		}
		keyed := w.State == catalog.OpDone && !w.Folder && key != "" && w.FileKey == key && slices.Contains(names, w.Path)
		switch {
		case keyed && w.Kind == catalog.ViewLink:
			names = append(names, w.Path2)
		case keyed && w.Kind == catalog.ViewXattr:
		default:
			return false
		}
		touched = true
	}
	return touched
}

// readGot is what a read of a copy for a modification gave.
type readGot int

const (
	// readNothing is a read that gives nothing to decide on: the copy is gone, or moved, or its disk is lost.
	readNothing readGot = iota
	// readWhole is a copy read to its end, with its hashes.
	readWhole
	// readBad is a copy a part of which cannot be read, on a disk that confirms: the copy's fault, not its disk's.
	readBad
)

// partLeft is what a part of a copy that could not be read leaves.
type partLeft int

const (
	// partFailed is a read that says nothing of the copy and stops its disk, as any read that failed did.
	partFailed partLeft = iota
	// partAgain is a part to read once more, past the page cache.
	partAgain
	// partAway is a part there is nothing to decide from: its disk no longer confirms, and is lost, or its copy moved
	// since its read began.
	partAway
	// partBad is a part that cannot be read again, on a disk that confirms again: the copy's fault.
	partBad
)

// partReader reads a copy from its start, by position, as HashReader asks: a part that cannot be read is asked of
// unread, with how many times it was read again, and read once more when that says so.
type partReader struct {
	file   fsx.File
	off    int64
	unread func(try int, cause error) bool
}

func (r *partReader) Read(b []byte) (int, error) {
	n, err := r.file.ReadAt(b, r.off)
	for try := 0; err != nil && !errors.Is(err, io.EOF) && r.unread(try, err); try++ {
		n, err = r.file.ReadAt(b, r.off)
	}
	r.off += int64(n)
	return n, err //nolint:wrapcheck // the caller says which copy, and io.EOF goes as a reader gives it
}

// sameRead says that a file is still what its read opened: its size, its modification time and its change time.
func sameRead(opened, now *fsx.Stat) bool {
	return now.Size == opened.Size && now.Mtime == opened.Mtime && now.Ctime == opened.Ctime
}

// unreadPart says what a part of a copy that a read for a modification could not read leaves, at its first read and
// at the one after (try 1), as the reads for the hashes and the scrub say it (specs.md §15.4, §15.10, §16; invariant
// 4): its disk's fault unless the disk confirms right after, which a disk that does not is lost for; then a part to
// read once more, past the cache, while the copy is still what it was when its read began, as a cable or a
// controller fails a read once; and the copy's own fault when that read fails too, on a disk that confirms again.
// An error that is no I/O error, a look at the file that fails and a cache that cannot be dropped stop the disk, as
// they did. Taken for the disk's, one sector that cannot be read under a changed copy sent its disk out of the pass
// at each pass, with every change on it, and its file was never named. The error it gives is the catalog's, which
// stops the pass.
func (p *pass) unreadPart(ctx context.Context, disk, place string, file fsx.File, opened *fsx.Stat, try int, cause error) (partLeft, error) {
	if !fsx.IsDiskLost(cause) {
		return partFailed, nil
	}
	confirmed, err := p.session.Confirms(ctx, disk, cause)
	switch {
	case err != nil:
		return partAway, fmt.Errorf("%w", err)
	case !confirmed:
		return partAway, nil
	case try > 0:
		slog.Warn("a part of a copy cannot be read, on a disk that confirms", "disk", disk, "path", place, "error", cause)
		return partBad, nil
	}
	now, err := file.Info()
	switch {
	case err != nil:
		slog.Warn("a copy whose read failed cannot be looked at", "disk", disk, "path", place, "error", err)
		return partFailed, nil
	case !sameRead(opened, &now):
		return partAway, nil
	}
	if err := file.DropCache(); err != nil {
		slog.Warn("the cache of a copy whose read failed cannot be dropped", "disk", disk, "path", place, "error", err)
		return partFailed, nil
	}
	slog.Warn("a part of a copy could not be read: it is read once more, past the cache", "disk", disk, "path", place, "error", cause)
	return partAgain, nil
}

// unreadReference records the copy a changed one was to be compared with, of a file no read hashed yet, a part of
// which cannot be read on a disk that confirms, as a read for the hashes records it (specs.md §15.4, §15.10): corrupt,
// and its file with it, its event first, as nothing but that read says what it holds. Nothing is decided of the
// changed copy, as a corrupt file changes nothing: the scrub or a repair that takes the corrupt copy again settles
// both (specs.md §16.1). A dry run records nothing.
func (p *pass) unreadReference(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow) error {
	place := c.Place(f)
	slog.Warn("a copy a changed one is compared with cannot be read, on a disk that confirms: it is corrupt", "disk", c.Disk, "path", place)
	if !p.apply {
		return nil
	}
	if err := catalog.MarkCopyCorrupt(ctx, p.db, f.ID, c.Disk, place, p.now); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.session.MarkChanged()
	p.out.FoundCorrupt = true
	return nil
}

// readForModify reads a copy to its end, as one read gives both hashes (specs.md §15.4, §16): a changed copy as its
// look found it, any other as its row says. It says readNothing when that gives nothing to decide on, and readBad of
// a copy a part of which cannot be read on a disk that confirms (unreadPart).
func (p *pass) readForModify(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow, look *watch.FoundFile) ([]byte, []byte, readGot, error) {
	handle, err := p.session.Handle(ctx, c.Disk)
	if err != nil || handle == nil {
		return nil, nil, readNothing, err
	}
	place := c.Place(f)
	known := catalog.KnownCopy{Path: place, FilePath: f.Path, FileID: f.ID, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, FileKey: c.FileKey}
	if look != nil {
		known.Size = sql.NullInt64{Int64: look.Size, Valid: true}
		known.MtimeNS = sql.NullInt64{Int64: look.MtimeNS, Valid: true}
		known.CtimeNS = sql.NullInt64{Int64: look.CtimeNS, Valid: true}
		known.FileKey = sql.NullString{String: look.FileKey, Valid: true}
	}
	file, opened, err := handle.OpenSource(place, &known)
	switch {
	case errors.Is(err, ops.ErrGone):
		return nil, nil, readNothing, nil
	case errors.Is(err, ops.ErrDiskLost):
		return nil, nil, readNothing, p.loseRead(ctx, c.Disk, err)
	case err != nil:
		slog.Warn("a copy could not be read", "disk", c.Disk, "path", place, "error", err)
		return nil, nil, readNothing, nil
	}
	// A file only read, whose close failing changes nothing that was read from it.
	defer func() { _ = file.Close() }()
	if restore, err := fsx.LowIOPriority(); err != nil {
		slog.Warn("a read runs at the disk's normal I/O priority", "error", err)
	} else {
		defer restore()
	}
	// What the last part that could not be read leaves, and the error that stops the pass.
	left, stop := partFailed, error(nil)
	reader := &partReader{file: file, unread: func(try int, cause error) bool {
		left, stop = p.unreadPart(ctx, c.Disk, place, file, &opened, try, cause)
		return left == partAgain
	}}
	sum, list, err := integrity.HashReader(ctx, reader)
	switch {
	case ctx.Err() != nil:
		return nil, nil, readNothing, fmt.Errorf("modify: %w", ctx.Err())
	case err != nil && left == partBad:
		return nil, nil, readBad, nil
	case err != nil && left == partAway:
		return nil, nil, readNothing, stop
	case err != nil:
		return nil, nil, readNothing, p.loseRead(ctx, c.Disk, err)
	}
	after, err := file.Info()
	if err != nil {
		return nil, nil, readNothing, p.loseRead(ctx, c.Disk, err)
	}
	// Moved during the read: still being written, and the next pass reads it again.
	if !sameRead(&opened, &after) {
		return nil, nil, readNothing, nil
	}
	return sum[:], list, readWhole, nil
}

// loseRead records that a disk failed a read, as a scan does: the pass ends partial (specs.md §15.4, §15.10).
func (p *pass) loseRead(ctx context.Context, disk string, why error) error {
	if err := p.session.Lose(ctx, disk, why); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// applyModification records what was decided, or with a dry run says what it would do.
func (p *pass) applyModification(ctx context.Context, f *catalog.FileRow, in *solver.ModInput, d *solver.ModDecision, looks map[string]*watch.FoundFile, chunks map[string][]byte, answered bool) error {
	stale, src := d.Stale, d.Changed[0]
	if d.Kind == solver.ModMetadata {
		plan, err := p.metadataPlan(f, in, d.Touched, looks)
		if err != nil {
			return err
		}
		stale, src = plan.Stale, plan.Source()
		// The mode and the time go to each copy first: a decision recorded before would read, after a crash, as one
		// that was already there (specs.md §15.4).
		applied, err := p.applyMetadata(ctx, f, in, &plan, looks)
		if err != nil || !applied {
			p.decided(Decision{Path: f.Path, Kind: string(d.Kind)})
			return err
		}
	}
	if !p.apply {
		for _, disk := range d.Gone {
			p.planOf(disk).dropped[f.ID] = true
		}
		switch d.Kind {
		case solver.ModModified:
			p.jobsDropped[f.ID] = true
			p.planOverwrites(f, stale, src)
		case solver.ModMetadata:
			// A copy replaced, even by the same content, drops every queued trash job of the file in a real pass, as
			// catalog.applyMetadata does (metadata-drops): a deletion's goes unreported, and a stale copy's own comes
			// back in that pass (catalog.StaleWithoutJob), as a decision that drops them all has it.
			if replacedIn(in, d.Changed) {
				p.jobsDropped[f.ID] = true
				p.requeued[f.ID] = true
			}
			p.planOverwrites(f, stale, src)
		case solver.ModConflict, solver.ModNone, solver.ModWait, solver.ModRead:
		}
		p.decided(Decision{Path: f.Path, Kind: string(d.Kind)})
		return nil
	}
	size := f.Size
	m := &catalog.Modification{
		FileID: f.ID, Path: f.Path, Kind: string(d.Kind), Stale: stale, Gone: d.Gone, Src: src, Hash: d.Hash, Reference: d.Reference,
		Priority: int64(p.config.Policy(f.Path, &size).Priority), Answered: answered,
	}
	if d.Hash != nil {
		m.Chunks = chunks[d.Changed[0]]
	}
	for _, disk := range d.Changed {
		m.Changed = append(m.Changed, changedCopy(disk, looks[disk], replacedOn(in, disk)))
	}
	for _, disk := range d.Touched {
		m.Touched = append(m.Touched, changedCopy(disk, looks[disk], false))
	}
	if err := catalog.ApplyModification(ctx, p.db, p.now, m); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.session.MarkChanged()
	p.machine.Checkpoint("modified")
	p.decided(Decision{Path: f.Path, Kind: string(d.Kind)})
	return nil
}

// replacedOn says that the changed copy a decision takes in on a disk was replaced, another file at its name.
func replacedOn(in *solver.ModInput, disk string) bool {
	at := slices.IndexFunc(in.Copies, func(c solver.ModCopy) bool { return c.Disk == disk })
	return in.Copies[at].Verdict == solver.VerdictReplaced
}

// replacedIn says that a changed copy a decision takes in was replaced: a metadata decision then drops every queued
// trash job of the file (catalog.applyMetadata).
func replacedIn(in *solver.ModInput, changed []string) bool {
	return slices.ContainsFunc(changed, func(disk string) bool { return replacedOn(in, disk) })
}

// changedCopy is what a look before its read found of a changed copy, as a modification records it.
func (p *pass) markOnlyTouched(f *catalog.FileRow, in *solver.ModInput, looks map[string]*watch.FoundFile) {
	for i := range in.Copies {
		mc := &in.Copies[i]
		row, look := copyOn(f, mc.Disk), looks[mc.Disk]
		if look == nil || mc.State != solver.CopyStale || mc.StaleMetadata || mc.Verdict != solver.VerdictEdited || !row.Size.Valid || look.Size != row.Size.Int64 {
			continue
		}
		mc.OnlyTouched = slices.ContainsFunc(in.Copies, func(o solver.ModCopy) bool {
			with := looks[o.Disk]
			if solver.InSyncThere(&o) {
				with = asItsRow(copyOn(f, o.Disk))
			}
			if with == nil || o.State == solver.CopyStale {
				return false
			}
			if mc.MtimeMoved {
				return solver.SameTime(look.MtimeNS, with.MtimeNS, solver.Coarser(p.session.TimePrecision(mc.Disk), p.session.TimePrecision(o.Disk)))
			}
			return givenModeOrOwner(row, look) && look.Mode == with.Mode && look.UID == with.UID && look.GID == with.GID
		})
	}
}

func asItsRow(row *catalog.CopyRow) *watch.FoundFile {
	if !row.MtimeNS.Valid || !row.Mode.Valid || !row.UID.Valid || !row.GID.Valid {
		return nil
	}
	return &watch.FoundFile{MtimeNS: row.MtimeNS.Int64, Mode: row.Mode.Int64, UID: uint32(row.UID.Int64), GID: uint32(row.GID.Int64)}
}

func givenModeOrOwner(row *catalog.CopyRow, look *watch.FoundFile) bool {
	return row.Mode.Valid && row.Mode.Int64 != look.Mode ||
		row.UID.Valid && row.GID.Valid && (row.UID.Int64 != int64(look.UID) || row.GID.Int64 != int64(look.GID))
}

func changedCopy(disk string, look *watch.FoundFile, replaced bool) catalog.ChangedCopy {
	changed := catalog.ChangedCopy{
		Disk: disk, FileKey: look.FileKey, Nlink: look.Nlink, Size: look.Size, MtimeNS: look.MtimeNS, CtimeNS: look.CtimeNS,
		Mode: look.Mode, UID: look.UID, GID: look.GID, Replaced: replaced, StampNS: look.StampNS,
	}
	if look.BtimeNS != nil {
		changed.BtimeNS = sql.NullInt64{Int64: *look.BtimeNS, Valid: true}
	}
	return changed
}

// planOverwrites says what a modification would send to the trash, as a dry run records nothing: each stale copy that
// holds a file gets a job (specs.md §15.4).
func (p *pass) planOverwrites(f *catalog.FileRow, stale []string, src string) {
	held := p.trashOutcome(src) == OutcomeHeld
	for _, disk := range stale {
		if c := copyOn(f, disk); c.FileKey.Valid {
			plan := p.planOf(disk)
			plan.overwrites = append(plan.overwrites, overwrite{place: c.Place(f), held: held, left: p.leftAsItIs(disk, c.Place(f))})
		}
	}
}

// overwrite is a trash job a dry run's modification would queue: a whole Operation for each, in a dry run where
// every file changed, came close to the memory of specs.md §26.
type overwrite struct {
	place string
	held  bool
	// left says that the copy is left as it is, at a wildcard name on the type ntfs: its name refused (specs.md §15.8).
	left bool
}

func (o *overwrite) operation(disk string, unavailable bool) Operation {
	op := Operation{Disk: disk, Kind: KindTrash, Path: o.place, Reason: catalog.ReasonOverwritten, Outcome: OutcomeToTrash}
	switch {
	case o.held:
		op.Outcome = OutcomeHeld
	case o.left:
		op.Outcome = trash.OutcomeNameRefused
	case unavailable:
		op.Outcome = OutcomeUnavailable
	}
	return op
}

// ReadChanged decides the files a pass left to read, in their order, until the time until, and gives those it had no
// time for (specs.md §15.4, §15.13). Each is decided as a pass decides it: its copies looked at again, the changed ones
// read, with what they are compared with, the mass-modification guard asked, the decision recorded, and a change of
// metadata applied to the other copies. The copies it makes stale are for the pass that follows: it runs no job.
func ReadChanged(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, sink Sink, pending []PendingRead, until int64) (out *Outcome, left []PendingRead, err error) {
	p := newPass(db, c, m, true, sink, nil)
	if err := p.readSettings(); err != nil {
		return nil, nil, err
	}
	session, err := trash.Open(ctx, db, c, m, true)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	defer session.Close()
	p.session = session
	p.readClock()
	planned, err := catalog.PlannedOps(ctx, db)
	if err != nil {
		return nil, nil, fmt.Errorf("catalog: %w", err)
	}
	for i := range c.Disks {
		d := &c.Disks[i]
		if d.State == config.DiskFailed {
			continue
		}
		if p.rows[d.ID], err = catalog.CopyCount(ctx, db, d.ID); err != nil {
			return nil, nil, fmt.Errorf("catalog: %w", err)
		}
		p.planned[d.ID] = catalog.PlannedNamesOn(planned, d.ID)
	}
	if err := p.readModifyGuards(ctx); err != nil {
		return nil, nil, err
	}
	finder, err := catalog.NewFileFinder(ctx, db)
	if err != nil {
		return nil, nil, fmt.Errorf("catalog: %w", err)
	}
	defer func() {
		if closeErr := finder.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("catalog: %w", closeErr))
		}
	}()
	positions, err := p.positions(ctx)
	if err != nil {
		return nil, nil, err
	}
	states, err := p.diskStates(ctx)
	if err != nil {
		return nil, nil, err
	}
	left = pending
	for len(left) > 0 && m.Now() < until {
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("modify: %w", err)
		}
		next := left[0]
		left = left[1:]
		if next.Unread {
			p.unread = []int64{next.FileID}
			if err := p.readUnread(ctx); err != nil {
				return nil, nil, err
			}
			continue
		}
		p.takenUnder = next.AnswerID
		if err := p.lookAtFile(ctx, finder, next.FileID); err != nil {
			return nil, nil, err
		}
		if err := p.modifyFile(ctx, finder, next.FileID, positions, states); err != nil {
			return nil, nil, err
		}
		if p.sinkErr != nil {
			return nil, nil, p.sinkErr
		}
	}
	if err := p.sortGuards(ctx); err != nil {
		return nil, nil, err
	}
	p.listMetaOps()
	if p.sinkErr != nil {
		return nil, nil, p.sinkErr
	}
	if err := session.Finish(ctx); err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	p.out.Waiting, p.out.NextDue = p.copiesWaiting, p.copiesDue
	p.out.Partial = p.out.Partial || session.Lost()
	return p.out, left, nil
}

// lookAtFile looks at each copy of a file where it sits, as a walk would, for a slice of reads: what a pass found of
// it may be hours old by the time its slice comes. A copy that is no longer at its name is gone, as far as this look
// can tell, which leaves its file to the next pass; so does a copy this slice cannot get to. A file the view replaced since, a
// version it put there before still on another disk, is not looked at: the next pass sends that one to the trash first
// (sendReplaced).
func (p *pass) lookAtFile(ctx context.Context, finder *catalog.FileFinder, id int64) error {
	clear(p.seen)
	clear(p.walked)
	f, err := finder.ByID(ctx, id)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if f == nil {
		return nil
	}
	open, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	left, err := replacementsOf(ctx, p.db, open, p.takenOut, p.takenOut)
	if err != nil {
		return err
	}
	standing := standingOps(open, left)
	elsewhere, err := p.replacedElsewhere(ctx, standing)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(replacedVersions(standing, elsewhere), func(l *viewVersion) bool {
		return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == l.disk && c.Place(f) == l.name })
	}) {
		return nil
	}
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.State == string(solver.CopyPending) {
			continue
		}
		handle, err := p.session.Handle(ctx, c.Disk)
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		if handle == nil {
			continue
		}
		place := c.Place(f)
		seen := watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictUnknown}
		st, there, err := handle.StatRoot(place)
		switch {
		case errors.Is(err, ops.ErrDiskLost):
			if err := p.loseRead(ctx, c.Disk, err); err != nil {
				return err
			}
			continue
		case err != nil:
			slog.Warn("a copy could not be looked at", "disk", c.Disk, "path", place, "error", err)
		case !there:
			seen.Verdict = solver.VerdictGone
		case st.Kind != fsx.KindFile:
			seen.Verdict = solver.VerdictReplaced
		default:
			found, err := watch.FileFrom(place, &st)
			if err != nil {
				break
			}
			known := catalog.KnownCopy{Path: place, FilePath: f.Path, FileID: f.ID, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, BtimeNS: c.BtimeNS, FileKey: c.FileKey}
			look := watch.FoundLook(&found)
			seen.Verdict, _ = solver.VerdictOf(&solver.VerdictInput{Row: watch.RowLook(&known), AtName: &look})
			seen.CtimeNS, seen.Nlink, seen.Regular = found.CtimeNS, found.Nlink, true
		}
		p.walked[c.Disk] = true
		if seen.Verdict != solver.VerdictThere {
			p.seen[c.Disk] = []watch.CopySeen{seen}
		}
	}
	return nil
}
