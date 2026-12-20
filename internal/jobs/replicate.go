package jobs

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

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

// The outcomes of a copy, besides those of the trash it shares (specs.md §14.1).
const (
	OutcomeReplicated  = "replicated"
	OutcomeQueued      = "queued"
	OutcomeToReplicate = "to-replicate"
	OutcomeConflict    = "conflict"
	OutcomeNoRoom      = "no-room"
)

// chunksPerCommit is how many chunk hashes a copy records at a time: 64 MiB (specs.md §14.2).
const chunksPerCommit = 16

// ReplicateOptions is what atoll replicate is asked (specs.md §14.3).
type ReplicateOptions struct {
	Path   string
	Now    bool
	Force  bool
	DryRun bool
}

// ReplicateItem is one job queued or run.
type ReplicateItem struct {
	Path    string
	Disk    string
	Source  string
	Size    int64
	Outcome string
}

// ReplicateSummary is what a run did.
type ReplicateSummary struct {
	Applied bool
	Bytes   int64
	// Failed counts the jobs that ran and ended otherwise than replicated.
	Failed   int
	DiskLost bool
	// Disabled says that replication.enabled is false, so that nothing was queued or copied.
	Disabled bool
	// ClockHeld says that the clock guard stood: with Now or Force, the copies were queued and none made (specs.md
	// §15.6, flaw 93).
	ClockHeld bool
}

// Replicate queues the copies the plan wants of the files at or below a path, and with Now or Force runs
// every job of those files (specs.md §14.3).
func Replicate(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, opts ReplicateOptions, each func(*ReplicateItem) error) (*ReplicateSummary, error) {
	apply := !opts.DryRun
	sum := &ReplicateSummary{Applied: apply}
	if enabled, _ := c.Effective()["replication.enabled"].(bool); !enabled {
		sum.Disabled = true
		return sum, nil
	}
	session, err := trash.Open(ctx, db, c, m, apply)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	defer session.Close()
	r := &replicator{db: db, config: c, machine: m, session: session, now: m.Now(), sum: sum, each: each, force: opts.Force}
	if err := r.positions(ctx); err != nil {
		return nil, err
	}
	below := func(path string) bool {
		return opts.Path == "" || path == opts.Path || strings.HasPrefix(path, opts.Path+"/")
	}
	if opts.Force && apply {
		readable := func(id string) bool {
			handle, err := session.Handle(ctx, id)
			return err == nil && handle != nil && session.Readable(id)
		}
		if err := watch.ReadReplicas(ctx, db, c, m, r.now, readable, below); err != nil {
			return nil, fmt.Errorf("%w", err)
		}
	}
	var planned []watch.PlannedJob
	rep := &watch.Replicate{Release: below, DryRun: !apply, Queue: func(jobs []watch.PlannedJob) error {
		jobs = slices.DeleteFunc(jobs, func(j watch.PlannedJob) bool { return !below(j.Path) })
		planned = append(planned, jobs...)
		if !apply {
			return nil
		}
		return queue(ctx, db, r.now, jobs)
	}}
	if err := watch.SettleFor(ctx, db, c, r.now, rep, session.LeavesWildcards); err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	_, behind := session.ClockBehind()
	switch {
	case !apply:
		err = r.listPlanned(ctx, opts.Path, planned)
	case !opts.Now && !opts.Force:
		err = r.list(plannedItems(planned, OutcomeQueued))
	case behind:
		// While the clock guard stands no copy is made, as its change time would be stamped by a clock behind, which
		// its row would keep: the jobs wait in the queue, listed as such (flaw 93 of conformance/models/README.md, the
		// maintainer's remedy "the copies wait", 2026-12-15; specs.md §15.6).
		sum.ClockHeld = true
		err = r.listQueued(ctx, opts.Path)
	default:
		err = r.runJobs(ctx, opts.Path)
	}
	if err != nil {
		return nil, err
	}
	if err := session.Finish(ctx); err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	sum.DiskLost = session.Lost()
	return sum, nil
}

