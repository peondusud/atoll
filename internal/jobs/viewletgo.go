package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/solver"
)

// letGoAfter is how long an operation of the view stays open, at least, before a pass lets it go: every window of the
// day has come by then (specs.md §21.2, An operation nothing takes in).
const letGoAfter = 24 * time.Hour

// letGo takes in, as they are, the operations of the view that nothing would take in any more: done a day ago or more,
// and left open by a pass that read the whole pool, took nothing further and found nothing that waits. The view then
// presents what the disks hold, and the next pass, asked for at once, reads what those operations left as changes made
// on the disks themselves (specs.md §21.2; the maintainer's choice of 2026-12-20, "the net"; conformance/models/README.md,
// Flaw 143). Before, what several operations and a disk lost had left in a state no rule names kept its files hidden by
// the view for good, and a folder's rename refused above them. Nothing is lost: a version the view had replaced or
// deleted may be presented again, and a change of two sides is a conflict, as it is between disks.
func (p *pass) letGo(ctx context.Context) error {
	if !p.atRest() {
		return nil
	}
	open, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	left, err := p.heldByNothing(ctx, open)
	if err != nil {
		return err
	}
	if len(left) == 0 {
		return nil
	}
	if err := catalog.TakeViewOps(ctx, p.db, left, p.now); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.out.NextDue.Int64, p.out.NextDue.Valid = p.now, true
	return nil
}

// atRest says that this pass leaves nothing for a later one: it walked every disk of the pool whole, but those failed,
// and kept them to its end, took nothing further, and no file waits for its clock, a guard, a read or another look. A
// file held from a name another has waits for nothing that comes: waits and WaitDisks, which say so too, are not asked.
func (p *pass) atRest() bool {
	if p.moved || p.session.Lost() || p.out.Held || p.out.Waiting > 0 || p.out.NextDue.Valid ||
		len(p.out.ToRead)+len(p.out.Again)+len(p.out.Whole) > 0 {
		return false
	}
	return !slices.ContainsFunc(p.config.Disks, func(d config.Disk) bool {
		return !p.failed(d.ID) && (!p.walked[d.ID] || p.partial[d.ID])
	})
}

// heldByNothing gives the operations, of those open, that a pass at rest lets go. Not those of a file in conflict, which
// stand until someone resolves it, nor one of a name, or of one at, below or above it, that an operation before it that
// stays leaves empty or fills: the view would present that name by the first alone.
func (p *pass) heldByNothing(ctx context.Context, open []catalog.ViewOp) ([]int64, error) {
	var left []int64
	var stay []string
	for i := range open {
		v := &open[i]
		names := []string{v.Path}
		if v.Path2 != "" {
			names = append(names, v.Path2)
		}
		conflict, err := p.inConflict(ctx, names)
		if err != nil {
			return nil, err
		}
		// An attribute waits for a copy it can be given to, and a part for its job: neither hides a name.
		if conflict || v.State != catalog.OpDone || v.Kind == catalog.ViewXattr || v.Kind == catalog.ViewPart ||
			v.AtNS > p.now-letGoAfter.Nanoseconds() || slices.ContainsFunc(stay, func(name string) bool { return touchesEither(v, name) }) {
			stay = append(stay, names...)
			continue
		}
		slog.Warn("an operation of the view that no pass could take in is let go: the view presents what the disks hold",
			"kind", v.Kind, "disk", v.Disk, "path", v.Path, "to", v.Path2)
		left = append(left, v.ID)
	}
	return left, nil
}

// inConflict says whether a file at one of the names is in conflict.
func (p *pass) inConflict(ctx context.Context, names []string) (bool, error) {
	for _, name := range names {
		f, err := catalog.FileAt(ctx, p.db, name)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if f != nil && f.State == string(solver.StateConflict) {
			return true, nil
		}
	}
	return false, nil
}
