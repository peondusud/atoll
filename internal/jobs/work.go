package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

// renamesPerRead is how many waiting renames a round reads at a time.
const renamesPerRead = 1000

// errLook marks a look at a disk that failed, as against a failure of the catalog.
var errLook = errors.New("a look at the disk failed")

// work runs what is pending on each disk, by position.
func (p *pass) work(ctx context.Context) error {
	p.listMetaOps()
	for i := range p.config.Disks {
		d := &p.config.Disks[i]
		if !p.apply {
			if err := p.listWork(ctx, d); err != nil {
				return err
			}
			continue
		}
		if p.spared[d.ID] {
			// A disk spared is opened, which confirms it and wakes it, only for work that waits for it (specs.md §15.13).
			idle, err := p.idle(ctx, d.ID)
			if err != nil {
				return err
			}
			if idle {
				continue
			}
		}
		if !p.session.Writable(d.ID) {
			if err := p.reportUnavailable(ctx, d.ID); err != nil {
				return err
			}
			continue
		}
		handle, err := p.session.Handle(ctx, d.ID)
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		if handle == nil || !p.session.Writable(d.ID) {
			if err := p.reportUnavailable(ctx, d.ID); err != nil {
				return err
			}
			continue
		}
		if err := p.workOn(ctx, d, handle); err != nil {
			return err
		}
	}
	return nil
}

// idle says that no work of a pass waits for a disk: no folder to rename, no copy behind its file's name, nothing to
// send to the trash.
func (p *pass) idle(ctx context.Context, id string) (bool, error) {
	folders, err := catalog.FolderJobs(ctx, p.db, id)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	renames, err := catalog.PendingRenames(ctx, p.db, id, "", 1)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	trashJobs, err := catalog.TrashJobs(ctx, p.db, id)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return len(folders)+len(renames)+len(trashJobs) == 0, nil
}

func (p *pass) workOn(ctx context.Context, d *config.Disk, handle *ops.Disk) error {
	if err := p.runFolderJobs(ctx, d, handle); err != nil {
		return err
	}
	if err := p.backRenames(ctx, d, handle); err != nil {
		return err
	}
	if err := p.pastRenames(ctx, d, handle); err != nil {
		return err
	}
	refused, err := p.runRenames(ctx, d, handle)
	if err != nil {
		return err
	}
	if err := p.wantTrash(ctx, d, refused); err != nil {
		return err
	}
	return p.runTrashJobs(ctx, d)
}

// reportUnavailable lists what waits for a disk that cannot be written to, but one failed. A job the guard holds is
// held whatever its disk says.
func (p *pass) reportUnavailable(ctx context.Context, id string) error {
	if !p.failed(id) {
		if err := p.reportRenamesUnavailable(ctx, id); err != nil {
			return err
		}
	}
	jobs, err := catalog.TrashJobs(ctx, p.db, id)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return p.reportJobsUnavailable(ctx, id, jobs)
}

func (p *pass) reportRenamesUnavailable(ctx context.Context, id string) error {
	folders, err := catalog.FolderJobs(ctx, p.db, id)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	slices.SortFunc(folders, func(a, b catalog.FolderJob) int { return strings.Compare(a.From, b.From) })
	p.reportFoldersUnavailable(id, folders)
	return eachPending(ctx, p.db, id, func(rows []catalog.RenameRow) error {
		for i := range rows {
			p.record(Operation{Disk: id, Kind: KindRename, Path: rows[i].Place, To: rows[i].Target, Outcome: OutcomeUnavailable})
		}
		return nil
	})
}

func (p *pass) reportJobsUnavailable(ctx context.Context, id string, jobs []catalog.TrashJob) error {
	for i := range jobs {
		if jobs[i].State == catalog.JobCanceled {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, jobs[i].FileID)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if f == nil || !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == id }) {
			continue
		}
		outcome := OutcomeUnavailable
		if g := p.guards[jobs[i].Src]; g != nil && g.tripped {
			outcome = OutcomeHeld
		}
		if outcome == OutcomeUnavailable && p.failed(id) {
			continue
		}
		p.record(Operation{Disk: id, Kind: KindTrash, Path: copyOn(f, id).Place(f), Reason: jobs[i].Reason, Outcome: outcome})
	}
	return nil
}

func (p *pass) reportFoldersUnavailable(id string, folders []catalog.FolderJob) {
	for i := range folders {
		p.record(Operation{Disk: id, Kind: KindFolder, Path: folders[i].From, To: folders[i].To, Outcome: OutcomeUnavailable})
	}
}

func eachPending(ctx context.Context, db *sql.DB, disk string, fn func([]catalog.RenameRow) error) error {
	after := ""
	for {
		rows, err := catalog.PendingRenames(ctx, db, disk, after, renamesPerRead)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		last := rows[len(rows)-1].Place
		if err := fn(rows); err != nil {
			return err
		}
		after = last
	}
}

// runFolderJobs carries out the folders renamed on other disks, each as one operation when it can be
// (specs.md §15.12). A job that cannot run goes, and the copies follow one by one.
func (p *pass) runFolderJobs(ctx context.Context, d *config.Disk, handle *ops.Disk) error {
	list, err := catalog.FolderJobs(ctx, p.db, d.ID)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	slices.SortFunc(list, func(a, b catalog.FolderJob) int { return strings.Compare(a.From, b.From) })
	ordered, cycle := folderOrder(list)
	for i := range cycle {
		if err := catalog.DropJob(ctx, p.db, cycle[i].ID); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
	}
	var kept []catalog.FolderJob
	for i := range ordered {
		job := &ordered[i]
		// What it asks of a job that stays for now, it waits for with it.
		if waitsForAny(kept, job) {
			kept = append(kept, *job)
			continue
		}
		if err := p.runFolderJob(ctx, d, handle, job); err != nil {
			return err
		}
		if !p.session.Writable(d.ID) {
			p.reportFoldersUnavailable(d.ID, ordered[i+1:])
			return nil
		}
		queued, err := catalog.FolderJobs(ctx, p.db, d.ID)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if slices.ContainsFunc(queued, func(q catalog.FolderJob) bool { return q.ID == job.ID }) {
			kept = append(kept, *job)
		}
	}
	return nil
}

// folderOrder puts a job after any other it waits for. No order helps jobs in a cycle, as three renames can leave, or
// a job a further rename left landing below its own old name, which no operation can do: the first of those goes, and
// its copies follow one by one. One only leading into a cycle is not in it, and runs once that is broken.
func folderOrder(list []catalog.FolderJob) (ordered, cycle []catalog.FolderJob) {
	rest := slices.Clone(list)
	for len(rest) > 0 {
		at := slices.IndexFunc(rest, func(j catalog.FolderJob) bool { return !waitsForAny(rest, &j) })
		if at < 0 {
			at = slices.IndexFunc(rest, func(j catalog.FolderJob) bool { return reachesItself(rest, &j) })
			cycle = append(cycle, rest[at])
			rest = slices.Delete(rest, at, at+1)
			continue
		}
		ordered = append(ordered, rest[at])
		rest = slices.Delete(rest, at, at+1)
	}
	return ordered, cycle
}

// reachesItself says that following what a job waits for, and what that waits for, leads back to it. With every job of
// a list waiting for another, the list being finite, at least one does.
func reachesItself(jobs []catalog.FolderJob, j *catalog.FolderJob) bool {
	seen := map[catalog.FolderJob]bool{}
	next := []catalog.FolderJob{*j}
	for len(next) > 0 {
		from := next[0]
		next = next[1:]
		for _, k := range jobs {
			if !waitsFor(&from, &k) {
				continue
			}
			if k == *j {
				return true
			}
			if !seen[k] {
				seen[k] = true
				next = append(next, k)
			}
		}
	}
	return false
}

// waitsForAny says that a job goes after another of those given.
func waitsForAny(jobs []catalog.FolderJob, j *catalog.FolderJob) bool {
	return slices.ContainsFunc(jobs, func(k catalog.FolderJob) bool { return waitsFor(j, &k) })
}

// waitsFor says that a job goes after another. Run first, it would land in that one's old folder and be carried by
// its operation, which its look would then read as a user's rename; or it would make that one's new name, which would
// then find it there and go; or it would carry that one's old folder away, and that one would find nothing. That last
// gives way to the other two, as no order spares them both.
func waitsFor(j, k *catalog.FolderJob) bool {
	if isAtOrBelow(j.To, k.From) || strings.HasPrefix(j.To, k.To+"/") {
		return true
	}
	return strings.HasPrefix(k.From, j.From+"/") && !isAtOrBelow(k.To, j.From) && !strings.HasPrefix(k.To, j.To+"/")
}

func isAtOrBelow(path, folder string) bool {
	return path == folder || strings.HasPrefix(path, folder+"/")
}

// keyedElsewhere says that the folder's rename of the view a folder's job carries out, the last one from the job's old
// name to its new, done, taken in or not, keyed on a disk another folder than the one a look found there, or, on a
// holder it never keyed of a rename that keyed another, that the folder was born after the rename was journaled; and
// that no folder Atoll made there itself is that one (catalog.ViewFolderKey, catalog.ViewFolderUnkeyedSince,
// catalog.OwnFolder).
func (p *pass) keyedElsewhere(ctx context.Context, disk string, job *catalog.FolderJob, from *fsx.Stat) (bool, error) {
	ino := strconv.FormatUint(from.Ino, 10)
	key, at, err := catalog.ViewFolderKey(ctx, p.db, disk, job.From, job.To)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if isFolder(from, key, at) {
		return false, nil
	}
	if key == "" {
		since, unkeyed, err := catalog.ViewFolderUnkeyedSince(ctx, p.db, disk, job.From, job.To)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if !unkeyed || !bornAfter(from, since) {
			return false, nil
		}
	}
	ownKey, own, err := catalog.OwnFolder(ctx, p.db, disk, job.From)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return !own || ownKey != ino, nil
}