// queue queues copies the plan wants, each a job and its pending copy (specs.md §14.1).
func queue(ctx context.Context, db *sql.DB, now int64, jobs []watch.PlannedJob) error {
	list := make([]catalog.Queue, 0, len(jobs))
	for i := range jobs {
		list = append(list, catalog.Queue{FileID: jobs[i].FileID, Src: jobs[i].Src, Dst: jobs[i].Dst, Priority: jobs[i].Priority})
	}
	if err := catalog.QueueReplicate(ctx, db, now, list); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

type replicator struct {
	db       *sql.DB
	config   *config.Config
	machine  disks.Machine
	session  *trash.Session
	now      int64
	sum      *ReplicateSummary
	each     func(*ReplicateItem) error
	position map[string]int
	// force runs the copies at the disk's normal I/O priority (specs.md §14).
	force bool
	// on is the session as the copies under way share it, while runAll runs them.
	on *sharedSession
}

// spaceOf gives a disk's free space as its filesystem says it now, and what min_free keeps of it; false when either
// cannot be read, which lets a write through: ENOSPC still keeps the disk's capacity.
func (r *replicator) spaceOf(disk string) (free, reserved int64, ok bool) {
	for i := range r.config.Disks {
		d := &r.config.Disks[i]
		if d.ID != disk {
			continue
		}
		capacity, free, err := r.machine.Space(d.Mount)
		if err != nil {
			return 0, 0, false
		}
		minFree, err := r.config.MinFree()
		if err != nil {
			return 0, 0, false
		}
		reserved, err := minFree.Reserved(capacity)
		if err != nil {
			return 0, 0, false
		}
		return free, reserved, true
	}
	return 0, 0, false
}

// room keeps what a copy knows of its target's free space as it writes: the disk's word at its first look, less what
// the copy wrote since, as a filesystem may count a write only once it is flushed (btrfs does), and the disk's word
// now, for what else wrote there; the lesser holds (specs.md §14.2; conformance/models/README.md, flaw 12).
type room struct {
	looked  bool
	first   int64
	written int64
}

// keeps says whether the target keeps min_free once the copy writes grow bytes more there.
func (m *room) keeps(r *replicator, disk string, grow int64) bool {
	free, reserved, ok := r.spaceOf(disk)
	if !ok {
		return true
	}
	if !m.looked {
		m.looked, m.first = true, free
	}
	return min(free, m.first-m.written)-grow >= reserved
}

func (r *replicator) positions(ctx context.Context) error {
	rows, err := catalog.Disks(ctx, r.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	r.position = make(map[string]int, len(rows))
	for i := range rows {
		r.position[rows[i].ID] = rows[i].Position
	}
	return nil
}

func plannedItems(jobs []watch.PlannedJob, outcome string) []ReplicateItem {
	out := make([]ReplicateItem, 0, len(jobs))
	for i := range jobs {
		out = append(out, ReplicateItem{Path: jobs[i].Path, Disk: jobs[i].Dst, Source: jobs[i].Src, Size: jobs[i].Size, Outcome: outcome})
	}
	return out
}

// listPlanned lists what a dry run would copy: the jobs already queued below the path, and those the plan
// would queue.
func (r *replicator) listPlanned(ctx context.Context, path string, planned []watch.PlannedJob) error {
	queued, err := catalog.ReplicateJobs(ctx, r.db, path)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	items := plannedItems(planned, OutcomeToReplicate)
	for i := range queued {
		items = append(items, ReplicateItem{Path: queued[i].Path, Disk: queued[i].Dst, Source: queued[i].Src, Size: queued[i].Size, Outcome: OutcomeToReplicate})
	}
	return r.list(items)
}

// listQueued lists every job of the files below the path as queued.
func (r *replicator) listQueued(ctx context.Context, path string) error {
	queued, err := catalog.ReplicateJobs(ctx, r.db, path)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	items := make([]ReplicateItem, 0, len(queued))
	for i := range queued {
		items = append(items, ReplicateItem{Path: queued[i].Path, Disk: queued[i].Dst, Source: queued[i].Src, Size: queued[i].Size, Outcome: OutcomeQueued})
	}
	return r.list(items)
}

// list gives items by path in byte order, then by the target's position (specs.md §14.3).
func (r *replicator) list(items []ReplicateItem) error {
	slices.SortStableFunc(items, func(a, b ReplicateItem) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(r.position[a.Disk], r.position[b.Disk]))
	})
	for i := range items {
		if err := r.give(&items[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *replicator) give(item *ReplicateItem) error {
	switch item.Outcome {
	case OutcomeReplicated, OutcomeQueued, OutcomeToReplicate:
		r.sum.Bytes += item.Size
	default:
		r.sum.Failed++
	}
	return r.each(item)
}

// runJobs runs every job of the files below the path, several at once as their disks allow (specs.md §14), and lists
// each in the order of their lines.
func (r *replicator) runJobs(ctx context.Context, path string) error {
	list, err := catalog.ReplicateJobs(ctx, r.db, path)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	next := func(context.Context) ([]catalog.ReplicateJob, error) {
		page := list
		list = nil
		return page, nil
	}
	never := func(*catalog.ReplicateJob) bool { return false }
	return r.runAll(ctx, next, never, func(job *catalog.ReplicateJob, outcome string) error {
		return r.give(&ReplicateItem{Path: job.Path, Disk: job.Dst, Source: job.Src, Size: job.Size, Outcome: outcome})
	})
}

// errDropped says that a copy was dropped, with the outcome it ends with.
type errDropped struct{ outcome string }

func (e *errDropped) Error() string { return e.outcome }

// runOn runs one job as one operation create (specs.md §14.2), on the handles prepare opened. An error is one of the
// catalog, which ends the command; what a disk answers is an outcome. Copies beside it may run at once: what it asks the
// session goes through r.on, and what makes or removes a name on its target holds that disk's lock of names.
func (r *replicator) runOn(ctx context.Context, job *catalog.ReplicateJob, dst, src *ops.Disk) (string, error) {
	file, err := catalog.FileByID(ctx, r.db, job.FileID)
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	row, ok := sourceRow(file, job.Src)
	if !ok {
		// The plan chose a copy that no longer qualifies: the next plan chooses again.
		if err := catalog.EndJob(ctx, r.db, job); err != nil {
			return "", fmt.Errorf("catalog: %w", err)
		}
		return trash.OutcomeChanged, nil
	}
	// What visibly stands in the way ends the job before anything is copied; what comes after the look is
	// found at the rename.
	target, missing, err := dst.LookAtTarget(job.Path)
	switch {
	case errors.Is(err, ops.ErrDiskLost):
		if err := r.on.Lose(ctx, job.Dst, err); err != nil {
			return "", fmt.Errorf("%w", err)
		}
		return trash.OutcomeIOError, nil
	case err != nil:
		return trash.OutcomeIOError, nil //nolint:nilerr // a look that fails is this job's outcome
	case target != ops.TargetFree:
		if err := catalog.EndJob(ctx, r.db, job); err != nil {
			return "", fmt.Errorf("catalog: %w", err)
		}
		return obstacleOutcome(target), nil
	}
	resume := job.Part != ""
	if !resume {
		if outcome, err := r.lookAtSource(ctx, job, file, src, row); err != nil || outcome != "" {
			return outcome, err
		}
	}
	if outcome, err := r.lookForModels(ctx, job, file, src, row, missing); err != nil || outcome != "" {
		return outcome, err
	}
	// A copy beside it lost one of its disks since it started: it is journaled nothing, as one that starts now would not
	// run.
	if lostSrc, lostDst := r.halted(job); lostSrc || lostDst {
		return OutcomeUnavailable, nil
	}
	op, err := catalog.BeginCreate(ctx, r.db, job, r.now)
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	r.machine.Checkpoint("journaled")
	c := &copier{r: r, job: job, op: op, dst: dst, src: src, row: row, file: file, hash: file.Hash}
	if !r.force {
		restore, err := fsx.LowIOPriority()
		if err != nil {
			slog.Warn("a copy runs at the disk's normal I/O priority", "error", err)
		} else {
			defer restore()
		}
	}
	moved, err := c.copy(ctx, resume)
	if err == nil {
		outcome, err := r.commit(ctx, job, op, moved)
		if err == nil && len(c.refused) > 0 {
			// The copy is made all the same: what its filesystem refused is said, never made stale (specs.md §14).
			slog.Warn("a copy keeps no extended attribute its filesystem refuses", "disk", op.Disk, "path", job.Path, "names", c.refused)
			if err := catalog.WriteXattrKept(ctx, r.db, op, c.refused, r.machine.Now()); err != nil {
				return "", fmt.Errorf("catalog: %w", err)
			}
		}
		return outcome, err
	}
	var dropped *errDropped
	switch {
	case errors.As(err, &dropped):
		return dropped.outcome, nil
	case errors.Is(err, errCatalog):
		return "", err
	default:
		return r.failed(ctx, job, op, dst, err)
	}
}

var errCatalog = errors.New("catalog")

// lookAtSource looks at the source of a copy that starts from nothing before anything is journaled: one gone, or no
// longer what its row says, ends the run as changed and waits settle, and one that cannot be read as io-error, with
// nothing journaled or made, as a source a guard holds may stay so for days and must not cost an operation at each
// try (specs.md §14.2). One whose name holds no regular file any more is no source: the copy is read from another, where
// there is one, an *errReadFrom. An empty outcome says that the copy may begin.
func (r *replicator) lookAtSource(ctx context.Context, job *catalog.ReplicateJob, file *catalog.FileRow, src *ops.Disk, row *catalog.KnownCopy) (string, error) {
	f, _, err := src.OpenSource(row.Path, row)
	switch {
	case err == nil:
		_ = f.Close()
		return "", nil
	case errors.Is(err, ops.ErrGone):
		noFile, err := src.NoFileAt(row.Path)
		if err != nil {
			return r.sourceUnread(ctx, job, row, err)
		}
		if noFile {
			if err := r.readFromAnother(ctx, job, file, "its source holds no file at its name"); err != nil {
				return "", err
			}
		}
		if err := catalog.RetryJob(ctx, r.db, job, sql.NullInt64{Int64: r.machine.Now() + settleOf(r.config, job).Nanoseconds(), Valid: true}, false); err != nil {
			return "", fmt.Errorf("catalog: %w", err)
		}
		return trash.OutcomeChanged, nil
	}
	return r.sourceUnread(ctx, job, row, err)
}

// errReadFrom says that a copy that began nothing is to be read from another disk, which its job names by now.
type errReadFrom struct{ disk string }

func (e *errReadFrom) Error() string { return "to be read from " + e.disk }

// readFromAnother looks for another copy of a file to read a copy from, where the name of the one its plan chose holds
// no regular file: what took that name is only reported, and the plan, which reads the catalog, would choose it again at
// each pass (specs.md §13.4, §14.2; conformance/models/README.md, flaw 129, the maintainer's remedy of 2026-12-19,
// "another source"); or where its disk cannot be read: the plan keeps the pending copy, which counts, and chooses its
// source no more (flaw 139). The copies a plan may read from are looked at in its order, and the first that is as its
// row says is the one, an *errReadFrom: nil says that there is none. A disk that cannot be relied on is lost.
func (r *replicator) readFromAnother(ctx context.Context, job *catalog.ReplicateJob, file *catalog.FileRow, why string) error {
	list, err := r.otherSources(ctx, job, file)
	if err != nil {
		return err
	}
	for _, id := range list {
		row, ok := sourceRow(file, id)
		if !ok {
			continue
		}
		there, err := r.isThere(ctx, id, row)
		if err != nil {
			return err
		}
		if !there {
			continue
		}
		slog.Warn("a copy is read from another source", "why", why, "disk", job.Src, "path", row.Path, "from", id)
		if err := catalog.ReadFrom(ctx, r.db, job, id); err != nil {
			return fmt.Errorf("%w: %w", errCatalog, err)
		}
		return &errReadFrom{id}
	}
	return nil
}

// otherSources gives the disks of the other copies of a file a plan may read from, the best first.
func (r *replicator) otherSources(ctx context.Context, job *catalog.ReplicateJob, file *catalog.FileRow) ([]string, error) {
	rows, err := catalog.Disks(ctx, r.db)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errCatalog, err)
	}
	states := make(map[string]solver.DiskState, len(rows))
	for i := range rows {
		states[rows[i].ID] = solver.DiskState(rows[i].State)
	}
	aside := watch.AsideDisks(file, states)
	var from []*solver.Disk
	for i := range r.config.Disks {
		d := &r.config.Disks[i]
		if d.ID == job.Src || d.ID == job.Dst || slices.Contains(aside, d.ID) || !solver.ReadsFrom(states[d.ID]) || !r.on.Readable(d.ID) {
			continue
		}
		from = append(from, &solver.Disk{ID: d.ID, Position: i, State: states[d.ID], Role: d.Role})
	}
	slices.SortFunc(from, func(a, b *solver.Disk) int {
		if solver.BetterSource(a, b) {
			return -1
		}
		return 1
	})
	out := make([]string, 0, len(from))
	for _, d := range from {
		out = append(out, d.ID)
	}
	return out, nil
}

// isThere says whether a copy is at its name as its row says, on a disk the copy that asks neither reads nor writes yet,
// which counts as in use meanwhile, as for the model of a folder (modelOn).
func (r *replicator) isThere(ctx context.Context, id string, row *catalog.KnownCopy) (bool, error) {
	r.on.use(id)
	there, err := r.lookAtCopy(ctx, id, row)
	if released := r.on.release(ctx, id); released != nil && err == nil {
		err = fmt.Errorf("%w: %w", errCatalog, released)
	}
	return there, err
}

func (r *replicator) lookAtCopy(ctx context.Context, id string, row *catalog.KnownCopy) (bool, error) {
	handle, err := r.on.Handle(ctx, id)
	switch {
	case err != nil:
		return false, fmt.Errorf("%w: %w", errCatalog, err)
	case handle == nil:
		return false, nil
	}
	f, _, err := handle.OpenSource(row.Path, row)
	switch {
	case err == nil:
		_ = f.Close()
		return true, nil
	case errors.Is(err, ops.ErrDiskLost):
		if lost := r.on.Lose(ctx, id, err); lost != nil {
			return false, fmt.Errorf("%w: %w", errCatalog, lost)
		}
	}
	return false, nil
}

// sourceUnread ends, as io-error with nothing journaled or made, the run of a copy whose source could not be looked at:
// its disk is lost when it cannot be relied on, and the job waits for the next run, its part kept.
func (r *replicator) sourceUnread(ctx context.Context, job *catalog.ReplicateJob, row *catalog.KnownCopy, cause error) (string, error) {
	if fsx.IsDiskLost(cause) || errors.Is(cause, ops.ErrDiskLost) {
		if err := r.on.Lose(ctx, job.Src, cause); err != nil {
			return "", fmt.Errorf("%w", err)
		}
	}
	slog.Warn("a source cannot be read", "disk", job.Src, "path", row.Path, "error", cause)
	return r.waitAgain(ctx, job)
}

// waitAgain puts a job back in the queue, one attempt more and its part kept, and ends this one as io-error.
func (r *replicator) waitAgain(ctx context.Context, job *catalog.ReplicateJob) (string, error) {
	if err := catalog.RetryJob(ctx, r.db, job, r.putBackAt(job), true); err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	return trash.OutcomeIOError, nil
}

// putBackAt says when a job put back after io-error or no-room is due again (specs.md §14.1; the maintainer,
// 2026-12-10): once its wait is over, counted from now and with this attempt, and with no settle at any time, as a job
// with no time of its own.
func (r *replicator) putBackAt(job *catalog.ReplicateJob) sql.NullInt64 {
	wait := waitAfter(settleOf(r.config, job), job.Attempts+1)
	if wait <= 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: r.machine.Now() + wait.Nanoseconds(), Valid: true}
}

