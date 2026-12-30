package jobs

import (
	"context"
	"fmt"
	"path"
	"slices"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

func (p *pass) foldersSince(ctx context.Context, disk string, move watch.FolderMove) (map[string]bool, error) {
	key := folderKey{disk, move.From}
	if since, known := p.since[key]; known {
		return since, nil
	}
	since := map[string]bool{}
	if _, byView := p.viewMoves[key]; !byView {
		at, ok := p.lastChangeOfMove(ctx, disk, move)
		for i := range p.config.Disks {
			id := p.config.Disks[i].ID
			from, there, _, err := p.statLooked(ctx, id, move.From)
			if ok && err == nil && there && from.Kind == fsx.KindDir && bornAfter(&from, at) {
				since[id] = true
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("folder %q: %w", move.From, err)
	}
	p.since[key] = since
	return since, nil
}

func (p *pass) putInFolderSince(since map[string]bool, f *catalog.FileRow) bool {
	made := slices.DeleteFunc(slices.Clone(f.Copies), func(c catalog.CopyRow) bool { return c.State == string(solver.CopyPending) })
	return len(made) > 0 && !slices.ContainsFunc(made, func(c catalog.CopyRow) bool {
		return !since[c.Disk] || p.verdictOf(f, &c).Verdict != solver.VerdictThere
	})
}

func (p *pass) lastChangeOfMove(ctx context.Context, disk string, move watch.FolderMove) (int64, bool) {
	var last int64
	for to := move.To; to != "" && to != "." && !isAtOrBelow(move.From, to); to = path.Dir(to) {
		st, found, _, err := p.statLooked(ctx, disk, to)
		if err != nil || !found || st.Kind != fsx.KindDir {
			return 0, false
		}
		at, ok, err := solver.CreationTimeNS(st.Ctime.Sec, st.Ctime.Nsec)
		if err != nil || !ok {
			return 0, false
		}
		last = max(last, at)
	}
	return last, last > 0
}