// folderReady says whether a folder can be renamed as one operation, and what it is.
func (p *pass) folderReady(ctx context.Context, d *config.Disk, handle *ops.Disk, job *catalog.FolderJob) (bool, fsx.Stat, error) {
	from, there, err := handle.StatRoot(job.From)
	if err != nil {
		return false, from, fmt.Errorf("%w: %w", errLook, err)
	}
	if !there || from.Kind != fsx.KindDir {
		return false, from, nil
	}
	// The folder this disk's last walk found at that name, by its inode: another one, as a folder a program made there
	// since, which a job's rename put back at its old name leaves when a stop came before the job went, is not the job's
	// to carry, and the copies follow one by one (specs.md §15.12; conformance/models/README.md, flaw 14).
	known, records, err := p.entryRecords(ctx, d.ID, job.From, &from)
	if err != nil {
		return false, from, err
	}
	if known != "" && !records {
		return false, from, nil
	}
	// A pass's rename that follows a folder past a folder's rename of the view takes only the folder that rename keyed
	// for its disk (pastRenames), born no later than that rename was journaled (isFolder).
	if job.Past && !isFolder(&from, job.Key, job.At) {
		return false, from, nil
	}
	// Any other, on a holder the folder's rename of the view it carries out keyed, only the folder it keyed there, or
	// one Atoll made there itself, as this look finds it: another one is a user's, made since, which stays where they
	// made it, even one the disk's last walk recorded there, as for a job queued while that disk was away (specs.md
	// §21.2; conformance/models/README.md, flaw 48, the maintainer's remedy of 2026-12-06, "keyed-rename"). On a holder
	// with no key, of a rename that keyed another, a folder born after the rename was journaled is a user's, made since,
	// as madeOn reads it (flaw 47, the maintainer's remedy of 2026-12-06, "born-after").
	if !job.Past {
		keyed, err := p.keyedElsewhere(ctx, d.ID, job, &from)
		if err != nil || keyed {
			return false, from, err
		}
	}
	// A folder left as it is, at or to a wildcard name on the type ntfs, cannot go as one operation: its copies follow
	// one by one, each left as it is (specs.md §15.8).
	if p.leftAsItIs(d.ID, job.From, job.To) {
		return false, from, nil
	}
	// Before any look at that name: a driver can answer one with an error, which says nothing of the disk.
	refused, err := refusal(ctx, p.db, d, job.To, job.From)
	if err != nil {
		return false, from, err
	}
	if refused {
		return false, from, nil
	}
	to, there, err := handle.StatRoot(job.To)
	if err != nil {
		return false, from, fmt.Errorf("%w: %w", errLook, err)
	}
	if there {
		// The folder a removal of the view keyed there and left goes first, alone (leftGoesFirst, "left-first"); in a
		// run that may not write, it stays, and the job is listed as one whose copies follow one by one.
		if gone, err := p.leftGoesFirst(ctx, d.ID, job.To, &to); err != nil || !gone {
			return false, from, err
		}
	}
	taken, _, err := handle.LookAt(job.To, job.From)
	switch {
	case errors.Is(err, ops.ErrNameRefused):
		// A short name of another entry on the way: the copies follow one by one, and each is refused.
		return false, from, nil //nolint:nilerr // a name refused is this job's answer
	case err != nil:
		return false, from, fmt.Errorf("%w: %w", errLook, err)
	case taken:
		return false, from, nil
	}
	fit, err := p.fitsBelow(ctx, d, job)
	if err != nil || !fit {
		return false, from, err
	}
	held, err := p.landsBadly(ctx, d, job)
	if err != nil {
		return false, from, err
	}
	return !held, from, nil
}

// landsBadly says that the operation would carry a copy at its own file's path past what its branch can reach,
// or onto a name another file holds, where its row would then say nothing true: that copy was told to stay.
func (p *pass) landsBadly(ctx context.Context, d *config.Disk, job *catalog.FolderJob) (bool, error) {
	paths, err := catalog.AtOwnPathBelow(ctx, p.db, d.ID, job.From)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	for _, path := range paths {
		target := job.To + strings.TrimPrefix(path, job.From)
		// Its branch only: a name that disk already holds, it can hold.
		fits, err := names.FitsBranch(d.Mount, d.Root, target)
		if err != nil {
			return false, fmt.Errorf("%w", err)
		}
		if !fits {
			return true, nil
		}
		held, err := catalog.PathHeld(ctx, p.db, target)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if held {
			return true, nil
		}
	}
	return false, nil
}

func (p *pass) runFolderJob(ctx context.Context, d *config.Disk, handle *ops.Disk, job *catalog.FolderJob) error {
	drop := func() error {
		if err := catalog.DropJob(ctx, p.db, job.ID); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		return nil
	}
	failed := func(err error) error {
		if errors.Is(err, ops.ErrDiskLost) {
			p.record(Operation{Disk: d.ID, Kind: KindFolder, Path: job.From, To: job.To, Outcome: OutcomeUnavailable})
			return p.lose(ctx, d.ID, err)
		}
		slog.Warn("a folder cannot be renamed", "disk", d.ID, "error", err)
		p.record(Operation{Disk: d.ID, Kind: KindFolder, Path: job.From, To: job.To, Outcome: trash.OutcomeIOError})
		return nil
	}
	ready, from, err := p.folderReady(ctx, d, handle, job)
	switch {
	case errors.Is(err, errLook):
		return failed(err)
	case err != nil:
		return err
	case !ready:
		return drop()
	}
	if err := p.makeParents(ctx, d, handle, job.To, job.From, 0); err != nil {
		switch {
		case errors.Is(err, ops.ErrNameRefused):
			return drop()
		case errors.Is(err, errLook):
			return failed(err)
		}
		return err
	}
	// A job that meets an operation of the view no pass has taken in, at, below or above its names, but the very rename
	// it carries out once done, goes, read in the transaction that would journal it: it may have been decided before
	// that operation, and a later pass decides anew from what the disks hold, the copies following one by one meanwhile
	// (specs.md §15.12; conformance/models/README.md, flaw 22, the maintainer's remedy, 2026-11-24; that very rename
	// still under way holds it too, flaw 40, the maintainer's remedy, 2026-12-04). A queued job may carry a folder's
	// rename of the view back, which that rename and its chain do not hold then, when it keyed this disk with this
	// folder, the job carries out no rename of the view of its own, and another holder holds at the job's new name the
	// folder it keyed there, as a user's rename back stands there (carriedBack, backAt; flaw 50, the maintainer's remedy
	// of 2026-12-06, "back-carried").
	op, err := catalog.BeginHeldRename(ctx, p.db, d.ID, job.From, job.To, strconv.FormatUint(from.Ino, 10), p.now, p.folderHold(ctx, d.ID, job))
	switch {
	case errors.Is(err, catalog.ErrViewHolds):
		slog.Info("a folder's job goes: an operation of the view touches its names", "disk", d.ID, "from", job.From, "to", job.To)
		return drop()
	case err != nil:
		return fmt.Errorf("catalog: %w", err)
	}
	var standing []string
	if job.ID != 0 {
		if standing, err = p.standingBelow(ctx, d.ID, job.From); err != nil {
			return err
		}
	}
	p.machine.Checkpoint("journaled")
	if err := handle.RenameFolder(op); err != nil {
		outcome, failed := p.session.AfterFailedMove(ctx, handle, op, err)
		if failed != nil {
			return fmt.Errorf("%w", failed)
		}
		p.record(Operation{Disk: d.ID, Kind: KindFolder, Path: job.From, To: job.To, Outcome: outcome})
		// An error for now keeps the job: each copy below it may read as refused on its own, as a case-only
		// rename does on NTFS, and going one by one would send them to the trash.
		if outcome == trash.OutcomeRenamed || outcome == trash.OutcomeIOError || !p.session.Writable(d.ID) {
			return nil
		}
		return drop()
	}
	if err := catalog.FinishFolderRename(ctx, p.db, op, job.ID, standing...); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.session.MarkChanged()
	p.session.Left(d.ID, job.From)
	p.folderRenames++
	p.record(Operation{Disk: d.ID, Kind: KindFolder, Path: job.From, To: job.To, Outcome: trash.OutcomeRenamed})
	return p.wentUnfollowed(ctx, d.ID, job)
}

func (p *pass) standingBelow(ctx context.Context, disk, folder string) ([]string, error) {
	paths, err := catalog.AtOwnPathBelow(ctx, p.db, disk, folder)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if len(paths) == 0 {
		return nil, nil
	}
	followed := map[string][]catalog.FolderJob{}
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		if followed[id], err = catalog.FolderJobs(ctx, p.db, id); err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
	}
	var standing []string
	for _, path := range paths {
		f, err := catalog.FileAt(ctx, p.db, path)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f != nil && slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
			return c.Disk != disk && c.OldPath == nil && c.State != string(solver.CopyPending) && len(p.unfollowed[c.Disk]) == 0 && !belowAJob(followed[c.Disk], path) &&
				p.verdictOf(f, &c).Verdict == solver.VerdictThere
		}) {
			standing = append(standing, path)
		}
	}
	return standing, nil
}

func (p *pass) wentUnfollowed(ctx context.Context, disk string, job *catalog.FolderJob) error {
	stayed, err := catalog.AtOwnPathBelow(ctx, p.db, disk, job.From)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if len(stayed) > 0 {
		p.unfollowed[disk] = append(p.unfollowed[disk], watch.Named{Path: job.From, Folder: true}, watch.Named{Path: job.To, Folder: true})
	}
	return nil
}

// folderHold says what of the view's journal holds a folder's job on a disk.
func (p *pass) folderHold(ctx context.Context, disk string, job *catalog.FolderJob) *catalog.ViewHold {
	hold := &catalog.ViewHold{Chain: job.Chain, Past: job.Past, Back: !job.Chain && !job.Past}
	if hold.Back {
		hold.BackAt = p.backAt(ctx, disk, job.To)
	}
	return hold
}

// viewHolds says, for a dry run, that a rename waits for an operation of the view, as a pass reads it right before that
// rename: a copy's then stays where it is, with nothing to say, and a folder's job goes, its copies following one by
// one (specs.md §15.12; flaw 109 of conformance/models/README.md, the maintainer's remedy of 2026-12-18, "view asked
// too"). With no operation of the view open when the dry run began, none holds.
func (p *pass) viewHolds(ctx context.Context, disk, from, to, key string, hold *catalog.ViewHold) (bool, error) {
	if len(p.viewOps) == 0 {
		return false, nil
	}
	held, err := catalog.ViewHoldsRename(ctx, p.db, disk, from, to, key, hold)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return held, nil
}

// backAt gives the inode of the folder each disk but this one, walked or spared by the pass, holds at a queued
// folder's job's new name, by disk: a folder's rename of the view the job may carry back is carried only while another
// holder holds there the folder that rename keyed it with, as a user's rename back of it stands there
// (catalog.ViewHold.BackAt; flaw 50, the maintainer's remedy of 2026-12-06, "back-carried", a part the build needed,
// found by TLC on 2026-12-06 in ViewNamesMadePast). A disk whose look fails says nothing there: what it holds is
// unknown, and the rename then holds the job, which goes, a later pass deciding anew.
func (p *pass) backAt(ctx context.Context, disk, path string) map[string]string {
	at := map[string]string{}
	for i := range p.config.Disks {
		other := p.config.Disks[i].ID
		if other == disk {
			continue
		}
		st, found, _, err := p.statLooked(ctx, other, path)
		if err != nil {
			slog.Warn("a folder cannot be looked at", "disk", other, "error", err)
			continue
		}
		if found && st.Kind == fsx.KindDir {
			at[other] = strconv.FormatUint(st.Ino, 10)
		}
	}
	return at
}