// errModelAway says that a disk away holds, as the catalog says, the folder a parent of a copy is to be made like.
var errModelAway = errors.New("the disk is away, and the catalog says it holds the folder")

// model is what a parent a copy makes is to be like (specs.md §14.2).
type model struct {
	// like is the folder it is made like, nil for none: then it is made 0755.
	like *fsx.Stat
	// waitFor names the disk the copy is to wait for, with why: a look there failed, or it is away and the catalog says
	// it holds the folder.
	waitFor string
	why     error
}

// lookForModels looks for the model of each parent a copy is to make, before anything is copied or journaled: a copy
// that is to wait for a disk ends its run as io-error, as one whose source cannot be read does, so that a disk away for
// days costs a look at each run, never a copy read again. The look is made again at the rename, under the lock of the
// target's names, as what it finds may change meanwhile (specs.md §14.2). An empty outcome says that the copy may begin.
func (r *replicator) lookForModels(ctx context.Context, job *catalog.ReplicateJob, file *catalog.FileRow, src *ops.Disk, row *catalog.KnownCopy, missing []string) (string, error) {
	for _, folder := range missing {
		m, err := r.folderModel(ctx, job, file, src, folder)
		switch {
		case errors.Is(err, errCatalog):
			return "", err
		case err != nil:
			return r.sourceUnread(ctx, job, row, err)
		case m.waitFor != "":
			warnWaits(job, folder, &m)
			return r.waitAgain(ctx, job)
		}
	}
	return "", nil
}

func warnWaits(job *catalog.ReplicateJob, folder string, m *model) {
	slog.Warn("a copy waits for the disk that may hold the model of a folder it makes", "disk", job.Dst, "path", job.Path,
		"folder", folder, "for", m.waitFor, "error", m.why)
}

// folderModel finds the folder a parent a copy makes is to be like (specs.md §14.2): the same folder on the source's disk;
// when that disk holds none, as a copy behind at its old path does not, on the first other disk present by position whose
// copy of the file is at its path, the folder the file sits in, as §15.12's step 3 prefers it, then on any other disk
// present by position. When none holds it and the catalog says a disk away does, the copy waits for that disk, as a folder
// made with no model would stay open for good; so it does when a look at another disk fails, as nothing can be said then
// of the mode the folder should have. Only when no disk holds it is it made with no model (the maintainer, 2026-11-21). An
// error is the source's, or wraps errCatalog.
func (r *replicator) folderModel(ctx context.Context, job *catalog.ReplicateJob, file *catalog.FileRow, src *ops.Disk, folder string) (model, error) {
	like, err := src.FolderInfo(folder)
	if err != nil || like != nil {
		return model{like: like}, err //nolint:wrapcheck // the source's own, which its caller tells apart
	}
	for _, id := range r.modelDisks(job, file) {
		if !r.on.Readable(id) {
			continue
		}
		m, err := r.modelOn(ctx, id, folder)
		if err != nil || m.like != nil || m.waitFor != "" {
			return m, err
		}
	}
	held, err := catalog.FolderDisks(ctx, r.db, folder)
	if err != nil {
		return model{}, fmt.Errorf("%w: %w", errCatalog, err)
	}
	for _, id := range held {
		if id != job.Src && id != job.Dst && r.away(id) {
			return model{waitFor: id, why: errModelAway}, nil
		}
	}
	return model{}, nil
}

// modelDisks gives the disks a copy looks at for the model of a folder once its source's holds none, by position: those
// whose copy of the file is at its path first, then the others, the source and the target left out.
func (r *replicator) modelDisks(job *catalog.ReplicateJob, file *catalog.FileRow) []string {
	sits := map[string]bool{}
	if file != nil {
		for i := range file.Copies {
			if c := &file.Copies[i]; c.OldPath == nil && c.State != "pending" {
				sits[c.Disk] = true
			}
		}
	}
	var first, then []string
	for i := range r.config.Disks {
		switch id := r.config.Disks[i].ID; {
		case id == job.Src || id == job.Dst:
		case sits[id]:
			first = append(first, id)
		default:
			then = append(then, id)
		}
	}
	return append(first, then...)
}

// modelOn looks at a folder on a disk the copy neither reads nor writes, which counts as in use meanwhile, so that its
// handle is not closed under the look by a copy beside this one that loses it. A look that fails, or a disk that cannot
// be reached, is one the copy waits for, the disk lost when it cannot be relied on (invariant 4). An error is the
// catalog's.
func (r *replicator) modelOn(ctx context.Context, id, folder string) (model, error) {
	r.on.use(id)
	m, err := r.lookAtModel(ctx, id, folder)
	if released := r.on.release(ctx, id); released != nil && err == nil {
		err = fmt.Errorf("%w: %w", errCatalog, released)
	}
	return m, err
}

