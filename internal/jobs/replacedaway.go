package jobs

import (
	"context"
	"fmt"
	"slices"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

type besideCopy struct {
	disk string
	seen watch.CopySeen
}

func (p *pass) replacedWhileAway(ctx context.Context) error {
	for _, b := range p.beside {
		f, err := catalog.FileByID(ctx, p.db, b.seen.FileID)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if f == nil {
			continue
		}
		if err := p.goneSinceWalked(ctx, f, &b); err != nil {
			return err
		}
		if !p.leftToDisksAway(f, &b) {
			continue
		}
		if err := catalog.TakeAsReplacement(ctx, p.db, p.now, f.ID, b.disk); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		p.seen[b.disk] = append(p.seen[b.disk], b.seen)
		watch.SortSeen(p.seen[b.disk])
	}
	return nil
}

func (p *pass) goneSinceWalked(ctx context.Context, f *catalog.FileRow, landed *besideCopy) error {
	if p.touchedSince(f) {
		return nil
	}
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Disk == landed.disk || c.State == string(solver.CopyPending) || slices.Contains(p.planned[c.Disk], c.Place(f)) {
			continue
		}
		if s := watch.SeenOf(p.seen[c.Disk], f.ID); s != nil && s.Verdict != solver.VerdictUnknown {
			continue
		}
		_, found, looked, err := p.statLooked(ctx, c.Disk, c.Place(f))
		if ctx.Err() != nil {
			return ctx.Err() //nolint:wrapcheck // the pass was asked to stop
		}
		if err != nil || found || !looked {
			continue
		}
		if watch.SeenOf(p.seen[c.Disk], f.ID) == nil {
			p.seen[c.Disk] = append(p.seen[c.Disk], watch.CopySeen{FileID: f.ID})
			watch.SortSeen(p.seen[c.Disk])
		}
		if err := p.readsGone(ctx, c.Disk, watch.SeenOf(p.seen[c.Disk], f.ID), f.Path, false); err != nil {
			return err
		}
	}
	return nil
}

func (p *pass) leftToDisksAway(f *catalog.FileRow, landed *besideCopy) bool {
	gone, away := false, false
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Disk == landed.disk {
			continue
		}
		if c.LookedNS.Valid && c.LookedNS.Int64 >= landed.seen.CtimeNS {
			return false
		}
		switch {
		case p.looked(c.Disk):
			s := watch.SeenOf(p.seen[c.Disk], f.ID)
			if s == nil || s.Verdict != solver.VerdictGone || c.OldPath != nil {
				return false
			}
			gone = gone || c.State == string(solver.CopyOK) || c.State == string(solver.CopySurplus)
		default:
			if c.GoneNS.Valid {
				return false
			}
			away = true
		}
	}
	return gone && away
}
