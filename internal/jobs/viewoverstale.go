package jobs

import (
	"context"
	"fmt"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// presentedWhen gives the name at which the view presented a file when an operation of its journal ran: its path,
// carried along the renames of the view done before that operation, in the order of their ids, as deletedThroughView
// follows it.
func (p *pass) presentedWhen(path string, id int64) string {
	for i := range p.viewOps {
		v := &p.viewOps[i]
		if v.ID >= id {
			break
		}
		if to, ok := carriedBy(v, path, ""); ok && v.State == catalog.OpDone {
			path = to
		}
	}
	return path
}

// replacedByView says that what a look found at a copy's place, of the inode key, is the file a replacement of the
// view, done and not taken in, put there over that copy's file, which the view presented at that name when it ran: the
// version presented replaced, whatever version that disk held, as the view never presents a stale copy (specs.md §15.4,
// §21.2; flaw 144 of conformance/models/README.md, the maintainer's remedy of 2026-12-20, "the last counts"). Before, a
// save through the view that landed on a copy a pass had just made stale read as a version of its own, and its file a
// conflict, though its user saved it twice through the view alone.
func (p *pass) replacedByView(f *catalog.FileRow, c *catalog.CopyRow, key string) bool {
	place := c.Place(f)
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		v := &open[i]
		if v.Kind == catalog.ViewReplace && !v.Folder && v.State == catalog.OpDone && v.Disk == c.Disk && v.Path2 == place &&
			v.FileKey == key && p.presentedWhen(f.Path, v.ID) == place {
			return true
		}
	}
	return false
}

// leftForAnother reads, of each replacement of the view done and not taken in, the copy its own disk held at its new
// name that is no copy of the file the view presented there when it ran: the copy of a file the view had renamed away
// from that name before, which waited there for a pass to follow that rename. The replacement sent that copy to the
// trash and put another file at the name: the copy is gone, and no change of its file nor a deletion of it, which its
// other copies keep at the name the view gave it; what is at the old name is a file of its own, which no row holds, the
// next pass's at once (specs.md §21.2; flaw 145 of conformance/models/README.md, the maintainer's remedy of 2026-12-20,
// "two files"). Before, it read as its file replaced: the new file took the name the view had given the other on every
// disk, nothing was left at the old one, and the file renamed went to the trash.
func (p *pass) leftForAnother(ctx context.Context) error {
	open := standingOps(p.viewOps, p.replacements)
	for i := range open {
		v := &open[i]
		key := sentToTrash(v)
		if v.Kind != catalog.ViewReplace || v.Folder || v.State != catalog.OpDone || key == "" || v.TrashDisk() != v.Disk || !p.walked[v.Disk] {
			continue
		}
		known, err := catalog.KnownCopiesByKey(ctx, p.db, v.Disk, []string{key})
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		for _, k := range known {
			s := watch.SeenOf(p.seen[v.Disk], k.FileID)
			if k.Path != v.Path2 || s == nil || s.Verdict != solver.VerdictReplaced || p.presentedWhen(k.FilePath, v.ID) == v.Path2 {
				continue
			}
			s.Verdict = solver.VerdictGone
			if p.leftFor == nil {
				p.leftFor = map[string]bool{}
			}
			p.leftFor[v.Disk+"\x00"+key] = true
			p.noRow[v.Disk] = append(p.noRow[v.Disk], v.Path2)
		}
	}
	return nil
}