func (p *pass) lose(ctx context.Context, id string, why error) error {
	if err := p.session.Lose(ctx, id, why); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

func (p *pass) record(op Operation) {
	p.operated(op)
	switch op.Outcome {
	case trash.OutcomePathTaken:
		p.waits = true
	case trash.OutcomeTrashed, trash.OutcomeRenamed, OutcomeReplicated:
		p.moved = true
		if op.Kind == KindRename && len(p.viewOps) > 0 {
			p.renamedTo[op.Disk+"\x00"+op.To] = true
		}
	case OutcomeHeld:
		p.out.Held = true
	case trash.OutcomeIOError, OutcomeUnavailable:
		p.out.Partial = true
	default:
	}
}

// fitsBelow says that each copy behind below a folder would fit its branch at the folder's new name: only the new
// name is asked about, as a name that disk already holds, it can hold. In a dry run a copy a decision leaves behind
// still reads as at its own path, which landsBadly looks at.
func (p *pass) fitsBelow(ctx context.Context, d *config.Disk, job *catalog.FolderJob) (bool, error) {
	after := job.From + "/"
	for {
		rows, err := catalog.PendingRenames(ctx, p.db, d.ID, after, renamesPerRead)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if len(rows) == 0 {
			return true, nil
		}
		for i := range rows {
			if !strings.HasPrefix(rows[i].Place, job.From+"/") {
				return true, nil
			}
			fits, err := names.FitsBranch(d.Mount, d.Root, job.To+strings.TrimPrefix(rows[i].Place, job.From))
			if err != nil {
				return false, fmt.Errorf("%w", err)
			}
			if !fits {
				return false, nil
			}
		}
		after = rows[len(rows)-1].Place
	}
}

// makeParents makes each missing parent of a path, as an operation of its own, like the same folder on
// the first disk whose copy of that file is at the path, or for a folder that any disk has (specs.md §15.12). from is
// the path the rename leaves, which a case-only rename does not collide with on an NTFS disk (§15.7).
// What the disk says is marked errLook, and what the catalog says is not.
func (p *pass) makeParents(ctx context.Context, d *config.Disk, handle *ops.Disk, path, from string, fileID int64) error {
	_, missing, err := handle.LookAt(path, from)
	if err != nil {
		return fmt.Errorf("%w: %w", errLook, err)
	}
	if len(missing) == 0 {
		return nil
	}
	holders, err := p.holdersOf(ctx, fileID)
	if err != nil {
		return err
	}
	for _, folder := range missing {
		like, err := p.folderLike(ctx, d.ID, folder, holders)
		if err != nil {
			return err
		}
		op, err := catalog.BeginMkdir(ctx, p.db, d.ID, folder, ops.LikeOf(like), p.now)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		st, err := handle.MakeRootFolder(folder, like, func(key string) error { return catalog.SetCreateKey(ctx, p.db, op, key) })
		switch {
		case err == nil:
			if err := handle.FinishMkdir(ctx, p.db, op, &st); err != nil {
				return fmt.Errorf("%w", err)
			}
		case errors.Is(err, ops.ErrDiskLost):
			return fmt.Errorf("%w: %w", errLook, err)
		case errors.Is(err, ops.ErrPathTaken):
			if err := catalog.Undo(ctx, p.db, op, false, p.now); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		default:
			if undo := catalog.Undo(ctx, p.db, op, false, p.now); undo != nil {
				return fmt.Errorf("catalog: %w", undo)
			}
			if errors.Is(err, ops.ErrNameRefused) {
				return fmt.Errorf("%w", err)
			}
			return fmt.Errorf("%w: %w", errLook, err)
		}
	}
	return nil
}

// holdersOf gives the disks with a copy of a file at its path, and nil with no file: any disk will do.
func (p *pass) holdersOf(ctx context.Context, fileID int64) (map[string]bool, error) {
	if fileID == 0 {
		return nil, nil //nolint:nilnil // no file, so no disk to prefer
	}
	f, err := catalog.FileByID(ctx, p.db, fileID)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	holders := map[string]bool{}
	if f != nil {
		for i := range f.Copies {
			if f.Copies[i].OldPath == nil {
				holders[f.Copies[i].Disk] = true
			}
		}
	}
	return holders, nil
}

// folderLike finds a folder to make one like: on the first disk by position among those given that holds
// it. A look that fails ends the search with an error that says nothing of the disk being written to: made
// with no model, a private folder would be open there for good. For the same reason a disk not looked at, which
// may hold it, stops a search that found no other. A failed disk is never looked at and comes back by nothing a
// pass does: it is none to wait for, as a copy waits for none (specs.md §14.2, §15.12; the maintainer, 2026-11-22).
func (p *pass) folderLike(ctx context.Context, skip, folder string, holders map[string]bool) (*fsx.Stat, error) {
	away := ""
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		if id == skip || (holders != nil && !holders[id]) || p.config.Disks[i].State == config.DiskFailed {
			continue
		}
		if !p.looked(id) {
			if away == "" {
				away = id
			}
			continue
		}
		// Walked and since lost: it may hold that folder, and only a later pass can say so.
		if !p.session.Readable(id) {
			return nil, fmt.Errorf("%w: disk %s cannot be relied on", errLook, id)
		}
		handle, err := p.session.Handle(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		if handle == nil {
			return nil, fmt.Errorf("%w: disk %s cannot be reached", errLook, id)
		}
		st, err := handle.FolderInfo(folder)
		if errors.Is(err, ops.ErrDiskLost) {
			if err := p.lose(ctx, id, err); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("%w: disk %s cannot be relied on", errLook, id)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: disk %s: %v", errLook, id, err) //nolint:errorlint // says nothing of the disk being written to
		}
		if st != nil {
			return st, nil
		}
	}
	if away != "" {
		return nil, fmt.Errorf("%w: disk %s was not looked at", errLook, away)
	}
	// With none of those holding it, any disk will do: the mode it gets must not depend on which file comes first.
	if holders != nil {
		return p.folderLike(ctx, skip, folder, nil)
	}
	return nil, nil //nolint:nilnil // no folder to be like is an answer
}

// runRenames renames what is behind on a disk, by old path, again and again until a round moves nothing,
// as one may free another's target (specs.md §15.12). It gives what is refused.
func (p *pass) runRenames(ctx context.Context, d *config.Disk, handle *ops.Disk) ([]catalog.RenameRow, error) {
	// A rename changes its copy's change time, which the copy's row then takes: none runs while the clock guard stands,
	// each counted as waiting (flaw 93, specs.md §15.6).
	if p.clockBehind {
		return nil, p.holdRenames(ctx, d.ID)
	}
	// A job still here failed for now, and holds what it will carry.
	waiting, err := catalog.FolderJobs(ctx, p.db, d.ID)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	left, err := catalog.CountBehind(ctx, p.db, d.ID)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for {
		moved, refused, last, stuck, err := p.renameRound(ctx, d, handle, waiting)
		if err != nil {
			return nil, err
		}
		if !moved && p.session.Writable(d.ID) {
			// Copies that wait round a cycle, each at another's target, as a swap of two names leaves them: only an
			// exchange of two names gets the first of them there (specs.md §15.12).
			if moved, err = p.swapOne(ctx, d, handle, stuck); err != nil {
				return nil, err
			}
		}
		before := left
		if left, err = catalog.CountBehind(ctx, p.db, d.ID); err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if moved && left >= before {
			slog.Error("a round of renames left as many copies behind, the next pass goes on", "disk", d.ID, "behind", left)
			moved = false
		}
		if !moved || !p.session.Writable(d.ID) {
			for i := range last {
				p.record(last[i])
			}
			return refused, nil
		}
	}
}

// holdRenames counts each copy behind its file's name on a disk as waiting for the clock guard.
func (p *pass) holdRenames(ctx context.Context, disk string) error {
	return eachPending(ctx, p.db, disk, func(rows []catalog.RenameRow) error {
		for range rows {
			p.clockHoldsJob()
		}
		return nil
	})
}

// renameRound goes over the copies behind once. What it could not do is only said once the last round
// has run, as an earlier one may have been in its way. It gives the copies whose target was taken.
func (p *pass) renameRound(ctx context.Context, d *config.Disk, handle *ops.Disk, waiting []catalog.FolderJob) (bool, []catalog.RenameRow, []Operation, []catalog.RenameRow, error) {
	moved := false
	var refused, stuck []catalog.RenameRow
	var stayed []Operation
	err := eachPending(ctx, p.db, d.ID, func(rows []catalog.RenameRow) error {
		for i := range rows {
			row := &rows[i]
			// Lost by now, and its handle closed.
			if !p.session.Writable(d.ID) {
				stayed = append(stayed, Operation{Disk: d.ID, Kind: KindRename, Path: row.Place, To: row.Target, Outcome: OutcomeUnavailable})
				continue
			}
			// What a job still here will carry waits for it, and what would land in its old name would be carried too; so
			// does a copy a folder's rename of the view that stands keeps where it put it.
			if belowAJob(waiting, row.Place) || landsBelowAJob(waiting, row.Target) || p.viewKeeps(d.ID, row.Place, row.Target) || p.awayKeeps(d.ID, row.Place, row.Target) {
				p.waits = true
				continue
			}
			outcome, err := p.renameOne(ctx, d, handle, row)
			if err != nil {
				return err
			}
			switch outcome {
			case trash.OutcomeRenamed, OutcomeAlready:
				moved = true
				p.renamedFile(row.FileID)
				p.record(Operation{Disk: d.ID, Kind: KindRename, Path: row.Place, To: row.Target, Outcome: outcome})
			case "":
			case trash.OutcomeNameRefused:
				refused = append(refused, *row)
				stayed = append(stayed, Operation{Disk: d.ID, Kind: KindRename, Path: row.Place, To: row.Target, Outcome: outcome})
			case trash.OutcomePathTaken:
				stuck = append(stuck, *row)
				stayed = append(stayed, Operation{Disk: d.ID, Kind: KindRename, Path: row.Place, To: row.Target, Outcome: outcome})
			default:
				stayed = append(stayed, Operation{Disk: d.ID, Kind: KindRename, Path: row.Place, To: row.Target, Outcome: outcome})
			}
		}
		return nil
	})
	return moved, refused, stayed, stuck, err
}

// swapOne finds a copy whose target holds another copy that waits, from which the targets lead back to the first, as
// a swap of two names leaves them, and exchanges the names of those two (specs.md §15.12): in one step where the
// driver can, and through <workdir>/tmp/ where it cannot, as no NTFS driver can.
func (p *pass) swapOne(ctx context.Context, d *config.Disk, handle *ops.Disk, stuck []catalog.RenameRow) (bool, error) {
	i, j := findSwap(len(stuck), func(k int) string { return stuck[k].Place }, func(k int) string { return stuck[k].Target })
	if i < 0 {
		return false, nil
	}
	if isOneInode(&stuck[i], &stuck[j]) {
		return p.tradePlaces(ctx, d.ID, &stuck[i], &stuck[j])
	}
	if !canExchange(d.FS) {
		// One swap through tmp/ at a time on a disk: one whose copy waits in tmp/, its rename left planned as both its
		// names are taken, holds the others back, so that the reprise, which makes tmp/ durable before it resolves
		// anything, never makes durable there the name a stopped third step left (specs.md §15.12, §17.2).
		waits, err := p.renamePlannedOn(ctx, d.ID)
		if err != nil || waits {
			return false, err
		}
	}
	return p.exchange(ctx, d, handle, &stuck[i], &stuck[j])
}

func isOneInode(r, s *catalog.RenameRow) bool {
	return r.FileKey.Valid && r.FileKey == s.FileKey && r.BtimeNS == s.BtimeNS
}

func (p *pass) tradePlaces(ctx context.Context, disk string, r, s *catalog.RenameRow) (bool, error) {
	err := catalog.TradePlaces(ctx, p.db, disk, r, s, &catalog.ViewHold{Since: p.viewSince})
	switch {
	case errors.Is(err, catalog.ErrViewHolds):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("catalog: %w", err)
	}
	p.renamedFile(r.FileID)
	p.renamedFile(s.FileID)
	p.record(Operation{Disk: disk, Kind: KindRename, Path: r.Place, To: r.Target, Outcome: OutcomeAlready})
	p.record(Operation{Disk: disk, Kind: KindRename, Path: s.Place, To: r.Place, Outcome: OutcomeAlready})
	p.session.MarkChanged()
	return true, nil
}

// renamePlannedOn says whether a rename of a disk is left planned, as a swap through tmp/ whose copy waits there.
func (p *pass) renamePlannedOn(ctx context.Context, disk string) (bool, error) {
	planned, err := catalog.PlannedOps(ctx, p.db)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return slices.ContainsFunc(planned, func(op catalog.Op) bool { return op.Disk == disk && op.Kind == catalog.OpRename }), nil
}

// findSwap finds, among copies that wait for a target another of them holds, by place, the first whose targets lead
// round a cycle back to it, and the one at its target: exchanging their names gets the first there. -1 when none
// does. A real pass and a dry run take the same, in the same order.
func findSwap(n int, place, target func(int) string) (int, int) {
	at := make(map[string]int, n)
	for k := range n {
		at[place(k)] = k
	}
	for i := range n {
		j, ok := at[target(i)]
		if !ok {
			continue
		}
		next := j
		for range n {
			if next == i {
				break
			}
			if next, ok = at[target(next)]; !ok {
				break
			}
		}
		if ok && next == i {
			return i, j
		}
	}
	return -1, -1
}

// canExchange says whether a filesystem's driver exchanges two names: ext4, XFS and btrfs do; ntfs3, ntfs-3g and
// lowntfs-3g refuse the flag, and so does the type ntfs (test/loopdev, TestASwapOnEachDriver), so that a swap there goes
// through <workdir>/tmp/. A disk is asked by its filesystem in the configuration, never by trying.
func canExchange(fs names.Filesystem) bool {
	return fs == names.Ext4 || fs == names.XFS || fs == names.Btrfs
}

// exchange swaps the names of r and of s, which sits at the target of r: r reaches it, and s takes the place of r,
// which is its own target, or the next one round the cycle, from where a later round goes on. Each is journaled as a
// rename, so that a reprise finishes or undoes it as any other (specs.md §15.12, §17.2). On a driver that cannot
// exchange two names, s's copy waits in <workdir>/tmp/ while r's moves, the same two renames journaled first, and the
// reprise of s's finds it there (the maintainer, 2026-12-01).
func (p *pass) exchange(ctx context.Context, d *config.Disk, handle *ops.Disk, r, s *catalog.RenameRow) (bool, error) {
	// Both journaled at once, each waiting for the view as a copy's rename does (flaw 22's remedy).
	journaled, err := catalog.BeginHeldRenames(ctx, p.db, d.ID, []catalog.Rename{
		{Path: r.Place, Target: r.Target, FileKey: r.FileKey.String}, {Path: s.Place, Target: r.Place, FileKey: s.FileKey.String},
	}, p.now, &catalog.ViewHold{Since: p.viewSince})
	switch {
	case errors.Is(err, catalog.ErrViewHolds):
		// Nothing to say: the copies wait where they are, for a later pass.
		return false, nil
	case err != nil:
		return false, fmt.Errorf("catalog: %w", err)
	}
	a, b := journaled[0], journaled[1]
	p.machine.Checkpoint("journaled")
	knownA, knownB := rowOfRename(r), rowOfRename(s)
	swap := handle.ExchangeFiles
	if !canExchange(d.FS) {
		swap = handle.SwapThroughTmp
	}
	movedA, movedB, seenA, seenB, err := swap(a, b, knownA, knownB)
	if err != nil {
		for _, op := range []*catalog.Op{a, b} {
			// A swap the driver refused, or whose copy could not go to tmp/ as that name was taken, moved nothing, as no
			// look is needed to tell: both are undone, with no event. One that took a file that is no copy of it was
			// exchanged back, or put back from tmp/, each name holding what it held before: both are undone, with an
			// op-undone event each (specs.md §15.12; conformance/models/README.md, flaw 13). Anything else is resolved
			// as a reprise resolves it, a then b, b's copy in tmp/ going to one of its names first.
			if errors.Is(err, ops.ErrPathTaken) || errors.Is(err, ops.ErrExchangedBack) {
				if err := handle.Undo(ctx, p.db, op, errors.Is(err, ops.ErrExchangedBack), p.now); err != nil {
					return false, fmt.Errorf("%w", err)
				}
				continue
			}
			if _, failed := p.session.AfterFailedMove(ctx, handle, op, err); failed != nil {
				return false, fmt.Errorf("%w", failed)
			}
		}
		return false, nil
	}
	for _, one := range []struct {
		op          *catalog.Op
		known       *catalog.KnownCopy
		moved       *ops.Moved
		seen        *fsx.Stat
		path, place string
	}{{a, knownA, movedA, seenA, r.Place, r.Target}, {b, knownB, movedB, seenB, s.Place, r.Place}} {
		done := &catalog.RenameDone{Nlink: int64(one.moved.Stat.Nlink)}
		if ops.IsUntouched(one.known, one.seen) {
			done.Ctime = ops.TimeOf(one.moved.Stat.Ctime)
		}
		if err := catalog.FinishRename(ctx, p.db, one.op, done, one.moved.Links()); err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		p.record(Operation{Disk: d.ID, Kind: KindRename, Path: one.path, To: one.place, Outcome: trash.OutcomeRenamed})
	}
	p.session.MarkChanged()
	return true, nil
}

func belowAJob(jobs []catalog.FolderJob, place string) bool {
	return slices.ContainsFunc(jobs, func(j catalog.FolderJob) bool { return strings.HasPrefix(place, j.From+"/") })
}

func landsBelowAJob(jobs []catalog.FolderJob, target string) bool {
	return slices.ContainsFunc(jobs, func(j catalog.FolderJob) bool { return isAtOrBelow(target, j.From) })
}

func rowOfRename(r *catalog.RenameRow) *catalog.KnownCopy {
	return &catalog.KnownCopy{Path: r.Place, FilePath: r.Target, FileID: r.FileID, Size: r.Size, MtimeNS: r.MtimeNS, CtimeNS: r.CtimeNS, BtimeNS: r.BtimeNS, FileKey: r.FileKey}
}

// moveUndecided says whether another copy of a file was found at another name and is not due yet: its
// target may be about to change. A copy decided, or on a disk not looked at, says nothing of that.
func (p *pass) moveUndecided(ctx context.Context, r *catalog.RenameRow) (bool, error) {
	f, err := catalog.FileByID(ctx, p.db, r.FileID)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if f == nil {
		return false, nil
	}
	// Its clock still runs: a row that followed in this pass has none, whatever the walk found of it. One a look
	// could not get to may have gone anywhere since.
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
		if !c.GoneNS.Valid {
			return false
		}
		v := p.verdictOf(f, &c).Verdict
		return (v == solver.VerdictMoved && !p.isDue(&c)) || p.isMovedOutOfReach(&c, v)
	}), nil
}

