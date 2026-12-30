package jobs

import (
	"context"
	"fmt"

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
	away, gone := false, []string(nil)
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Disk == landed.disk {
			continue
		}
		if p.spared[c.Disk] {
			return nil
		}
		if !p.walked[c.Disk] {
			away = true
			continue
		}
		if s := watch.SeenOf(p.seen[c.Disk], f.ID); s != nil && s.Verdict != solver.VerdictUnknown {
			continue
		}
		if _, found, looked, err := p.statLooked(ctx, c.Disk, c.Place(f)); err != nil || found || !looked {
			return ctx.Err() //nolint:wrapcheck // a disk that does not answer says nothing of the copy
		}
		gone = append(gone, c.Disk)
	}
	if !away {
		return nil
	}
	for _, disk := range gone {
		if watch.SeenOf(p.seen[disk], f.ID) == nil {
			p.seen[disk] = append(p.seen[disk], watch.CopySeen{FileID: f.ID})
			watch.SortSeen(p.seen[disk])
		}
		if err := p.readsGone(ctx, disk, watch.SeenOf(p.seen[disk], f.ID), f.Path, false); err != nil {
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
		case p.walked[c.Disk]:
			s := watch.SeenOf(p.seen[c.Disk], f.ID)
			if s == nil || s.Verdict != solver.VerdictGone || c.OldPath != nil {
				return false
			}
			gone = gone || c.State == string(solver.CopyOK) || c.State == string(solver.CopySurplus)
		case p.spared[c.Disk]:
			return false
		default:
			if c.GoneNS.Valid {
				return false
			}
			away = true
		}
	}
	return gone && away
}