func (r *replicator) lookAtModel(ctx context.Context, id, folder string) (model, error) {
	handle, err := r.on.Handle(ctx, id)
	switch {
	case err != nil:
		return model{}, fmt.Errorf("%w: %w", errCatalog, err)
	case handle == nil:
		return model{waitFor: id, why: errors.New("the disk cannot be reached")}, nil
	}
	like, err := handle.FolderInfo(folder)
	switch {
	case err == nil:
		return model{like: like}, nil
	case errors.Is(err, ops.ErrDiskLost):
		if lost := r.on.Lose(ctx, id, err); lost != nil {
			return model{}, fmt.Errorf("%w: %w", errCatalog, lost)
		}
	}
	return model{waitFor: id, why: err}, nil
}

// away says that a disk is away: one of the configuration, not failed, that this run cannot read, as one missing or lost
// since the run began. A failed disk is never read again, and one the configuration no longer lists is retired: neither
// comes back of itself, and a copy that waited for one would leave its file a copy short for good.
func (r *replicator) away(id string) bool {
	for i := range r.config.Disks {
		if d := &r.config.Disks[i]; d.ID == id {
			return d.State != config.DiskFailed && !r.on.Readable(id)
		}
	}
	return false
}

// handles opens the target and the source, or says why a job cannot run in this run. The target is asked again
// whether it can be written to once opened: the run confirms a disk as it first opens it, and one its filesystem
// remounted read-only since the run began is found so then (the maintainer's remedy of 2026-12-05; before, the copy
// that opened it first was journaled and went on until its first write failed, io-error).
func (r *replicator) handles(ctx context.Context, job *catalog.ReplicateJob) (dst, src *ops.Disk, outcome string, err error) {
	if !r.on.Writable(job.Dst) || !r.on.Readable(job.Src) {
		return nil, nil, OutcomeUnavailable, nil
	}
	if dst, err = r.on.Handle(ctx, job.Dst); err != nil || dst == nil || !r.on.Writable(job.Dst) {
		return nil, nil, OutcomeUnavailable, err
	}
	if src, err = r.on.Handle(ctx, job.Src); err != nil || src == nil {
		return nil, nil, OutcomeUnavailable, err
	}
	return dst, src, "", nil
}

// sourceRow gives what the catalog says of the copy a job reads, while it is one to read from (§13.4): not one whose
// clock runs, as nothing is at its name until its file is decided.
func sourceRow(f *catalog.FileRow, disk string) (*catalog.KnownCopy, bool) {
	if f == nil {
		return nil, false
	}
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Disk != disk {
			continue
		}
		if (c.State != "ok" && c.State != "surplus") || !c.Size.Valid || !c.FileKey.Valid || c.GoneNS.Valid {
			return nil, false
		}
		place := c.Place(f)
		return &catalog.KnownCopy{Path: place, FilePath: f.Path, FileID: f.ID, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, FileKey: c.FileKey}, true
	}
	return nil, false
}

// commit records a copy at its name (specs.md §14.2): what its part was when verified, with the change time the look
// right after the rename found when nothing else moved, so that a write into the copy since its name appeared reads as
// an edit at the next look.
func (r *replicator) commit(ctx context.Context, job *catalog.ReplicateJob, op *catalog.Op, moved *ops.Moved) (string, error) {
	placed, err := ops.LookOf(&moved.Placed)
	if err != nil {
		return "", fmt.Errorf("replicate: %w", err)
	}
	if job.Look == nil {
		return "", fmt.Errorf("replicate: %q: nothing recorded of the part verified", job.Path)
	}
	row := ops.CreatedRow(job.Look, &placed)
	made := ops.NewCopyFrom(job.Path, strconv.FormatUint(moved.Placed.Ino, 10), &row)
	// The time it is now, not when the run began: a run can last hours, and the copy is seen and verified as it ends.
	if err := catalog.FinishCreate(ctx, r.db, op, job, made, r.machine.Now(), false); err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	r.on.MarkChanged()
	return OutcomeReplicated, nil
}

// failed says what an error a disk gave leaves: a disk that cannot be relied on keeps the operation
// planned, for the reprise; anything else is resolved at once, as a reprise would (specs.md §14.2, §17.1).
func (r *replicator) failed(ctx context.Context, job *catalog.ReplicateJob, op *catalog.Op, dst *ops.Disk, cause error) (string, error) {
	if errors.Is(cause, ops.ErrDiskLost) {
		if err := r.on.Lose(ctx, op.Disk, cause); err != nil {
			return "", fmt.Errorf("%w", err)
		}
		return trash.OutcomeIOError, nil
	}
	slog.Warn("a copy did not happen", "disk", op.Disk, "op", op.ID, "error", cause)
	names := r.on.namesOf(op.Disk)
	names.Lock()
	finished, err := dst.ResolveNow(ctx, r.db, op, r.now, 0)
	names.Unlock()
	switch {
	case errors.Is(err, ops.ErrDiskLost):
		if err := r.on.Lose(ctx, op.Disk, err); err != nil {
			return "", fmt.Errorf("%w", err)
		}
		return trash.OutcomeIOError, nil
	case err != nil:
		// The operation stays planned, for the next reprise: an outcome of this job, not of the command.
		slog.Warn("an operation stays planned", "disk", op.Disk, "op", op.ID, "error", err)
		return trash.OutcomeIOError, nil //nolint:nilerr // what stays planned is the job's outcome
	case finished:
		r.on.MarkChanged()
		return OutcomeReplicated, nil
	}
	// The reprise put the job back in the queue: this one counts as an attempt, and the job keeps what the reprise left
	// of its part, never the part this run read before it: one the reprise dropped as not the operation's stays dropped.
	if err := catalog.RetryJobAsLeft(ctx, r.db, job, r.putBackAt(job)); err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	return trash.OutcomeIOError, nil
}

// copier is one operation create, from its part to the copy at its name.
type copier struct {
	r    *replicator
	job  *catalog.ReplicateJob
	op   *catalog.Op
	dst  *ops.Disk
	src  *ops.Disk
	row  *catalog.KnownCopy
	file *catalog.FileRow
	hash []byte
	// refused holds the extended attributes of the source the target's filesystem refused, in byte order.
	refused []string
}

// copy runs the steps of specs.md §14.2 up to the copy at its name. An *errDropped is a copy dropped, the
// operation undone and the job ended or put back, with its outcome; an error wrapping errCatalog ends the
// command; any other is what a disk gave.
func (c *copier) copy(ctx context.Context, resume bool) (*ops.Moved, error) {
	part, start, err := c.openPart(ctx, resume)
	if err != nil {
		return nil, err
	}
	closed := false
	defer func() {
		if !closed {
			_ = part.Close()
		}
	}()
	source, read, err := c.src.OpenSource(c.row.Path, c.row)
	switch {
	case errors.Is(err, ops.ErrGone):
		return nil, c.drop(ctx, trash.OutcomeChanged, true)
	case err != nil:
		return nil, c.sourceFailed(ctx, err)
	}
	defer func() { _ = source.Close() }()
	if err := c.fill(ctx, part, source, start, &read, resume); err != nil {
		return nil, err
	}
	c.r.machine.Checkpoint("copied")
	// A source a copy beside this one lost says nothing of the file now: it is read again by the next run. A target lost
	// so is written no more.
	switch lostSrc, lostDst := c.r.halted(c.job); {
	case lostDst:
		return nil, fmt.Errorf("%w: %w", ops.ErrDiskLost, errHalted)
	case lostSrc:
		return nil, c.sourceFailed(ctx, fmt.Errorf("%w: %w", ops.ErrDiskLost, errHalted))
	}
	switch still, err := c.src.SourceStill(c.row.Path, &read); {
	case err != nil:
		return nil, c.sourceFailed(ctx, err)
	case !still:
		return nil, c.drop(ctx, trash.OutcomeChanged, true)
	}
	attrs, err := source.Xattrs(fsx.UserNamespace)
	if err != nil {
		return nil, c.sourceFailed(ctx, err)
	}
	if err := c.restore(part, &read, attrs); err != nil {
		return nil, err
	}
	whole, err := c.verify(ctx, part, read.Size)
	if err != nil {
		return nil, err
	}
	c.r.machine.Checkpoint("verified")
	if c.hash != nil && string(c.hash) != string(whole) {
		return nil, c.notItsFiles(ctx, source, &read)
	}
	closed = true
	if err := part.Close(); err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return c.place(ctx)
}