// lookBefore does what comes before a rename of a copy that is behind (specs.md §15.12), and says what
// stops it, or with nothing to say, "" and whether it can go on.
func (p *pass) lookBefore(ctx context.Context, d *config.Disk, handle *ops.Disk, r *catalog.RenameRow) (outcome string, goOn bool, err error) {
	waiting, err := p.moveUndecided(ctx, r)
	if err != nil || waiting {
		return "", false, err
	}
	// A copy this pass's walk found elsewhere, at a name that is neither the one its rename starts from, as a folder's
	// rename the row took since leaves it, nor the one it goes to, is not at its name: its rename goes from where it
	// is, its file's name free on its disk (fromWhereFound), or waits for its file's decision, as a source does, and
	// reads nothing at its name (specs.md §13.4, §15.12; flaw 147 of conformance/models/README.md, the maintainer's
	// remedy of 2026-12-20, "wait"). Before, a name another file took since ended the rename changed at each pass, for
	// good, and held the file.
	if s := watch.SeenOf(p.seen[d.ID], r.FileID); s != nil && s.Verdict == solver.VerdictMoved && s.Target != r.Target && s.Target != r.Place {
		if from, err := p.fromWhereFound(ctx, d, handle, r, s.Target); err != nil || !from {
			return "", false, err
		}
	}
	// Left as it is where it sits: its driver cannot move it without setting its volume read-only (specs.md §15.8).
	if p.leftAsItIs(d.ID, r.Place, r.Target) {
		return trash.OutcomeNameRefused, false, nil
	}
	refused, err := refusal(ctx, p.db, d, r.Target, r.Place)
	if err != nil {
		return "", false, err
	}
	if refused {
		return trash.OutcomeNameRefused, false, nil
	}
	known := rowOfRename(r)
	source, sourceThere, err := handle.StatRoot(r.Place)
	if err != nil {
		return "", false, fmt.Errorf("%w: %w", errLook, err)
	}
	target, targetThere, err := handle.StatRoot(r.Target)
	if err != nil {
		return "", false, fmt.Errorf("%w: %w", errLook, err)
	}
	sourceSame := sourceThere && ops.IsSameFile(known, &source)
	targetSame := targetThere && ops.IsSameFile(known, &target)
	switch {
	case !sourceThere && targetSame:
		return OutcomeAlready, false, nil
	case !sourceThere:
		return "", false, nil
	case !sourceSame:
		return trash.OutcomeChanged, false, p.forgetReplaced(ctx, d.ID, r, &source)
	}
	// Something at the target, or a parent of it that is no folder, or the short name of another entry on the way.
	taken, _, err := handle.LookAt(r.Target, r.Place)
	switch {
	case errors.Is(err, ops.ErrNameRefused):
		return trash.OutcomeNameRefused, false, nil
	case err != nil:
		return "", false, fmt.Errorf("%w: %w", errLook, err)
	}
	if taken {
		if r.Place != r.Target && targetThere && target.Kind == fsx.KindFile {
			if v := p.savedOver(d.ID, r, &target); v != nil {
				if edited, err := p.editedBehind(ctx, d.ID, r, &source, v); err != nil || edited {
					return trash.OutcomeChanged, false, err
				}
				return p.sendBefore(ctx, d.ID, r, &source)
			}
		}
		return trash.OutcomePathTaken, false, nil
	}
	return "", true, nil
}

// fromWhereFound takes the place of a copy behind to where this pass's walk found it, at a third name, the very inode,
// when that name is the one another file's copy behind on that disk is to come to, and its own file's name is free
// there: its rename then goes from there, and the other's after it (specs.md §15.12; flaw 161 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-22, "from where it is"). Its row says where it sits
// from then on, which is so: a crash before the rename leaves it true. A dry run says the same of it, its row as it
// was. With its file's name taken, it waits, as flaw 147's remedy has it. So does a copy at a name no copy of that disk
// waits for: a user's move onto a name another file holds, which §15.12 keeps where it is, path-taken, or a version of
// that file in conflict (flaw 124); one the catalog holds as another file's too; and one an operation of the view not
// taken in put there (flaw 76).
// Before, it waited at a name another file's rename needed, whose copy held a third's name, each rename path-taken at
// every pass, for good, the disk keeping the files at shifted names (the random test of the passes, seed 121013; in
// v0.1.1 too).
func (p *pass) fromWhereFound(ctx context.Context, d *config.Disk, handle *ops.Disk, r *catalog.RenameRow, found string) (bool, error) {
	if r.FileKey.String == "" {
		return false, nil
	}
	st, there, err := handle.StatRoot(found)
	if err != nil {
		return false, fmt.Errorf("%w: %w", errLook, err)
	}
	if !there || !ops.IsSameFile(rowOfRename(r), &st) {
		return false, nil
	}
	awaited, err := catalog.AwaitedAt(ctx, p.db, d.ID, found, r.FileID)
	if err != nil || !awaited {
		return false, err //nolint:wrapcheck // the catalog says what failed
	}
	known, err := catalog.KnownCopiesByKey(ctx, p.db, d.ID, []string{r.FileKey.String})
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if slices.ContainsFunc(known, func(k catalog.KnownCopy) bool { return k.FileID != r.FileID }) {
		return false, nil
	}
	// Nor does a copy the view brought there itself, by an operation no pass has taken in yet: the user's act, which the
	// passes take in as such, never one to undo (flaw 76: the version the view put at a name another took stays there,
	// in conflict).
	now, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if slices.ContainsFunc(now, func(v catalog.ViewOp) bool {
		return v.Disk == d.ID && (v.Path2 == found || v.Folder && strings.HasPrefix(found, v.Path2+"/"))
	}) {
		return false, nil
	}
	taken, _, err := handle.LookAt(r.Target, found)
	switch {
	case errors.Is(err, ops.ErrNameRefused):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("%w: %w", errLook, err)
	case taken:
		return false, nil
	}
	if !p.apply {
		r.Place = found
		return true, nil
	}
	placed, err := catalog.PlaceCopyAt(ctx, p.db, r.FileID, d.ID, r.Place, found, r.FileKey.String)
	if err != nil || !placed {
		return false, err //nolint:wrapcheck // the catalog says what failed
	}
	p.session.MarkChanged()
	r.Place = found
	return true, nil
}

