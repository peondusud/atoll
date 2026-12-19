package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/watch"
)

// copies queues the copies the plan wants of every file whose settle has passed since it was first seen, then
// runs every copy that is due, several at once as their disks allow (specs.md §14, §14.1). A dry run says what it would
// copy.
func (p *pass) copies(ctx context.Context) error {
	if enabled, _ := p.config.Effective()["replication.enabled"].(bool); !enabled {
		return nil
	}
	// What the walks found has served, and the plan reads every file, or what may have changed.
	p.seen, p.moves = nil, nil
	if err := p.planOnly(ctx); err != nil {
		return err
	}
	var lines []copyLine
	rep := &watch.Replicate{DryRun: !p.apply, Queue: func(jobs []watch.PlannedJob) error {
		jobs = p.settledCopies(ctx, jobs)
		if !p.apply {
			for i := range jobs {
				lines = append(lines, copyLine{path: jobs[i].Path, dst: jobs[i].Dst, src: jobs[i].Src, priority: jobs[i].Priority})
			}
			return nil
		}
		return queue(ctx, p.db, p.now, jobs)
	}, Only: p.only}
	if err := watch.SettleFor(ctx, p.db, p.config, p.now, rep, p.session.LeavesWildcards); err != nil {
		return fmt.Errorf("%w", err)
	}
	// What the view wrote in parallel goes to the jobs just queued, before any runs (specs.md §12.3).
	if err := p.adoptParts(ctx); err != nil {
		return err
	}
	if !p.apply {
		// The queue is read once the plan has gone, so that both are never held at once.
		lines, err := p.dueLines(ctx, lines)
		if err != nil {
			return err
		}
		return p.listCopies(slices.DeleteFunc(lines, func(copyLine) bool { return p.clockHoldsJob() || p.batteryHolds() }))
	}
	p.settled = true
	r := &replicator{db: p.db, config: p.config, machine: p.machine, session: p.session, now: p.now, sum: &ReplicateSummary{Applied: true}}
	schedule, err := scheduleOf(p.config)
	if err != nil {
		return err
	}
	reader := catalog.NewDueReader(p.db, p.now)
	skip := func(job *catalog.ReplicateJob) bool {
		if p.clockHoldsJob() || p.batteryHolds() || p.waitsForWindow(job, schedule) {
			return true
		}
		// What a copy does, the files must be worked out again for.
		p.settled = false
		return false
	}
	// Several at once, as their disks allow, each listed in the order of the queue (specs.md §14, §15.12).
	err = r.runAll(ctx, reader.Next, skip, func(job *catalog.ReplicateJob, outcome string) error {
		if outcome == OutcomeReplicated {
			p.out.Copied += job.Size
		}
		p.ranFile(job.FileID)
		p.record(Operation{Disk: job.Dst, Kind: KindReplicate, Path: job.Path, Source: job.Src, Outcome: outcome})
		return p.sinkErr
	})
	if err != nil {
		return err
	}
	count, next, err := catalog.CopiesLater(ctx, p.db, p.now)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.copiesWaiting += count
	p.copiesDue = earliest(p.copiesDue, next)
	return nil
}

// settledCopies keeps the copies of the files whose settle has passed since they were first seen, and counts
// the files that still wait for it (specs.md §14.1): with no watcher, that is all that tells a file still
// being written. A file in immediate mode the watcher saw closed, and quiet since, waits for nothing. The copies of
// one file come together.
func (p *pass) settledCopies(ctx context.Context, jobs []watch.PlannedJob) []watch.PlannedJob {
	last := int64(-1)
	// The view saw the program close a file it wrote in parallel: that is closed and stable too.
	parts := p.partPaths(ctx)
	// A file whose folder's rename brought a copy to a name another holds is to join it, what it leaves at its own path
	// going first: nothing is made there meanwhile (decideBrought).
	joining := map[int64]bool{}
	for key := range p.brought {
		joining[key.file] = true
	}
	return slices.DeleteFunc(jobs, func(j watch.PlannedJob) bool {
		if joining[j.FileID] {
			return true
		}
		size := j.Size
		policy := p.config.Policy(j.Path, &size)
		if policy.Mode == "immediate" && (p.closed[j.Path] || parts[j.Path]) {
			return false
		}
		due := j.FirstSeenNS + policy.Settle.Nanoseconds()
		if p.now >= due {
			return false
		}
		if j.FileID != last {
			last = j.FileID
			p.copiesWaiting++
		}
		p.copiesDue = earliest(p.copiesDue, sql.NullInt64{Int64: due, Valid: true})
		return true
	})
}