// openPart makes the part, or opens the one the job resumes and keeps what of it still matches the hashes
// recorded: the copy goes on from the first chunk missing or wrong (specs.md §14). A part Atoll's own view wrote in
// parallel has no hash recorded, and goes on from its start, each chunk compared with the source's (specs.md §12.3).
func (c *copier) openPart(ctx context.Context, resume bool) (*ops.Part, int, error) {
	if resume {
		// The part is the file whose inode Atoll last recorded at its name, as made, as Atoll's own view made it in
		// parallel, or as resumed since.
		key, err := catalog.PartKey(ctx, c.r.db, c.op.Disk, c.op.Path2)
		if err != nil {
			return nil, 0, fmt.Errorf("%w: %w", errCatalog, err)
		}
		trusted := trustedOwners(c.r.config)
		part, err := c.openOrMake(func(op *ops.Op) (*ops.Part, error) { return c.dst.OpenPart(op, key, trusted) })
		switch {
		case errors.Is(err, ops.ErrNotItsPart):
			// What may not be the part is never written to: its name is freed, as the cleaning of tmp/ frees a name no
			// job owns, and the part made again there from nothing.
			slog.Warn("a copy does not resume its part, which may not be the part, and makes it again", "disk", c.op.Disk, "path", c.job.Path, "error", err)
			if _, err := c.openOrMake(func(op *ops.Op) (*ops.Part, error) { return nil, c.dst.DropPart(op.Path2) }); err != nil {
				return nil, 0, err
			}
		case err == nil:
			if err := catalog.SetCreateKey(ctx, c.r.db, c.op, strconv.FormatUint(part.Stat.Ino, 10)); err != nil {
				_ = part.Close()
				return nil, 0, fmt.Errorf("%w: %w", errCatalog, err)
			}
			start, err := c.kept(ctx, part)
			if err != nil {
				_ = part.Close()
				return nil, 0, err
			}
			return part, start, nil
		case !errors.Is(err, ops.ErrGone):
			return nil, 0, err
		}
		// Gone since, or not the part: it is made again, from nothing.
		if err := catalog.DropChunksFrom(ctx, c.r.db, c.job.ID, 0); err != nil {
			return nil, 0, fmt.Errorf("%w: %w", errCatalog, err)
		}
	}
	part, err := c.openOrMake(c.dst.MakePart)
	switch {
	case err != nil && isNoRoom(err):
		// No block or no inode left for the part, or for its folder: no room, as when a write to it finds none.
		return nil, 0, c.drop(ctx, OutcomeNoRoom, true)
	case err != nil:
		return nil, 0, err
	}
	if err := catalog.SetCreateKey(ctx, c.r.db, c.op, strconv.FormatUint(part.Stat.Ino, 10)); err != nil {
		_ = part.Close()
		return nil, 0, fmt.Errorf("%w: %w", errCatalog, err)
	}
	return part, 0, nil
}

// trustedOwners gives the accounts whose folders of a disk Atoll takes as its own (specs.md §10): root's, the one this
// process runs as, and the catalog's owner.
func trustedOwners(c *config.Config) []uint32 {
	file, _ := c.Effective()["catalog"].(string)
	return ops.TrustedOwners(file)
}

// openOrMake opens or makes the part with the target's lock of names held: tmp/ may be made then.
func (c *copier) openOrMake(open func(*ops.Op) (*ops.Part, error)) (*ops.Part, error) {
	names := c.r.on.namesOf(c.op.Disk)
	names.Lock()
	defer names.Unlock()
	return open(c.op)
}

// kept re-reads a part chunk by chunk against the hashes recorded, and gives the first chunk to copy. What the part
// holds past it stays, for fill to compare with the source rather than write again.
func (c *copier) kept(ctx context.Context, part *ops.Part) (int, error) {
	recorded, err := catalog.JobChunks(ctx, c.r.db, c.job.ID)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errCatalog, err)
	}
	buf := make([]byte, integrity.ChunkSize)
	good := 0
	for ; good*integrity.HashSize < len(recorded); good++ {
		// A part of tens of GiB takes minutes to read again: canceled, the re-read stops at the next chunk, and the
		// chunks recorded stay for the next run to resume from (CLAUDE.md: every long loop can be canceled).
		if err := ctx.Err(); err != nil {
			return 0, fmt.Errorf("replicate: %w", err)
		}
		n, err := part.ReadAt(buf, int64(good)*integrity.ChunkSize)
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, c.partUnread(ctx, good, err)
		}
		sum := integrity.ChunkSum(buf[:n])
		if n == 0 || string(sum[:]) != string(recorded[good*integrity.HashSize:(good+1)*integrity.HashSize]) {
			break
		}
	}
	if err := catalog.DropChunksFrom(ctx, c.r.db, c.job.ID, good); err != nil {
		return 0, fmt.Errorf("%w: %w", errCatalog, err)
	}
	return good, nil
}

// fill copies the source into the part from a chunk on, and records each chunk's hash as it goes. A part resumed is
// compared with the source chunk by chunk, and written only where it differs, as one the view wrote in parallel holds
// the source's bytes already; what it holds past the source's size goes. A chunk the source holds as a hole whole, and
// that reads as zeros, is not written to a new part, which keeps the hole and takes its size from ftruncate at the end
// (scrutineer's finding 14, the maintainer's remedy). Either way, the re-read without cache checks every chunk against
// the source's hashes afterwards (specs.md §14, steps 3 and 5).
func (c *copier) fill(ctx context.Context, part *ops.Part, source fsx.File, start int, read *fsx.Stat, compare bool) error {
	size := read.Size
	buf := make([]byte, integrity.ChunkSize)
	var held []byte
	if compare {
		held = make([]byte, integrity.ChunkSize)
	}
	var hashes []byte
	first := start
	// What the part holds past which a write takes room on its disk: each such write checks min_free first, so that no
	// copy takes its disk past it, whatever else wrote there since the plan, as the view's parts do (specs.md §14;
	// conformance/models/README.md, flaw 12). A hole the part keeps counts as written: its filesystem may write the
	// zeros there all the same, as NTFS does for a file it does not hold as sparse, and the copy's placement counted it.
	end := part.Stat.Size
	var space room
	// data is where the source's data goes on, as its last look found it: a chunk that ends before it is a hole. zero
	// is a chunk of zeros, and zeroSum its hash, once a hole needs them.
	data := int64(-1)
	// blind says that the source's holes cannot be looked for, on a disk that confirms: it is read as data from there.
	blind := false
	var zero []byte
	var zeroSum *[integrity.HashSize]byte
	record := func() error {
		if err := catalog.RecordChunks(ctx, c.r.db, c.job.ID, first, hashes); err != nil {
			return fmt.Errorf("%w: %w", errCatalog, err)
		}
		first += len(hashes) / integrity.HashSize
		hashes = hashes[:0]
		return nil
	}
	for idx := start; int64(idx)*integrity.ChunkSize < size; idx++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("replicate: %w", err)
		}
		switch lostSrc, lostDst := c.r.halted(c.job); {
		case lostDst:
			return fmt.Errorf("%w: %w", ops.ErrDiskLost, errHalted)
		case lostSrc:
			return c.sourceFailed(ctx, fmt.Errorf("%w: %w", ops.ErrDiskLost, errHalted))
		}
		off := int64(idx) * integrity.ChunkSize
		want := min(integrity.ChunkSize, size-off)
		if data < off && !blind {
			next, err := source.NextData(off)
			if err != nil {
				if err := c.holesUnread(ctx, idx, err); err != nil {
					return err
				}
				blind = true
			}
			data = next
		}
		if blind {
			data = off
		}
		n, err := source.ReadAt(buf[:want], off)
		if err != nil && !errors.Is(err, io.EOF) {
			// A read that fails is read once more past the cache, on a disk that still confirms.
			if n, err = c.readAgain(ctx, source, read, buf[:want], off, idx, err); err != nil {
				return err
			}
		}
		if int64(n) < want {
			// Shorter than when it was opened: it changed meanwhile.
			return c.drop(ctx, trash.OutcomeChanged, true)
		}
		// A hole is one only if it reads as zeros: a filesystem that called data a hole, as OpenZFS did for data not yet
		// written out (2023), loses nothing.
		hole := data >= off+want
		if hole {
			if zero == nil {
				zero = make([]byte, integrity.ChunkSize)
			}
			hole = bytes.Equal(buf[:n], zero[:n])
		}
		same := false
		if compare {
			m, err := part.ReadAt(held[:n], off)
			if err != nil && !errors.Is(err, io.EOF) {
				return c.partUnread(ctx, idx, err)
			}
			// A hole is what the part holds when that reads as zeros as far as it goes: past it, the ftruncate below
			// gives zeros.
			same = (m == n || hole) && bytes.Equal(held[:m], buf[:m])
		}
		if !same && (compare || !hole) {
			grow := max(off+int64(n)-end, 0)
			if grow > 0 && !space.keeps(c.r, c.op.Disk, grow) {
				return c.drop(ctx, OutcomeNoRoom, true)
			}
			if _, err := part.WriteAt(buf[:n], off); err != nil {
				if isNoRoom(err) {
					return c.drop(ctx, OutcomeNoRoom, true)
				}
				return classifyDisk(err)
			}
			end = max(end, off+int64(n))
			space.written += grow
		}
		if hole && n == integrity.ChunkSize {
			if zeroSum == nil {
				sum := integrity.ChunkSum(zero)
				zeroSum = &sum
			}
			hashes = append(hashes, zeroSum[:]...)
		} else {
			sum := integrity.ChunkSum(buf[:n])
			hashes = append(hashes, sum[:]...)
		}
		if len(hashes) == chunksPerCommit*integrity.HashSize {
			if err := record(); err != nil {
				return err
			}
		}
	}
	// What the source holds as a hole at its end, the part takes by ftruncate, its room counted as a write's.
	if compare || end < size {
		if grow := size - end; grow > 0 && !space.keeps(c.r, c.op.Disk, grow) {
			return c.drop(ctx, OutcomeNoRoom, true)
		}
		if err := part.Truncate(size); err != nil {
			if isNoRoom(err) {
				return c.drop(ctx, OutcomeNoRoom, true)
			}
			return classifyDisk(err)
		}
	}
	return record()
}

