package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

type besideFiles struct {
	disk  string
	files []int64
}

type besideCopy struct {
	disk string
	seen watch.CopySeen
}

func (p *pass) replacedWhileAway(ctx context.Context) (err error) {
	if len(p.beside) == 0 {
		return nil
	}
	finder, err := catalog.NewFileFinder(ctx, p.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	defer func() {
		if closeErr := finder.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("catalog: %w", closeErr))
		}
	}()
	for _, of := range p.beside {
		for _, id := range of.files {
			if err := p.landedBeside(ctx, finder, of.disk, id); err != nil {
				return err
			}
		}
	}
	p.beside = nil
	return nil
}

func (p *pass) landedBeside(ctx context.Context, finder *catalog.FileFinder, disk string, id int64) error {
	f, err := finder.ByID(ctx, id)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if f == nil {
		return nil
	}
	at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == disk })
	if at < 0 {
		return nil
	}
	c := &f.Copies[at]
	b := besideCopy{disk: disk, seen: watch.CopySeen{FileID: id, Verdict: solver.VerdictReplaced, CtimeNS: c.CtimeNS.Int64, Nlink: c.Nlink.Int64, Regular: true}}
	if err := p.goneSinceWalked(ctx, f, &b); err != nil {
		return err
	}
	if !p.leftToDisksAway(f, &b) {
		return nil
	}
	if err := catalog.TakeAsReplacement(ctx, p.db, p.now, id, disk); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	p.seen[disk] = append(p.seen[disk], b.seen)
	watch.SortSeen(p.seen[disk])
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
		st, found, looked, err := p.statLooked(ctx, c.Disk, c.Place(f))
		if ctx.Err() != nil {
			return ctx.Err() //nolint:wrapcheck // the pass was asked to stop
		}
		if err != nil || !looked {
			continue
		}
		if found {
			p.nameTakenSince(f, c, &st)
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

func (p *pass) nameTakenSince(f *catalog.FileRow, c *catalog.CopyRow, st *fsx.Stat) {
	if !c.FileKey.Valid || st.Kind != fsx.KindFile || c.FileKey.String == strconv.FormatUint(st.Ino, 10) {
		return
	}
	p.unfollowed[c.Disk] = append(p.unfollowed[c.Disk], watch.Named{Path: c.Place(f)})
	taken := watch.CopySeen{FileID: f.ID, Verdict: solver.VerdictReplaced, CtimeNS: ops.TimeOf(st.Ctime).Int64, Nlink: int64(st.Nlink), Regular: true}
	if s := watch.SeenOf(p.seen[c.Disk], f.ID); s != nil {
		*s = taken
		return
	}
	p.seen[c.Disk] = append(p.seen[c.Disk], taken)
	watch.SortSeen(p.seen[c.Disk])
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