// savedOver says that what stands at a rename's target is what a replacement of Atoll's own view, done on that disk and
// not taken in, put there in place of the very file the rename moves, as its journal names it: a save of that file
// through the view, which landed there after the view had brought it there on another disk, the rename that brings its
// copy of this disk there coming after it, as its disk is lost (specs.md §21.2). Its caller asks it only of a copy at
// another name than the target: a copy at its target is no copy behind, and what the view put there is no version it
// replaced (the random test of the passes, seed 121312: the file the view renamed onto that name went to the trash).
func (p *pass) savedOver(disk string, r *catalog.RenameRow, target *fsx.Stat) *catalog.ViewOp {
	found, err := watch.FileFrom(r.Target, target)
	if err != nil || found.FileKey == "" {
		return nil
	}
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		v := &open[i]
		if v.Kind == catalog.ViewReplace && !v.Folder && v.State == catalog.OpDone && v.Disk == disk && v.Path2 == r.Target &&
			v.FileKey == found.FileKey && p.replacedFile(v, r.FileID, r.Target) {
			return v
		}
	}
	return nil
}

// sendBefore carries out a rename of a copy behind as the view's journal had it, when a save of its file through the
// view already stands at its target (savedOver): the rename came first, then the save, which replaced the copy there.
// The copy, a version the save replaced, goes to the trash, as the save would have sent it there (flaw 117's "the last
// replaces"); its row takes the target, where the next look finds it replaced through the view, a modification
// (specs.md §21.2; flaw 160 of conformance/models/README.md, the maintainer's remedy of 2026-12-22, "in order"). Before,
// the rename found the save there at every pass, the save waited for the rename, and the file waited, for good (the
// random test of the passes, seed 114984).
func (p *pass) sendBefore(ctx context.Context, disk string, r *catalog.RenameRow, source *fsx.Stat) (outcome string, goOn bool, err error) {
	sent, err := p.sendVersion(ctx, disk, r.Place, source)
	if err != nil {
		return "", false, err
	}
	p.record(Operation{Disk: disk, Kind: KindTrash, Path: r.Place, Reason: catalog.ReasonOverwritten, Outcome: sent})
	if sent != trash.OutcomeTrashed {
		return sent, false, nil
	}
	return OutcomeAlready, false, nil
}

// forgetReplaced takes a copy behind out of its disk's catalog when its name holds no regular file and this pass's walk
// found the copy replaced there, or when another file's copy moved onto it (flaw 165), and nowhere else: nothing of it
// is on its disk. Its file keeps its other copies, no
// deletion taken anywhere, and the plan of this pass, which takes the file in, or the next, asked for at once, makes a
// replica again as its rules want; what stands at the name stays (specs.md §15.12; flaw 146 of conformance/models/README.md, the maintainer's remedy of 2026-12-20,
// "gone from the disk"). Before, the rename found that name so at each pass and ended changed, for good: the file was
// held, a change of another copy never taken in, and the copy gone still counted, so no replica was made again.
func (p *pass) forgetReplaced(ctx context.Context, disk string, r *catalog.RenameRow, source *fsx.Stat) error {
	s := watch.SeenOf(p.seen[disk], r.FileID)
	if !p.apply || s == nil {
		return nil
	}
	replaced := source.Kind != fsx.KindFile && s.Verdict == solver.VerdictReplaced && !s.Regular
	if !replaced && (s.Verdict != solver.VerdictGone || !s.Overwritten) {
		return nil
	}
	forgot, err := catalog.ForgetCopyBehind(ctx, p.db, r.FileID, disk, r.Place)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if forgot {
		slog.Warn("a copy whose name holds something else, found nowhere on its disk, leaves the catalog of that disk",
			"disk", disk, "path", r.Place, "file", r.Target)
		p.session.MarkChanged()
		p.renamedFile(r.FileID)
		p.asksNext()
	}
	return nil
}

// renameOne does what §15.12 says of one copy that is behind, and says what became of it. Nothing to
// say gives "".
func (p *pass) renameOne(ctx context.Context, d *config.Disk, handle *ops.Disk, r *catalog.RenameRow) (string, error) {
	outcome, goOn, err := p.lookBefore(ctx, d, handle, r)
	switch {
	case errors.Is(err, errLook):
		return p.lookFailed(ctx, d.ID, err)
	case err != nil:
		return "", err
	case outcome == OutcomeAlready:
		target, there, err := handle.StatRoot(r.Target)
		if err != nil {
			return p.lookFailed(ctx, d.ID, err)
		}
		if !there {
			return "", nil
		}
		return p.alreadyThere(ctx, d, r, &target)
	case !goOn:
		return outcome, nil
	}
	// It waits for an operation of the view at either name that this pass did not decide from, planned when it began
	// or journaled since, read before anything is made for it and again in the transaction that would journal it
	// (specs.md §15.12; conformance/models/README.md, flaw 22, the maintainer's remedy, 2026-11-24).
	hold := &catalog.ViewHold{Since: p.viewSince}
	if held, err := catalog.ViewHoldsRename(ctx, p.db, d.ID, r.Place, r.Target, r.FileKey.String, hold); err != nil || held {
		return "", err //nolint:wrapcheck // the catalog says what failed
	}
	if err := p.makeParents(ctx, d, handle, r.Target, r.Place, r.FileID); err != nil {
		switch {
		case errors.Is(err, ops.ErrNameRefused):
			return trash.OutcomeNameRefused, nil
		case errors.Is(err, errLook):
			return p.lookFailed(ctx, d.ID, err)
		}
		return "", err
	}
	op, err := catalog.BeginHeldRename(ctx, p.db, d.ID, r.Place, r.Target, r.FileKey.String, p.now, hold)
	switch {
	case errors.Is(err, catalog.ErrViewHolds):
		// Nothing to say: the copy waits where it is, for a later pass.
		return "", nil
	case err != nil:
		return "", fmt.Errorf("catalog: %w", err)
	}
	p.machine.Checkpoint("journaled")
	known := rowOfRename(r)
	moved, seen, err := handle.RenameFile(op, known)
	if err != nil {
		outcome, failed := p.session.AfterFailedMove(ctx, handle, op, err)
		if failed != nil {
			return "", fmt.Errorf("%w", failed)
		}
		return outcome, nil
	}
	done := &catalog.RenameDone{Nlink: int64(moved.Stat.Nlink)}
	if ops.IsUntouched(known, seen) {
		done.Ctime = ops.TimeOf(moved.Stat.Ctime)
	}
	if err := catalog.FinishRename(ctx, p.db, op, done, moved.Links()); err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	p.session.MarkChanged()
	p.session.Left(d.ID, r.Place)
	return trash.OutcomeRenamed, nil
}

func (p *pass) lookFailed(ctx context.Context, id string, err error) (string, error) {
	if errors.Is(err, ops.ErrDiskLost) {
		return trash.OutcomeIOError, p.lose(ctx, id, err)
	}
	slog.Warn("a name cannot be looked at or made", "disk", id, "error", err)
	return trash.OutcomeIOError, nil
}

// alreadyThere says that something else made the rename: only the row follows.
func (p *pass) alreadyThere(ctx context.Context, d *config.Disk, r *catalog.RenameRow, st *fsx.Stat) (string, error) {
	done := &catalog.RenameDone{Nlink: int64(st.Nlink), Ctime: ops.TimeOf(st.Ctime)}
	if err := catalog.CatchUp(ctx, p.db, d.ID, r.FileID, done); err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	p.session.MarkChanged()
	return OutcomeAlready, nil
}

// wantTrash says what becomes of the copies whose rename a disk refuses: edited, the file is in
// conflict. What the guard counted goes to the trash, if it lets it (specs.md §15.3, §15.12). A copy
// refused for the first time in this pass was not counted, and waits for the next.
func (p *pass) wantTrash(ctx context.Context, d *config.Disk, refused []catalog.RenameRow) error {
	g := p.guards[d.ID]
	for i := range refused {
		r := &refused[i]
		s := watch.SeenOf(p.seen[d.ID], r.FileID)
		if s != nil && (s.Verdict == solver.VerdictEdited || s.Verdict == solver.VerdictReplaced) {
			if err := catalog.SetConflict(ctx, p.db, r.FileID, p.now); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			p.session.MarkChanged()
			continue
		}
		// Its wish comes from before the decisions, and the target may have changed since. One left as it is never goes
		// to the trash (specs.md §15.8).
		if g == nil || g.tripped || !g.wishes[r.FileID] || onlyAFolderCan(d, r.Place, r.Target) || p.leftAsItIs(d.ID, r.Place) {
			continue
		}
		if err := catalog.QueueRenamedJob(ctx, p.db, r.FileID, d.ID); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
	}
	return nil
}

// goodAtTarget says whether a file has a copy at its path, read and verified, as a walk of this pass
// found it, on a disk this session can still rely on.
func (p *pass) goodAtTarget(f *catalog.FileRow, skip string) bool {
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Disk != skip && c.OldPath == nil && c.VerifiedNS.Valid && p.looked(c.Disk) && p.session.Readable(c.Disk) && p.verdictOf(f, c).Verdict == solver.VerdictThere {
			return true
		}
	}
	return false
}

// runTrashJobs sends what is decided to the trash, by id.
func (p *pass) runTrashJobs(ctx context.Context, d *config.Disk) error {
	list, err := catalog.TrashJobs(ctx, p.db, d.ID)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	for i := range list {
		if !p.session.Writable(d.ID) {
			return p.reportJobsUnavailable(ctx, d.ID, list[i:])
		}
		// A disk with no room for the last one takes no more in this pass: they wait in the queue (specs.md §17.1).
		if p.session.Full(d.ID) {
			return nil
		}
		if list[i].State == catalog.JobCanceled {
			continue
		}
		if err := p.runTrashJob(ctx, d, &list[i]); err != nil {
			return err
		}
	}
	return nil
}