// restore gives the part the source's times and attributes, never its creation time, and syncs it
// (specs.md §14, step 4). What the target's filesystem cannot hold is clamped, and read back at the end. The user.
// extended attributes it is given are the source's, attrs; one the target's filesystem refuses is left out and noted,
// and the copy is made all the same.
func (c *copier) restore(part *ops.Part, read *fsx.Stat, attrs map[string][]byte) error {
	if err := part.SetTimes(fsx.OmitTime, read.Mtime); err != nil {
		return classifyDisk(err)
	}
	// The owner first: a change of owner takes the setuid and setgid bits off a file, so a mode set before it would
	// lose them. And a copy that could not take its source's owner does not keep the bits that would run it as
	// another's.
	mode := read.Mode
	if err := part.SetOwner(read.Uid, read.Gid); err != nil {
		if fsx.IsDiskLost(err) {
			return classifyDisk(err)
		}
		slog.Warn("a copy keeps another owner", "disk", c.op.Disk, "path", c.job.Path, "error", err)
		mode &^= 0o6000
	}
	if err := part.SetMode(mode); err != nil {
		return classifyDisk(err)
	}
	if err := c.giveXattrs(part, attrs); err != nil {
		return err
	}
	if err := part.Sync(); err != nil {
		return fmt.Errorf("%w: %w", ops.ErrDiskLost, err)
	}
	return nil
}

// giveXattrs gives the part the source's user. extended attributes, and takes off any other it holds, as a part
// resumed may hold those of an earlier try (specs.md §14). What its filesystem refuses is left out, and noted.
func (c *copier) giveXattrs(part *ops.Part, attrs map[string][]byte) error {
	have, err := part.Xattrs(fsx.UserNamespace)
	if err != nil {
		return classifyDisk(err)
	}
	plan := solver.PlanXattrs(attrs, have)
	c.refused = nil
	for _, name := range plan.Remove {
		if err := part.RemoveXattr(name); err != nil && !fsx.IsNoXattr(err) && !fsx.IsXattrRefused(err) {
			return classifyDisk(err)
		}
	}
	for _, name := range plan.Set {
		switch err := part.SetXattr(name, attrs[name], 0); {
		case err == nil:
		case fsx.IsDiskLost(err):
			return classifyDisk(err)
		case fsx.IsXattrRefused(err):
			c.refused = append(c.refused, name)
		default:
			return classifyDisk(err)
		}
	}
	return nil
}

// verify re-reads the part without its cache, each chunk against its hash, and gives the whole-file hash,
// which is recorded before anything is renamed (specs.md §14, step 5).
func (c *copier) verify(ctx context.Context, part *ops.Part, size int64) ([]byte, error) {
	if err := part.DropCache(); err != nil {
		return nil, classifyDisk(err)
	}
	recorded, err := catalog.JobChunks(ctx, c.r.db, c.job.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errCatalog, err)
	}
	h, err := integrity.NewHasher(integrity.ChunkSize)
	if err != nil {
		return nil, fmt.Errorf("replicate: %w", err)
	}
	buf := make([]byte, integrity.ChunkSize)
	var off int64
	for idx := 0; off < size; idx++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("replicate: %w", err)
		}
		if _, lostDst := c.r.halted(c.job); lostDst {
			return nil, fmt.Errorf("%w: %w", ops.ErrDiskLost, errHalted)
		}
		n, err := part.ReadAt(buf[:min(integrity.ChunkSize, size-off)], off)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, c.partUnread(ctx, idx, err)
		}
		sum := integrity.ChunkSum(buf[:n])
		if n == 0 || (idx+1)*integrity.HashSize > len(recorded) || string(sum[:]) != string(recorded[idx*integrity.HashSize:(idx+1)*integrity.HashSize]) {
			slog.Warn("a copy did not read back as written", "disk", c.op.Disk, "path", c.job.Path, "chunk", idx)
			return nil, c.drop(ctx, trash.OutcomeIOError, true)
		}
		_, _ = h.Write(buf[:n])
		off += int64(n)
	}
	st, err := part.Info()
	if err != nil || st.Size != size {
		return nil, c.drop(ctx, trash.OutcomeIOError, true)
	}
	// What the part is now is what was verified: the copy's row takes it, never what a look finds at its name once
	// it is in the library, where a user may write into it before its row is written (specs.md §14.2).
	look, err := ops.LookOf(&st)
	if err != nil {
		return nil, c.drop(ctx, trash.OutcomeIOError, true)
	}
	whole, _ := h.Sum()
	if err := catalog.RecordVerified(ctx, c.r.db, c.job, whole[:], &look); err != nil {
		return nil, fmt.Errorf("%w: %w", errCatalog, err)
	}
	return whole[:], nil
}