// batteryHolds says whether the UPS runs on battery as a copy or a transfer is about to start: none starts then, and each
// counts as waiting, with no time it is due at, as the daemon passes again once line power is back (specs.md §20). A copy
// under way when the battery took over finishes.
func (p *pass) batteryHolds() bool {
	if p.onBattery == nil || !p.onBattery() {
		return false
	}
	p.copiesWaiting++
	return true
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func earliest(a, b sql.NullInt64) sql.NullInt64 {
	if !a.Valid || (b.Valid && b.Int64 < a.Int64) {
		return b
	}
	return a
}

// copyLine is what a dry run keeps of a copy until it has them all, to sort them: at 200,000 copies, a whole
// Operation for each, besides the plan, came close to the memory of specs.md §26.
type copyLine struct {
	path, dst, src string
	priority       int64
	queued         bool // queued already, so before what the plan would queue at its priority
}

// dueLines adds the jobs due already, in the order a real pass runs them.
func (p *pass) dueLines(ctx context.Context, lines []copyLine) ([]copyLine, error) {
	schedule, err := scheduleOf(p.config)
	if err != nil {
		return nil, err
	}
	reader := catalog.NewDueReader(p.db, p.now)
	for {
		page, err := reader.Next(ctx)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			return lines, nil
		}
		for i := range page {
			j := &page[i]
			if p.waitsForWindow(j, schedule) {
				continue
			}
			lines = append(lines, copyLine{path: j.Path, dst: j.Dst, src: j.Src, priority: j.Priority, queued: true})
		}
	}
}

// listCopies lists what a dry run would copy, in the order a real pass would: by priority, highest first, the
// jobs due already before those the plan would queue, each in its own order.
func (p *pass) listCopies(lines []copyLine) error {
	slices.SortStableFunc(lines, func(a, b copyLine) int {
		return cmp.Or(cmp.Compare(b.priority, a.priority), cmp.Compare(boolInt(b.queued), boolInt(a.queued)))
	})
	for i := range lines {
		l := &lines[i]
		p.operated(Operation{Disk: l.dst, Kind: KindReplicate, Path: l.path, Source: l.src, Outcome: OutcomeToReplicate})
		if p.sinkErr != nil {
			return p.sinkErr
		}
	}
	return nil
}

// schedule is replication.window, in the time zone of timezone: where the copies of a file in scheduled mode run
// (specs.md §12.3).
type schedule struct {
	window   value.Window
	location *time.Location
}

// scheduleOf reads replication.window, maintenance.window when left out, and timezone, local when left out.
func scheduleOf(c *config.Config) (schedule, error) {
	w, location, err := c.Schedule()
	if err != nil {
		return schedule{}, fmt.Errorf("%w", err)
	}
	return schedule{window: w, location: location}, nil
}

// waitsForWindow says whether a copy of a file in scheduled mode waits for replication.window: outside it, it stays
// queued, it counts as waiting, and the pass says when the window opens, so that the daemon wakes then (specs.md
// §12.3, §14.1). The copy that takes the place of a stale one waits for none: its file has a copy less until it is
// made, as the stale one went to the trash at once.
func (p *pass) waitsForWindow(job *catalog.ReplicateJob, s schedule) bool {
	size := job.Size
	if job.Refresh || p.config.Policy(job.Path, &size).Mode != "scheduled" {
		return false
	}
	// The time as this copy is about to start, not as the pass began: a pass begun inside the window can run for
	// hours past it, and only the copy under way then ends outside it.
	now := time.Unix(0, p.machine.Now()).In(s.location)
	if s.window.Contains(now) {
		return false
	}
	p.copiesWaiting++
	p.copiesDue = earliest(p.copiesDue, sql.NullInt64{Int64: s.window.Next(now).UnixNano(), Valid: true})
	return true
}