func (p *pass) runTrashJob(ctx context.Context, d *config.Disk, job *catalog.TrashJob) error {
	f, err := catalog.FileByID(ctx, p.db, job.FileID)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if f == nil {
		return nil
	}
	at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == d.ID })
	if at < 0 {
		if err := catalog.DropJob(ctx, p.db, job.ID); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		return nil
	}
	c := &f.Copies[at]
	if g := p.guards[job.Src]; g != nil && g.tripped {
		p.record(Operation{Disk: d.ID, Kind: KindTrash, Path: c.Place(f), Reason: job.Reason, Outcome: OutcomeHeld})
		return nil
	}
	// A stale copy's refresh waits while no copy to make it again from can be read (flaw 154): it reports the disk that
	// cannot be read, as its replicate job does.
	if job.Reason == catalog.ReasonOverwritten && c.State == string(solver.CopyStale) && !p.refreshable(f) {
		p.record(Operation{Disk: d.ID, Kind: KindTrash, Path: c.Place(f), Reason: job.Reason, Outcome: OutcomeUnavailable})
		return nil
	}
	stands, err := p.stillStands(ctx, d, job, f, c)
	if err != nil {
		return err
	}
	if !stands {
		p.record(Operation{Disk: d.ID, Kind: KindTrash, Path: c.Place(f), Reason: job.Reason, Outcome: OutcomeCanceled})
		return nil
	}
	if p.followedElsewhere(f, c, job.ThroughView) {
		return nil
	}
	if job.Reason == reasonDeleted && p.viewUnderWayAt(d.ID, c.Place(f)) {
		p.waits = true
		return nil
	}
	// Before the move, and once it found something else at the copy's place.
	if forgot, err := p.forgetSentByView(ctx, d, job, f, c); err != nil || forgot {
		return err
	}
	outcome, err := p.session.Send(ctx, f, c, job.Reason)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	if outcome == trash.OutcomeChanged {
		if forgot, err := p.forgetSentByView(ctx, d, job, f, c); err != nil || forgot {
			return err
		}
		if err := catalog.DropJob(ctx, p.db, job.ID); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if job.Reason == reasonDeleted && (!c.GoneNS.Valid || p.isDue(c)) {
			p.asksNext()
		}
	}
	p.record(Operation{Disk: d.ID, Kind: KindTrash, Path: c.Place(f), Reason: job.Reason, Outcome: outcome})
	p.gaveToAWait(job.FileID, outcome)
	return nil
}

func (p *pass) viewUnderWayAt(disk, place string) bool {
	return slices.ContainsFunc(p.viewPlannedOn(disk), func(name string) bool { return isAtOrBelow(place, name) })
}

func (p *pass) followedElsewhere(f *catalog.FileRow, c *catalog.CopyRow, throughView bool) bool {
	s := p.verdictOf(f, c)
	return s.Verdict == solver.VerdictMoved && s.Target != c.Place(f) && p.onlyFollowed(f, c, s.Target, throughView)
}

// forgetSentByView ends a trash job whose copy an operation of the view sent to this disk's trash, by its inode: the
// copy is there already, as the view's journal says, whenever the view did; its row goes, with its trash jobs, the job
// is reported trashed, and the next pass, at once, takes in what the view left at its place (flaw 163 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-22, "its trash counts"). Before, a replacement
// through the view after the pass read the view's journal, up to the move itself, left the job to find what the view
// put there and end changed, the row kept as the copy, until the net let go of the view's operations a day later.
// A stale copy's refresh is left as it was: its row is what flaw 144's remedy, "the last counts", reads the
// replacement of the view against, a change of that file, taken in by the next pass once the job ended changed
// (TestASaveThroughTheViewOverACopyMadeStaleIsAModification).
func (p *pass) forgetSentByView(ctx context.Context, d *config.Disk, job *catalog.TrashJob, f *catalog.FileRow, c *catalog.CopyRow) (bool, error) {
	if job.Reason == catalog.ReasonOverwritten {
		return false, nil
	}
	sent, err := p.sentByView(ctx, d.ID, f, c)
	if err != nil || !sent {
		return false, err
	}
	forgot, err := catalog.ForgetSentByView(ctx, p.db, f.ID, d.ID, c.FileKey.String)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if !forgot {
		return false, nil
	}
	p.asksNext()
	p.record(Operation{Disk: d.ID, Kind: KindTrash, Path: c.Place(f), Reason: job.Reason, Outcome: trash.OutcomeTrashed})
	p.gaveToAWait(job.FileID, trash.OutcomeTrashed)
	return true, nil
}

// sentByView says whether an operation of the view sent a copy to the trash of its disk: one done, that no pass took
// in, whose journal names the copy's inode as what it sent from the copy's place there, a deletion's or the one a
// replacement found at its new name (sentToTrash). The view's journal is read again, as the view may have written it
// since the pass read it (flaw 163 of conformance/models/README.md).
func (p *pass) sentByView(ctx context.Context, disk string, f *catalog.FileRow, c *catalog.CopyRow) (bool, error) {
	if !c.FileKey.Valid || c.FileKey.String == "" {
		return false, nil
	}
	open, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	place := c.Place(f)
	return slices.ContainsFunc(open, func(v catalog.ViewOp) bool {
		return v.State == catalog.OpDone && v.TrashDisk() == disk && v.Path2OrPath() == place && sentToTrash(&v) == c.FileKey.String
	}), nil
}

// jobStands looks at what a job was decided on, as it may have waited long (specs.md §15.12). It only reads.
func (p *pass) jobStands(ctx context.Context, d *config.Disk, job *catalog.TrashJob, f *catalog.FileRow, c *catalog.CopyRow) (bool, error) {
	// What a decision of this dry run ends, a real pass has ended by now, as decisions come first.
	inConflict := (f.State == string(solver.StateConflict) || f.ConflictHeld) && !p.conflictCleared[f.ID]
	bad := inConflict || f.State == string(solver.StateCorrupt)
	if job.Reason == reasonRenamed {
		// No longer behind, or asked of another target that only a folder's operation can rename it to: the trash
		// is no answer.
		if c.OldPath == nil || onlyAFolderCan(d, c.Place(f), f.Path) {
			return false, nil
		}
		jobs, err := catalog.FolderJobs(ctx, p.db, d.ID)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		refused, err := lastingRefusal(ctx, p.db, d, f.Path, c.Place(f), withOldNames(p.leavingOn(d.ID), jobs))
		if err != nil {
			return false, err
		}
		// Or another file's copy moved to the file's path there, which joins it once this one is gone (flaw 99).
		refused = refused || slices.Contains(p.givingWay[f.ID], d.ID)
		return refused && !bad && c.VerifiedNS.Valid && p.goodAtTarget(f, d.ID), nil
	}
	// A copy no longer stale, a file whose versions are all kept, or one with nothing left to refresh it from: the
	// stale copy is then what is left of it, and stays (specs.md §15.4).
	if job.Reason == catalog.ReasonOverwritten {
		source := slices.ContainsFunc(f.Copies, func(o catalog.CopyRow) bool {
			return o.State == string(solver.CopyOK) || o.State == string(solver.CopySurplus)
		})
		return c.State == string(solver.CopyStale) && !bad && source, nil
	}
	// The copy a handover or a rival keeps where it moved is no deletion's to send to the trash (flaws 76, 98, 99).
	if p.handing[f.ID] && p.verdictOf(f, c).Verdict == solver.VerdictMoved {
		return false, nil
	}
	covered, err := catalog.JobDisks(ctx, p.db, f.ID)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	// A copy the job does not cover, or another found moved in this pass: a user acted on it. What a decision
	// of this dry run takes off the file is no longer there to say so.
	gained := slices.ContainsFunc(f.Copies, func(o catalog.CopyRow) bool {
		if !p.apply && p.planOf(o.Disk).dropped[f.ID] {
			return false
		}
		seen := p.verdictOf(f, &o)
		v := seen.Verdict
		// The copy a handover gives up is no user's act on it: it is what the deletion follows.
		if v == solver.VerdictMoved && (p.handing[f.ID] || p.onlyFollowed(f, &o, seen.Target, job.ThroughView)) {
			return false
		}
		return !slices.Contains(covered, o.Disk) || (o.Disk != d.ID && (v == solver.VerdictMoved || p.isMovedOutOfReach(&o, v)))
	})
	return (p.direct == "propagate" || job.ThroughView || p.deletedThroughView(f) || p.overwrittenAt(f.ID, f.Path) || p.handing[f.ID]) && !inConflict && !gained, nil
}

// overwrittenAt says that a look of this pass found another file's copy moved to a file's path, its name taken by an
// overwriting move: a replacement, a modification and never a deletion (invariant 10), whose deletion stands whatever
// deletes.direct says, as restore makes again only what was deleted (specs.md §15.5; conformance/models/README.md, flaw
// 76, the maintainer's remedy of 2026-12-12, as at propagate). Each look finds it again while that file waits for the
// name.
func (p *pass) overwrittenAt(id int64, path string) bool {
	for _, seen := range p.seen {
		if slices.ContainsFunc(seen, func(s watch.CopySeen) bool {
			return s.FileID != id && s.Verdict == solver.VerdictMoved && s.Target == path
		}) {
			return true
		}
	}
	return false
}

// stillStands says whether a job stands, and removes what does not.
func (p *pass) stillStands(ctx context.Context, d *config.Disk, job *catalog.TrashJob, f *catalog.FileRow, c *catalog.CopyRow) (bool, error) {
	stands, err := p.jobStands(ctx, d, job, f, c)
	if err != nil || stands {
		return stands, err
	}
	// Only that job goes for a file a handover or rivals hand over, decided again each pass while they do: the jobs of
	// what is left elsewhere stand (flaws 76, 98, 99).
	if job.Reason == reasonRenamed || job.Reason == catalog.ReasonOverwritten || p.handing[f.ID] {
		err = catalog.DropJob(ctx, p.db, job.ID)
	} else {
		err = catalog.DropFileJobs(ctx, p.db, f.ID)
	}
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	return false, nil
}

// eachRefused gives each copy of a disk that a refused rename could send to the trash, from what the
// catalog says: as its row says it was last read and verified, in a file with no doubt on it, with no
// job for it yet (specs.md §15.3). Whether a copy at the target can be relied on is for the caller.
func eachRefused(ctx context.Context, db *sql.DB, d *config.Disk, leaving []string, fn func(*catalog.RenameRow, *catalog.FileRow)) error {
	jobs, err := catalog.FolderJobs(ctx, db, d.ID)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	leaving = withOldNames(leaving, jobs)
	return eachPending(ctx, db, d.ID, func(rows []catalog.RenameRow) error {
		for i := range rows {
			r := &rows[i]
			// What a job would carry to its target is refused nothing, whatever the table says of a name that disk
			// holds. If the job goes, the copy is first refused then, and waits for the next pass.
			if !r.Verified.Valid || onlyAFolderCan(d, r.Place, r.Target) || slices.ContainsFunc(jobs, func(j catalog.FolderJob) bool { return carries(&j, r.Place, r.Target) }) {
				continue
			}
			refused, err := lastingRefusal(ctx, db, d, r.Target, r.Place, leaving)
			if err != nil {
				return err
			}
			if !refused {
				continue
			}
			state, err := catalog.TrashJobState(ctx, db, r.FileID, d.ID)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if state != "" {
				continue
			}
			f, err := catalog.FileByID(ctx, db, r.FileID)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			// Its copy there may have gone since the page was read, as a guard command takes no lock.
			if f != nil && f.State != string(solver.StateConflict) && f.State != string(solver.StateCorrupt) && slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == d.ID }) {
				fn(r, f)
			}
		}
		return nil
	})
}

