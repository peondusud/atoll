package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

func (p *pass) savedBeside(ctx context.Context, f *catalog.FileRow, in *solver.ModInput, looks map[string]*watch.FoundFile) (beside, since bool, err error) {
	var changed []string
	for i := range in.Copies {
		mc := &in.Copies[i]
		if !isChanged(mc) {
			continue
		}
		if v := p.landedAt(f.Path, mc.Disk, looks[mc.Disk]); v != nil {
			if p.editedAfterAnother(f, v, looks[mc.Disk]) {
				return true, false, nil
			}
			if beside, err := p.changedBesideView(ctx, f, v); err != nil || beside {
				return beside, false, err
			}
		}
		if mc.ViewReplaced {
			return false, false, nil
		}
		if p.wroteThroughView(mc.Disk, copyOn(f, mc.Disk).Place(f)) {
			return false, false, nil
		}
		changed = append(changed, mc.Disk)
	}
	if len(changed) == 0 {
		return false, false, nil
	}
	now, err := catalog.OpenViewOps(ctx, p.db)
	if err != nil {
		return false, false, fmt.Errorf("catalog: %w", err)
	}
	if slices.ContainsFunc(now, func(v catalog.ViewOp) bool {
		return v.ID >= p.viewNext && !v.Folder && (v.Kind == catalog.ViewReplace || v.Kind == catalog.ViewRename) && v.Path2 == f.Path
	}) {
		return false, true, nil
	}
	save := p.lastSavedAt(f.Path)
	return save != nil && !p.takenOut(save.Disk) && !slices.Contains(changed, save.Disk), false, nil
}

func (p *pass) landedAt(name, disk string, look *watch.FoundFile) *catalog.ViewOp {
	var landed *catalog.ViewOp
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		v := &open[i]
		if landsAt(v, name) && v.Disk == disk && v.FileKey == look.FileKey {
			landed = v
		}
	}
	return landed
}

func landsAt(v *catalog.ViewOp, name string) bool {
	return !v.Folder && v.State == catalog.OpDone && v.FileKey != "" && v.Path2 == name && (v.Kind == catalog.ViewReplace || v.Kind == catalog.ViewRename)
}

func (p *pass) editedAfterAnother(f *catalog.FileRow, v *catalog.ViewOp, look *watch.FoundFile) bool {
	var last *catalog.ViewOp
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		w := &open[i]
		if w.ID <= v.ID || w.State != catalog.OpDone {
			continue
		}
		if landsAt(w, v.Path2) {
			last = nil
			if id := p.keyFiles[w.Disk+"\x00"+w.FileKey]; id == 0 || id == f.ID {
				last = w
			}
			continue
		}
		if _, moved := carriedBy(w, v.Path2, ""); moved || w.Kind == catalog.ViewUnlink && w.Path == v.Path2 {
			last = nil
		}
	}
	return last != nil && look.CtimeNS > last.AtNS
}

func (p *pass) editedBehind(ctx context.Context, disk string, r *catalog.RenameRow, source *fsx.Stat, v *catalog.ViewOp) (bool, error) {
	if source.Ctime.Sec*1_000_000_000+source.Ctime.Nsec <= v.AtNS {
		return false, nil
	}
	f, err := catalog.FileByID(ctx, p.db, r.FileID)
	if err != nil || f == nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	c := copyOn(f, disk)
	edited := source.Ctime.Sec*1_000_000_000+source.Ctime.Nsec > r.CtimeNS.Int64
	if !edited && c.LookedNS.Int64 > v.AtNS {
		if edited, err = catalog.ChangedDirectlySince(ctx, p.db, f, c, v.AtNS); err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
	}
	if !edited || !p.apply {
		return edited, nil
	}
	forgot, err := catalog.ForgetCopyBehind(ctx, p.db, r.FileID, disk, r.Place)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if forgot {
		slog.Warn("a copy edited at the name its file left, which was saved since at its new one, is a file of its own",
			"disk", disk, "path", r.Place, "file", r.Target)
		p.session.MarkChanged()
		p.renamedFile(r.FileID)
		p.asksNext()
	}
	return true, nil
}

func (p *pass) wroteThroughView(disk, name string) bool {
	return slices.ContainsFunc(p.viewOps, func(v catalog.ViewOp) bool {
		return v.Disk == disk && v.Path == name && (v.Kind == catalog.ViewWrite || v.Kind == catalog.ViewHeld || v.Kind == catalog.ViewCreate)
	})
}

func (p *pass) lastSavedAt(name string) *catalog.ViewOp {
	open := standingOps(p.viewOps, p.replacements)
	if v := p.lastLeftAt(open, name); v != nil {
		return v
	}
	for i := range open {
		v := &open[i]
		to, ok := carriedBy(v, name, "")
		if !ok || v.State != catalog.OpDone {
			continue
		}
		if !v.Folder || p.lastLeftAt(open[:i], name) != nil {
			return nil
		}
		name = to
	}
	return p.lastLeftAt(open, name)
}

func (p *pass) lastLeftAt(open []catalog.ViewOp, name string) *catalog.ViewOp {
	var last *catalog.ViewOp
	for i := range open {
		v := &open[i]
		if v.State != catalog.OpDone {
			continue
		}
		if !v.Folder && (v.Kind == catalog.ViewReplace || v.Kind == catalog.ViewRename) && v.Path2 == name {
			last = nil
			if _, known := p.keyFiles[v.Disk+"\x00"+v.FileKey]; !known && v.FileKey != "" {
				last = v
			}
			continue
		}
		if _, moved := carriedBy(v, name, ""); moved || v.Kind == catalog.ViewUnlink && v.Path == name {
			last = nil
		}
	}
	return last
}

func (p *pass) readBeside(ctx context.Context) error {
	p.besides = map[int64]int64{}
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if sentToTrash(v) == "" || v.State != catalog.OpDone {
			continue
		}
		f, err := p.fileSentBy(ctx, v)
		if err != nil {
			return err
		}
		if f == nil {
			continue
		}
		beside, err := p.changedBesideView(ctx, f, v)
		if err != nil {
			return err
		}
		if beside {
			p.besides[v.ID] = f.ID
		}
	}
	return nil
}

func (p *pass) fileSentBy(ctx context.Context, v *catalog.ViewOp) (*catalog.FileRow, error) {
	id := v.Presented.Int64
	if id == 0 {
		known, err := catalog.KnownCopiesByKey(ctx, p.db, v.TrashDisk(), []string{sentToTrash(v)})
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if len(known) > 0 {
			id = known[0].FileID
		}
	}
	f, err := catalog.FileByID(ctx, p.db, id)
	if err == nil && f == nil {
		f, err = catalog.FileAt(ctx, p.db, v.Path2OrPath())
	}
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return f, nil
}

func (p *pass) changedBesideView(ctx context.Context, f *catalog.FileRow, v *catalog.ViewOp) (bool, error) {
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Disk == v.Disk || c.CreatedBy != solver.CreatedByUser || !c.FileKey.Valid || !c.LookedNS.Valid || c.LookedNS.Int64 <= v.AtNS ||
			(c.State != string(solver.CopyOK) && c.State != string(solver.CopySurplus)) {
			continue
		}
		directly, err := catalog.ChangedDirectlySince(ctx, p.db, f, c, v.AtNS)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if directly {
			return true, nil
		}
	}
	return false, nil
}