// place resolves the target and moves the part there: each missing parent made as an operation mkdir of
// its own, like the same folder on the source disk, or on another disk when that one holds none (specs.md §14.2).
func (c *copier) place(ctx context.Context) (*ops.Moved, error) {
	names := c.r.on.namesOf(c.op.Disk)
	names.Lock()
	defer names.Unlock()
	if _, lostDst := c.r.halted(c.job); lostDst {
		return nil, fmt.Errorf("%w: %w", ops.ErrDiskLost, errHalted)
	}
	target, missing, err := c.dst.LookAtTarget(c.job.Path)
	if err != nil {
		return nil, err
	}
	if target != ops.TargetFree {
		return nil, c.drop(ctx, obstacleOutcome(target), false)
	}
	// Every parent's model first, so that none is made when the copy is to wait for another's.
	likes := make([]*fsx.Stat, len(missing))
	for i, folder := range missing {
		m, err := c.r.folderModel(ctx, c.job, c.file, c.src, folder)
		switch {
		case errors.Is(err, errCatalog):
			return nil, err
		case err != nil:
			// The source's folder: an error there is the source's, as one while it was read, never the target's, which
			// would be lost in its place with every job left for it.
			return nil, c.sourceFailed(ctx, err)
		case m.waitFor != "":
			return nil, c.waitForModel(ctx, folder, &m)
		}
		likes[i] = m.like
	}
	for i, folder := range missing {
		like := likes[i]
		op, err := catalog.BeginMkdir(ctx, c.r.db, c.op.Disk, folder, ops.LikeOf(like), c.r.now)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errCatalog, err)
		}
		st, err := c.dst.MakeRootFolder(folder, like, func(key string) error { return catalog.SetCreateKey(ctx, c.r.db, op, key) })
		switch {
		case err == nil:
			if err := c.dst.FinishMkdir(ctx, c.r.db, op, &st); err != nil {
				return nil, fmt.Errorf("%w: %w", errCatalog, err)
			}
			continue
		case errors.Is(err, ops.ErrDiskLost):
			return nil, err
		}
		if undo := catalog.Undo(ctx, c.r.db, op, false, c.r.now); undo != nil {
			return nil, fmt.Errorf("%w: %w", errCatalog, undo)
		}
		switch {
		case errors.Is(err, ops.ErrPathTaken):
			return nil, c.drop(ctx, trash.OutcomePathTaken, false)
		case errors.Is(err, ops.ErrNameRefused):
			return nil, c.drop(ctx, trash.OutcomeNameRefused, false)
		default:
			return nil, err
		}
	}
	moved, err := c.dst.PlacePart(c.op, c.job.Path, func(placed *fsx.Stat) error { return c.recordPlaced(ctx, placed) })
	switch {
	case err == nil:
		return moved, nil
	case errors.Is(err, ops.ErrPathTaken) && fsx.IsExisting(err):
		return nil, c.drop(ctx, OutcomeConflict, false)
	case errors.Is(err, ops.ErrPathTaken):
		return nil, c.drop(ctx, trash.OutcomePathTaken, false)
	case errors.Is(err, ops.ErrNameRefused):
		return nil, c.drop(ctx, trash.OutcomeNameRefused, false)
	default:
		return nil, err
	}
}

// recordPlaced commits, on its own, the change time the look right after the rename found, before the copy's row: a
// reprise compares the change time it finds with it, another being a write since the rename (specs.md §14.2). A look
// whose times cannot be read records nothing, and the copy is resolved at once, as a reprise with no record would.
// The copy is at its name already, so a stop that comes now, as SIGTERM or a low battery, does not cancel this one
// commit: without it, the reprise would record the copy unverified, which a crash may leave but a stop never should.
func (c *copier) recordPlaced(ctx context.Context, placed *fsx.Stat) error {
	look, err := ops.LookOf(placed)
	if err != nil {
		return fmt.Errorf("replicate: %w", err)
	}
	if err := catalog.RecordPlaced(context.WithoutCancel(ctx), c.r.db, c.job, c.op, look.CtimeNS); err != nil {
		return fmt.Errorf("%w: %w", errCatalog, err)
	}
	return nil
}

// obstacleOutcome says what a copy ends with when its target is not free: something at the path itself is
// a conflict, which the next walk reports, and a parent that is not a folder takes the path. On an NTFS disk, a name on
// the way that is another's short name, or has the key of another of its folder, which the next walk records for the
// plan to report as name-collision, is a name refused (specs.md §15.7, §15.8).
func obstacleOutcome(target string) string {
	switch target {
	case ops.TargetTaken:
		return OutcomeConflict
	case ops.TargetRefused, ops.TargetCollides:
		return trash.OutcomeNameRefused
	}
	return trash.OutcomePathTaken
}

// drop drops a copy: its part goes, its operation is undone, and its job goes back in the queue when
// waiting may help, not before settle when its source changed, or ends with its pending copy when it may
// not (specs.md §14.1, §14.2).
func (c *copier) drop(ctx context.Context, outcome string, retry bool) error {
	return c.dropSaying(ctx, outcome, retry, false)
}

// dropSaying is drop, with an op-undone event when it is told to warn: what names the disk of a part that could not be
// read back (specs.md §9, §14.2).
func (c *copier) dropSaying(ctx context.Context, outcome string, retry, warn bool) error {
	if err := c.dst.DropPart(c.op.Path2); err != nil {
		return err
	}
	if err := c.dst.Undo(ctx, c.r.db, c.op, warn, c.r.now); err != nil {
		return fmt.Errorf("%w: %w", errCatalog, err)
	}
	var err error
	switch {
	case !retry:
		err = catalog.EndJob(ctx, c.r.db, c.job)
	case outcome == trash.OutcomeChanged:
		err = catalog.RetryJob(ctx, c.r.db, c.job, sql.NullInt64{Int64: c.r.machine.Now() + settleOf(c.r.config, c.job).Nanoseconds(), Valid: true}, false)
	default:
		err = catalog.RetryJob(ctx, c.r.db, c.job, c.r.putBackAt(c.job), false)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errCatalog, err)
	}
	return &errDropped{outcome: outcome}
}

// settleOf is how long a job's file must stay unchanged, by its rule (specs.md §12.3).
func settleOf(c *config.Config, job *catalog.ReplicateJob) time.Duration {
	size := job.Size
	return c.Policy(job.Path, &size).Settle
}

// sourceFailed says what an error reading the source leaves: a source disk that cannot be relied on is
// lost for this run; the copy keeps its part for the job to resume.
func (c *copier) sourceFailed(ctx context.Context, cause error) error {
	if fsx.IsDiskLost(cause) || errors.Is(cause, ops.ErrDiskLost) {
		if err := c.r.on.Lose(ctx, c.job.Src, cause); err != nil {
			return fmt.Errorf("%w", err)
		}
	}
	slog.Warn("a source cannot be read", "disk", c.job.Src, "path", c.row.Path, "error", cause)
	return c.waitAgain(ctx)
}

// readAgain says what a read of a chunk of the source that failed leaves, as the scrub says it of a copy it reads
// (specs.md §14.2, §16; the maintainer, 2026-12-09): the source's disk is confirmed, and one that does not confirm is
// lost, the copy waiting with its part. On one that confirms, the fault is the chunk's: the source is looked at, and one
// that changed drops the copy as changed; the chunk is read again past the page cache, and a read that gives it was a
// bad read, which the copy goes on from. A chunk that cannot be read again is its copy's: unreadable says what it makes
// of the copy and its file. It gives the bytes the second read gave.
func (c *copier) readAgain(ctx context.Context, source fsx.File, read *fsx.Stat, buf []byte, off int64, idx int, cause error) (int, error) {
	for try := 0; ; try++ {
		if !fsx.IsDiskLost(cause) {
			return 0, c.sourceFailed(ctx, cause)
		}
		confirmed, err := c.r.on.Confirms(ctx, c.job.Src, cause)
		switch {
		case err != nil:
			return 0, fmt.Errorf("%w: %w", errCatalog, err)
		case !confirmed:
			slog.Warn("a source cannot be read", "disk", c.job.Src, "path", c.row.Path, "error", cause)
			return 0, c.waitAgain(ctx)
		case try == 1:
			return 0, c.unreadable(ctx, idx, cause)
		}
		switch still, err := c.src.SourceStill(c.row.Path, read); {
		case err != nil:
			return 0, c.sourceFailed(ctx, err)
		case !still:
			return 0, c.drop(ctx, trash.OutcomeChanged, true)
		}
		if err := source.DropCache(); err != nil {
			return 0, c.sourceFailed(ctx, err)
		}
		n, err := source.ReadAt(buf, off)
		if err == nil || errors.Is(err, io.EOF) {
			slog.Warn("a chunk of a source could not be read once, then read past the cache", "disk", c.job.Src, "path", c.row.Path, "chunk", idx)
			return n, nil
		}
		cause = err
	}
}

// holesUnread says what a look for the source's holes that failed leaves: its disk is confirmed, as after a read that
// failed, and one that does not confirm is lost, the copy waiting with its part. On one that confirms nothing is
// concluded of the look: the source is read as data from that chunk on, and a chunk that cannot be read then is its
// copy's fault (readAgain). Taken for the disk's, it lost the disk at each run, as a read that failed did.
func (c *copier) holesUnread(ctx context.Context, idx int, cause error) error {
	if !fsx.IsDiskLost(cause) {
		return c.sourceFailed(ctx, cause)
	}
	confirmed, err := c.r.on.Confirms(ctx, c.job.Src, cause)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", errCatalog, err)
	case !confirmed:
		slog.Warn("a source cannot be read", "disk", c.job.Src, "path", c.row.Path, "error", cause)
		return c.waitAgain(ctx)
	}
	slog.Warn("the holes of a source cannot be looked for, on a disk that confirms: it is read as data", "disk", c.job.Src, "path", c.row.Path,
		"chunk", idx, "error", cause)
	return nil
}