// inOneFolder says that a target differs from where a copy sits first at a folder on the way, and there
// only as a disk with collision keys reads as one name, as a case-only rename does: that disk holds that
// folder, so only a folder's operation can do it, and the copy going to the trash would be no answer.
func inOneFolder(place, target string) bool {
	from, to := strings.Split(place, "/"), strings.Split(target, "/")
	for i := 0; i < min(len(from), len(to))-1; i++ {
		if from[i] == to[i] {
			continue
		}
		a, aOK := names.CollisionKey(strings.Join(from[:i+1], "/"))
		b, bOK := names.CollisionKey(strings.Join(to[:i+1], "/"))
		return aOK && bOK && a == b
	}
	return false
}

// withOldNames adds the old names of folder jobs of a disk to the names on their way out.
func withOldNames(leaving []string, jobs []catalog.FolderJob) []string {
	for i := range jobs {
		leaving = append(leaving, jobs[i].From)
	}
	return leaving
}

// carries says that a folder's operation brings what sits at a place to its target.
func carries(j *catalog.FolderJob, place, target string) bool {
	return strings.HasPrefix(place, j.From+"/") && target == j.To+strings.TrimPrefix(place, j.From)
}

// onlyAFolderCan says that a copy on a disk cannot be renamed on its own, whatever the name check says.
func onlyAFolderCan(d *config.Disk, place, target string) bool {
	return d.FS == names.NTFS && inOneFolder(place, target)
}

