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
		if f == nil || !p.leftToDisksAway(f, &b) {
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
			if c.OldPath != nil || c.GoneNS.Valid {
				return false
			}
			away = true
		}
	}
	return gone && away
}