// unreadable records that a chunk of the source cannot be read, on a disk that confirms, and drops the copy that was to
// be made from it, with its part and its job: the next plan chooses another source, where there is one. The source is
// corrupt, and its file with it, with the event first, as a copy the scrub finds (specs.md §16); when its file has a
// hash, and the copy was never verified or its times cannot tell an edit from rot, the file is a conflict instead, every
// version kept, as §16 says of a chunk that does not match. A file with no hash yet has no other version to be: its
// copy is corrupt (the maintainer, 2026-12-10). The scrub of its disk takes a corrupt copy again, and repairs it from a
// healthy one or sends it to the trash.
func (c *copier) unreadable(ctx context.Context, idx int, cause error) error {
	found, err := c.sourceFaulty(ctx)
	if err != nil {
		return err
	}
	slog.Warn("a chunk of a source cannot be read, on a disk that confirms: its copy is corrupt, or its file a conflict where nothing tells it from another version",
		"disk", c.job.Src, "path", c.row.Path, "chunk", idx, "error", cause, "found", string(found))
	return c.drop(ctx, trash.OutcomeIOError, false)
}

// sourceFaulty records that the source does not hold its file's content, its size and times unchanged, as the scrub
// records a copy it finds so (specs.md §16), and says which it recorded: the copy corrupt, and its file with it, with
// the event first; or, when the file has a hash and the copy was never verified or its times cannot tell an edit from
// rot, the file a conflict, every version kept.
func (c *copier) sourceFaulty(ctx context.Context) (integrity.Mismatch, error) {
	kind := integrity.MismatchCorrupt
	if c.file.Hash != nil {
		kind = integrity.MismatchConflict
		for i := range c.file.Copies {
			if cp := &c.file.Copies[i]; cp.Disk == c.job.Src && cp.CtimeNS.Valid {
				kind = integrity.ScrubMismatch(cp.VerifiedNS.Valid, beganOf(cp.VerifyBeganNS), cp.CtimeNS.Int64, c.r.on.TimePrecision(c.job.Src))
			}
		}
	}
	var err error
	if kind == integrity.MismatchConflict {
		err = catalog.WriteHashes(ctx, c.r.db, c.r.now, &catalog.HashWrite{FileID: c.job.FileID, Conflict: true})
	} else {
		err = catalog.MarkCopyCorrupt(ctx, c.r.db, c.job.FileID, c.job.Src, c.row.Path, c.r.now)
	}
	if err != nil {
		return kind, fmt.Errorf("%w: %w", errCatalog, err)
	}
	c.r.on.MarkChanged()
	return kind, nil
}

// notItsFiles says what a source leaves whose copy verifies and does not read as its file's hash, as the scrub says it
// of a copy with a chunk that does not match (specs.md §14.2, §16; the maintainer, 2026-12-10). The source's name and
// times are looked at first, and one that changed drops the copy as changed, to wait settle, as a modification is the
// next pass's. The source is then read again whole past the page cache, a chunk that cannot be read being its fault as
// at the first read (readAgain), and looked at once more, as a read of a whole file lasts. A read that gives the
// file's hash says that the first was a bad read: the part goes, and the job is put back to make the copy again. One
// that does not confirms it: the source is corrupt, and its file with it, with the event first, or a conflict where
// nothing tells rot from another version; the copy is dropped with its part and its job goes, for the next plan to
// choose another source, where there is one. Before, the copy ended changed and was made again whole every settle,
// with no event, until a scrub found its source.
func (c *copier) notItsFiles(ctx context.Context, source fsx.File, read *fsx.Stat) error {
	switch still, err := c.src.SourceStill(c.row.Path, read); {
	case err != nil:
		return c.sourceFailed(ctx, err)
	case !still:
		return c.drop(ctx, trash.OutcomeChanged, true)
	}
	if err := source.DropCache(); err != nil {
		return c.sourceFailed(ctx, err)
	}
	h, err := integrity.NewHasher(integrity.ChunkSize)
	if err != nil {
		return fmt.Errorf("replicate: %w", err)
	}
	buf := make([]byte, integrity.ChunkSize)
	for idx := 0; int64(idx)*integrity.ChunkSize < read.Size; idx++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("replicate: %w", err)
		}
		if lostSrc, _ := c.r.halted(c.job); lostSrc {
			return c.sourceFailed(ctx, fmt.Errorf("%w: %w", ops.ErrDiskLost, errHalted))
		}
		off := int64(idx) * integrity.ChunkSize
		want := min(integrity.ChunkSize, read.Size-off)
		n, err := source.ReadAt(buf[:want], off)
		if err != nil && !errors.Is(err, io.EOF) {
			if n, err = c.readAgain(ctx, source, read, buf[:want], off, idx, err); err != nil {
				return err
			}
		}
		// A read shorter than the source was when it was opened is a change the look below tells, as the scrub has it.
		_, _ = h.Write(buf[:n])
	}
	switch still, err := c.src.SourceStill(c.row.Path, read); {
	case err != nil:
		return c.sourceFailed(ctx, err)
	case !still:
		return c.drop(ctx, trash.OutcomeChanged, true)
	}
	if whole, _ := h.Sum(); string(whole[:]) == string(c.hash) {
		slog.Warn("a source read wrong once, then as its file's hash past the cache: its copy is made again", "disk", c.job.Src, "path", c.row.Path)
		return c.drop(ctx, trash.OutcomeIOError, true)
	}
	found, err := c.sourceFaulty(ctx)
	if err != nil {
		return err
	}
	slog.Warn("a source does not read as its file's hash, read twice, its size and times unchanged: its copy is corrupt, or its file a conflict where nothing tells it from another version",
		"disk", c.job.Src, "path", c.row.Path, "found", string(found))
	return c.drop(ctx, trash.OutcomeChanged, false)
}

// partUnread says what a read of the part that failed leaves (specs.md §14.2; the maintainer, 2026-12-10): the target
// is confirmed, and one that does not confirm is lost, the operation left planned for the reprise. On one that
// confirms, the fault is the part's: it is removed, its operation undone with an event that names the disk, and the
// job queued again to make it from nothing, the run going on with the other jobs of that disk.
func (c *copier) partUnread(ctx context.Context, idx int, cause error) error {
	if !fsx.IsDiskLost(cause) {
		return classifyDisk(cause)
	}
	confirmed, err := c.r.on.Confirms(ctx, c.op.Disk, cause)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", errCatalog, err)
	case !confirmed:
		return classifyDisk(cause)
	}
	slog.Warn("a part cannot be read back, on a disk that confirms: it is made again", "disk", c.op.Disk, "path", c.job.Path, "op", c.op.ID,
		"chunk", idx, "error", cause)
	return c.dropSaying(ctx, trash.OutcomeIOError, true, true)
}

// waitForModel leaves a copy to wait for the disk that may hold the model of one of its parents (specs.md §14.2), as a
// source that cannot be read does: its operation undone, and its part kept for the job to resume.
func (c *copier) waitForModel(ctx context.Context, folder string, m *model) error {
	warnWaits(c.job, folder, m)
	return c.waitAgain(ctx)
}

// waitAgain undoes the operation of a copy that stops for now, and puts its job back in the queue, its part kept.
func (c *copier) waitAgain(ctx context.Context) error {
	if err := c.dst.Undo(ctx, c.r.db, c.op, false, c.r.now); err != nil {
		return fmt.Errorf("%w: %w", errCatalog, err)
	}
	if err := catalog.RetryJob(ctx, c.r.db, c.job, c.r.putBackAt(c.job), true); err != nil {
		return fmt.Errorf("%w: %w", errCatalog, err)
	}
	return &errDropped{outcome: trash.OutcomeIOError}
}

// classifyDisk says what an error on the target means: one that says the disk is gone loses it, so that
// the operation stays planned (invariant 4); any other is resolved at once.
func classifyDisk(err error) error {
	if fsx.IsDiskLost(err) {
		return fmt.Errorf("%w: %w", ops.ErrDiskLost, err)
	}
	return fmt.Errorf("%w", err)
}

func isNoRoom(err error) bool {
	return errors.Is(err, syscall.ENOSPC)
}