// RefusedCopies gives the copies of a disk that a refused rename would send to the trash, as the catalog
// says, for what a guard command does with them: no walk tells it of a disk away, or of a copy gone.
func RefusedCopies(ctx context.Context, db *sql.DB, d *config.Disk) ([]catalog.RefusedCopy, error) {
	rows, err := catalog.Disks(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	missing := map[string]bool{}
	for i := range rows {
		missing[rows[i].ID] = rows[i].State == "missing" || rows[i].State == "retired"
	}
	if missing[d.ID] {
		return nil, nil
	}
	var out []catalog.RefusedCopy
	err = eachRefused(ctx, db, d, nil, func(r *catalog.RenameRow, f *catalog.FileRow) {
		if copyOn(f, d.ID).GoneKind.Valid {
			return
		}
		if slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool {
			return c.Disk != d.ID && c.OldPath == nil && c.VerifiedNS.Valid && !c.GoneKind.Valid && !missing[c.Disk]
		}) {
			out = append(out, catalog.RefusedCopy{FileID: r.FileID, Place: r.Place})
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// diskPlan is what a dry run would run on a disk.
type diskPlan struct {
	folders []catalog.FolderJob
	renames []catalog.RenameRow
	trashes []Operation
	// overwrites come after the trash jobs decided before them, as their jobs do (specs.md §15.4)
	overwrites []overwrite
	// decided holds the files whose copy here a decision of this dry run spoke for: what the catalog says
	// of that copy no longer holds. dropped holds those whose queued job has nothing left to do, and emptied
	// counts, by folder renamed, the copies a decision took from below it.
	decided map[int64]bool
	dropped map[int64]bool
	emptied map[string]int64
}

func (p *pass) planOf(disk string) *diskPlan {
	plan := p.plans[disk]
	if plan == nil {
		plan = &diskPlan{decided: map[int64]bool{}, dropped: map[int64]bool{}, emptied: map[string]int64{}}
		p.plans[disk] = plan
	}
	return plan
}

// planDecided says what a decision would run, as nothing a dry run decides is recorded.
func (p *pass) planDecided(ctx context.Context, d *solver.PropDecision, f *catalog.FileRow, change *catalog.FileChange) error {
	if change.DropJobs {
		p.jobsDropped[f.ID] = true
		p.requeued[f.ID] = true
	}
	if change.ClearConflict {
		p.conflictCleared[f.ID] = true
	}
	for i := range d.Copies {
		a := &d.Copies[i]
		// A copy adopted stays where it is, as its row: its modification decides it.
		if a.Action == solver.ActStay || a.Action == solver.ActAdopt {
			continue
		}
		plan := p.planOf(a.Disk)
		plan.decided[f.ID] = true
		c := copyOn(f, a.Disk)
		switch a.Action {
		case solver.ActPending, solver.ActKeepGone:
			plan.renames = append(plan.renames, catalog.RenameRow{
				FileID: f.ID, Place: c.Place(f), Target: d.Target, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, BtimeNS: c.BtimeNS, FileKey: c.FileKey, Verified: c.VerifiedNS,
			})
		case solver.ActTrash:
			// A holder giving way sends its copy behind to the trash where it is: its rename finds the name taken (flaw 99).
			if c.OldPath != nil && d.Kind != solver.PropGiveWay {
				plan.renames = append(plan.renames, catalog.RenameRow{
					FileID: f.ID, Place: *c.OldPath, Target: f.Path, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, BtimeNS: c.BtimeNS, FileKey: c.FileKey, Verified: c.VerifiedNS,
				})
			}
			// A job queued for that deletion stands, with its source, as a real pass keeps it: the queued jobs list it.
			queued, err := catalog.QueuedTrash(ctx, p.db, f.ID, a.Disk, change.Reason)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if queued {
				continue
			}
			// A job queued for another reason stands beside this one, as in a real pass: the queued jobs list it too.
			// A copy not as its row says is left there, as a queued job finds it.
			src := d.Src
			if d.Kind == solver.PropGiveWay {
				src = a.Disk
			}
			outcome := p.trashOutcome(src)
			if outcome != OutcomeHeld && change.Reason == reasonDeleted && p.viewUnderWayAt(a.Disk, c.Place(f)) {
				continue
			}
			if outcome == OutcomeToTrash && !isAsItsRow(p.verdictOf(f, c)) {
				outcome = trash.OutcomeChanged
			}
			plan.trashes = append(plan.trashes, Operation{Disk: a.Disk, Kind: KindTrash, Path: c.Place(f), Reason: change.Reason, Outcome: outcome})
		case solver.ActDrop, solver.ActRestore:
			plan.dropped[f.ID] = true
			p.leftBelow(plan, a.Disk, c.Place(f))
		case solver.ActFollow, solver.ActOtherTarget:
			p.leftBelow(plan, a.Disk, c.Place(f))
		case solver.ActBehind:
			// Its row follows where the view put it, from where its rename to the file's new path then runs.
			p.leftBelow(plan, a.Disk, c.Place(f))
			plan.renames = append(plan.renames, catalog.RenameRow{
				FileID: f.ID, Place: a.Target, Target: d.Target, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, BtimeNS: c.BtimeNS, FileKey: c.FileKey, Verified: c.VerifiedNS,
			})
		case solver.ActClear, solver.ActOwnFile, solver.ActStay, solver.ActAdopt:
		}
	}
	return nil
}

// isAsItsRow says that a copy is what its row says, as far as this pass can tell.
func isAsItsRow(s *watch.CopySeen) bool {
	return s.Verdict == solver.VerdictThere || s.AsRow
}

// leftBelow counts a copy a decision takes from below a folder renamed on its disk.
func (p *pass) leftBelow(plan *diskPlan, disk, place string) {
	for _, m := range p.moves[disk] {
		if strings.HasPrefix(place, m.From+"/") {
			plan.emptied[m.From]++
		}
	}
}

// planFolderJobs starts a dry run's folder jobs from those that wait.
func (p *pass) planFolderJobs(ctx context.Context) error {
	for i := range p.config.Disks {
		id := p.config.Disks[i].ID
		queued, err := catalog.FolderJobs(ctx, p.db, id)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		plan := p.planOf(id)
		plan.folders = append(plan.folders, queued...)
	}
	return nil
}

// moveFolderJobs does to a dry run's folder jobs what a folder renamed does to those in the catalog.
func (p *pass) moveFolderJobs(move watch.FolderMove) {
	for _, plan := range p.plans {
		var kept []catalog.FolderJob
		for _, j := range plan.folders {
			next, moved := catalog.FurtherRename(j.To, move.From, move.To)
			switch {
			case !moved:
				kept = append(kept, j)
			case next != j.From:
				j.To = next
				kept = append(kept, j)
			}
		}
		plan.folders = kept
	}
}

// trashOutcome says what a dry run says of a job with that source.
func (p *pass) trashOutcome(src string) string {
	if g := p.guards[src]; g != nil && g.tripped {
		return OutcomeHeld
	}
	return OutcomeToTrash
}

// listWork says what a dry run would do on a disk, in the order a real pass does it: folders, renames,
// then trash jobs, those that wait first.
func (p *pass) listWork(ctx context.Context, d *config.Disk) error {
	plan := p.planOf(d.ID)
	err := eachPending(ctx, p.db, d.ID, func(rows []catalog.RenameRow) error {
		for i := range rows {
			if !plan.decided[rows[i].FileID] {
				plan.renames = append(plan.renames, rows[i])
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var handle *ops.Disk
	if p.session.Writable(d.ID) {
		if handle, err = p.session.Handle(ctx, d.ID); err != nil {
			return fmt.Errorf("%w", err)
		}
	}
	waiting, err := p.queuedTrashes(ctx, d, handle != nil)
	if err != nil {
		return err
	}
	plan.trashes = append(waiting, plan.trashes...)
	// As a real pass, a dry run counts the renames the clock guard holds as waiting, and lists none, each copy staying
	// where it is (flaw 93).
	if p.clockBehind {
		for range plan.renames {
			p.clockHoldsJob()
		}
		plan.renames = nil
	}
	// What a real pass renames at once on a disk that missed a folder's rename of the view (backRenames).
	back, err := p.backRenamesOn(ctx, d)
	if err != nil {
		return err
	}
	plan.folders = append(plan.folders, back...)
	// What a real pass drops as it decides.
	plan.folders = slices.DeleteFunc(plan.folders, func(j catalog.FolderJob) bool {
		return slices.ContainsFunc(p.cleared[d.ID], func(place string) bool { return strings.HasPrefix(place, j.From+"/") })
	})
	slices.SortFunc(plan.folders, func(a, b catalog.FolderJob) int { return strings.Compare(a.From, b.From) })
	slices.SortFunc(plan.renames, func(a, b catalog.RenameRow) int { return strings.Compare(a.Place, b.Place) })
	if handle == nil {
		p.listUnavailable(d.ID, plan)
		return nil
	}
	return p.listOn(ctx, d, handle, plan)
}

func (p *pass) queuedTrashes(ctx context.Context, d *config.Disk, writable bool) ([]Operation, error) {
	jobs, err := catalog.TrashJobs(ctx, p.db, d.ID)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	// What a real pass queues before it runs anything: the overwrite of a stale copy that lost its job.
	lost, err := p.staleWithoutJob(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	for i := range lost {
		jobs = append(jobs, catalog.TrashJob{FileID: lost[i].FileID, Src: lost[i].Src, Dst: d.ID, Reason: catalog.ReasonOverwritten, State: catalog.JobQueued})
	}
	plan := p.planOf(d.ID)
	var list []Operation
	for i := range jobs {
		job := &jobs[i]
		// A decision of this dry run that drops every job of a file drops the overwrite of its stale copy too, and a
		// real pass queues that one again before it runs anything: it is listed, where the copy will be by then.
		again := job.Reason == catalog.ReasonOverwritten && p.requeued[job.FileID]
		if job.State == catalog.JobCanceled || (p.jobsDropped[job.FileID] && !again) || plan.dropped[job.FileID] {
			continue
		}
		f, err := catalog.FileByID(ctx, p.db, job.FileID)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f == nil || !slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == d.ID }) {
			continue
		}
		c := copyOn(f, d.ID)
		if row, ok := p.placed[broughtKey{f.ID, d.ID}]; ok {
			c.OldPath = &row.FollowTo
			if row.FollowCtime.Valid {
				c.CtimeNS = row.FollowCtime
			}
		}
		if again {
			if op, listed := p.overwriteAgain(ctx, d, plan, job, f, c); listed {
				list = append(list, op)
			}
			continue
		}
		outcome := p.trashOutcome(job.Src)
		if outcome != OutcomeHeld {
			stands, err := p.jobStands(ctx, d, job, f, c)
			if stands && (p.followedElsewhere(f, c, job.ThroughView) || job.Reason == reasonDeleted && p.viewUnderWayAt(d.ID, c.Place(f))) {
				continue
			}
			switch {
			case err != nil:
				return nil, err
			case !stands:
				outcome = OutcomeCanceled
				// A real pass drops every job of the file here, and the later disks have nothing to say of it.
				if writable && job.Reason != reasonRenamed && job.Reason != catalog.ReasonOverwritten {
					p.jobsDropped[job.FileID] = true
				}
			case !isAsItsRow(p.verdictOf(f, c)):
				outcome = trash.OutcomeChanged
			}
		}
		list = append(list, Operation{Disk: d.ID, Kind: KindTrash, Path: c.Place(f), Reason: job.Reason, Outcome: outcome})
	}
	return list, nil
}

// overwriteAgain says what a dry run lists for the overwrite of a stale copy whose job a decision of this dry run
// dropped with every other job of its file: the job a real pass queues again right after its decisions, when it would
// stand, at the name the copy has once this disk's renames are done. A copy the decision itself sends to the trash has
// its own line, and gets none here.
func (p *pass) overwriteAgain(ctx context.Context, d *config.Disk, plan *diskPlan, job *catalog.TrashJob, f *catalog.FileRow, c *catalog.CopyRow) (Operation, bool) {
	place := c.Place(f)
	if slices.ContainsFunc(plan.trashes, func(o Operation) bool { return o.Path == place && o.Reason == reasonDeleted }) {
		return Operation{}, false
	}
	stands, err := p.jobStands(ctx, d, job, f, c)
	if err != nil || !stands {
		return Operation{}, false
	}
	if at := slices.IndexFunc(plan.renames, func(r catalog.RenameRow) bool { return r.FileID == f.ID }); at >= 0 {
		place = plan.renames[at].Target
	}
	return Operation{Disk: d.ID, Kind: KindTrash, Path: place, Reason: job.Reason, Outcome: p.trashOutcome(job.Src)}, true
}

func (p *pass) listUnavailable(id string, plan *diskPlan) {
	list := func(op Operation) {
		if op.Outcome != OutcomeUnavailable || !p.failed(id) {
			p.operated(op)
		}
	}
	for i := range plan.folders {
		list(Operation{Disk: id, Kind: KindFolder, Path: plan.folders[i].From, To: plan.folders[i].To, Outcome: OutcomeUnavailable})
	}
	for i := range plan.renames {
		list(Operation{Disk: id, Kind: KindRename, Path: plan.renames[i].Place, To: plan.renames[i].Target, Outcome: OutcomeUnavailable})
	}
	for i := range plan.trashes {
		op := plan.trashes[i]
		if op.Outcome != OutcomeHeld {
			op.Outcome = OutcomeUnavailable
		}
		list(op)
	}
	for i := range plan.overwrites {
		list(plan.overwrites[i].operation(id, true))
	}
}

// plannedRename is a rename a dry run has looked at.
type plannedRename struct {
	row     *catalog.RenameRow
	outcome string
	goOn    bool
}

func (p *pass) listOn(ctx context.Context, d *config.Disk, handle *ops.Disk, plan *diskPlan) error {
	var whole, waiting []catalog.FolderJob
	ordered, _ := folderOrder(plan.folders)
	for i := range ordered {
		job := &ordered[i]
		if waitsForAny(waiting, job) {
			waiting = append(waiting, *job)
			continue
		}
		// A folder a job before it takes away, or a name a job before it takes, the pass finds so when it comes to this
		// one, which goes, its copies following one by one (specs.md §15.12; observation 4 of 2026-12-05, the
		// maintainer's remedy, one-per-name).
		if slices.ContainsFunc(whole, func(k catalog.FolderJob) bool { return isAtOrBelow(job.From, k.From) || job.To == k.To }) {
			continue
		}
		ready, from, err := p.folderReady(ctx, d, handle, job)
		switch {
		case errors.Is(err, errLook):
			waiting = append(waiting, *job)
			p.operated(Operation{Disk: d.ID, Kind: KindFolder, Path: job.From, To: job.To, Outcome: trash.OutcomeIOError})
			continue
		case err != nil:
			return err
		case !ready:
			continue
		}
		held, err := p.viewHolds(ctx, d.ID, job.From, job.To, strconv.FormatUint(from.Ino, 10), p.folderHold(ctx, d.ID, job))
		if err != nil {
			return err
		}
		if !held {
			whole = append(whole, *job)
			p.operated(Operation{Disk: d.ID, Kind: KindFolder, Path: job.From, To: job.To, Outcome: OutcomeToRename})
		}
	}
	var rest []plannedRename
	for i := range plan.renames {
		r := &plan.renames[i]
		// What a folder's operation carries to its target needs no operation of its own.
		if belowAJob(waiting, r.Place) || landsBelowAJob(waiting, r.Target) || p.viewKeeps(d.ID, r.Place, r.Target) || p.awayKeeps(d.ID, r.Place, r.Target) || slices.ContainsFunc(whole, func(j catalog.FolderJob) bool { return carries(&j, r.Place, r.Target) }) {
			continue
		}
		outcome, goOn, err := p.lookBefore(ctx, d, handle, r)
		switch {
		case errors.Is(err, errLook):
			outcome = trash.OutcomeIOError
		case err != nil:
			return err
		}
		if outcome != "" || goOn {
			rest = append(rest, plannedRename{row: r, outcome: outcome, goOn: goOn})
		}
	}
	// The jobs a refused rename queues come after those of the modifications, which are queued before the work. A swap
	// through tmp/ waits while a rename of the disk is left planned, as a real pass's does.
	held := false
	if !canExchange(d.FS) {
		var err error
		if held, err = p.renamePlannedOn(ctx, d.ID); err != nil {
			return err
		}
	}
	decided := len(plan.trashes)
	stayed, err := p.renameRounds(ctx, d, rest, whole, held)
	if err != nil {
		return err
	}
	for _, left := range stayed {
		p.operated(Operation{Disk: d.ID, Kind: KindRename, Path: left.row.Place, To: left.row.Target, Outcome: left.outcome})
		if g := p.guards[d.ID]; left.outcome == trash.OutcomeNameRefused && g != nil && !g.tripped && g.wishes[left.row.FileID] && !onlyAFolderCan(d, left.row.Place, left.row.Target) &&
			!p.leftAsItIs(d.ID, left.row.Place) {
			plan.trashes = append(plan.trashes, Operation{Disk: d.ID, Kind: KindTrash, Path: left.row.Place, Reason: reasonRenamed, Outcome: OutcomeToTrash})
		}
	}
	for i := range plan.trashes[:decided] {
		p.operated(plan.trashes[i])
	}
	for i := range plan.overwrites {
		p.operated(plan.overwrites[i].operation(d.ID, false))
	}
	for i := range plan.trashes[decided:] {
		p.operated(plan.trashes[decided+i])
	}
	return nil
}

// isFreed says that a path, or a parent of it, was left by what renames first.
func isFreed(freed map[string]bool, path string) bool {
	for {
		if freed[path] {
			return true
		}
		at := strings.LastIndexByte(path, '/')
		if at < 0 {
			return false
		}
		path = path[:at]
	}
}

// renameRounds takes the rounds a real pass takes: what one rename frees lets another go, and once none can, a swap
// of two names undoes the first of a cycle, unless held, as a swap through tmp/ is while a rename of the disk is left
// planned. It says what would rename as it goes, and gives what stays. A rename that could go and waits for the view has
// nothing to say, and a swap that waits for it leaves both its copies where they are, as in a real pass (viewHolds).
func (p *pass) renameRounds(ctx context.Context, d *config.Disk, rest []plannedRename, whole []catalog.FolderJob, held bool) ([]plannedRename, error) {
	disk := d.ID
	waits := func(r *catalog.RenameRow, to string) (bool, error) {
		return p.viewHolds(ctx, disk, r.Place, to, r.FileKey.String, &catalog.ViewHold{Since: p.viewSince})
	}
	freed := map[string]bool{}
	for i := range whole {
		freed[whole[i].From] = true
	}
	for {
		for moved := true; moved; {
			moved = false
			var stayed []plannedRename
			for _, r := range rest {
				switch {
				case r.outcome == OutcomeAlready:
					p.operated(Operation{Disk: disk, Kind: KindRename, Path: r.row.Place, To: r.row.Target, Outcome: OutcomeAlready})
					moved = true
				case r.goOn, r.outcome == trash.OutcomePathTaken && isFreed(freed, r.row.Target):
					wait, err := waits(r.row, r.row.Target)
					if err != nil {
						return nil, err
					}
					if wait {
						continue
					}
					p.operated(Operation{Disk: disk, Kind: KindRename, Path: r.row.Place, To: r.row.Target, Outcome: OutcomeToRename})
					freed[r.row.Place] = true
					moved = true
				default:
					stayed = append(stayed, r)
				}
			}
			rest = stayed
		}
		var stuck []int
		for k := range rest {
			if rest[k].outcome == trash.OutcomePathTaken {
				stuck = append(stuck, k)
			}
		}
		i, j := findSwap(len(stuck), func(k int) string { return rest[stuck[k]].row.Place }, func(k int) string { return rest[stuck[k]].row.Target })
		if i < 0 {
			return rest, nil
		}
		r, s := rest[stuck[i]].row, rest[stuck[j]].row
		outcome := OutcomeToRename
		if isOneInode(r, s) {
			outcome = OutcomeAlready
		} else if held {
			return rest, nil
		}
		for _, one := range []struct {
			row *catalog.RenameRow
			to  string
		}{{r, r.Target}, {s, r.Place}} {
			wait, err := waits(one.row, one.to)
			if err != nil {
				return nil, err
			}
			if wait {
				return rest, nil
			}
		}
		p.operated(Operation{Disk: disk, Kind: KindRename, Path: r.Place, To: r.Target, Outcome: outcome})
		p.operated(Operation{Disk: disk, Kind: KindRename, Path: s.Place, To: r.Place, Outcome: outcome})
		// s takes the place of r, from where it waits for its own target, unless that was it.
		after := *s
		after.Place = r.Place
		rest = slices.DeleteFunc(rest, func(q plannedRename) bool { return q.row == r || q.row == s })
		if after.Place != after.Target {
			rest = append(rest, plannedRename{row: &after, outcome: trash.OutcomePathTaken})
			slices.SortFunc(rest, func(a, b plannedRename) int { return strings.Compare(a.row.Place, b.row.Place) })
		}
	}
}
