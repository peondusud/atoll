package view

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
)

// ReadPolicy is [read] of the configuration (specs.md §7): which in-sync copy of a file the view reads.
type ReadPolicy struct {
	// PreferSpinning is read.policy = "prefer-spinning"; false is "oldest", which reads the original alone.
	PreferSpinning bool
	// Classes is read.classes: tags, a disk that carries an earlier one read first.
	Classes []string
}

// oneVersion says whether a file's copies in sync hold one version, so that one may be read for another. Not those of a
// file in conflict, or corrupt while it holds one: each holds its own until the conflict is resolved, and their rows
// stay as they were (specs.md §15.4, §15.7).
func oneVersion(file *File) bool {
	return file.State != solver.StateConflict && !file.ConflictHeld
}

// ReadOrder gives the disks whose copy of a file the view opens, best first (specs.md §7, §21.2,
// conformance/vectors/view_read.json). With "oldest", the copy presented alone. With "prefer-spinning", the copies in
// sync at the file's path on a data disk online, standby, readonly or draining, but those set aside (asideOf), and
// the copy presented in any case, a file's last copy, corrupt, among them: those on a disk not in standby first, then
// by the first class of read.classes the disk carries, then the copy presented, then by position. Of a file in
// conflict, or corrupt while it holds one, the copy presented alone, whatever the policy: the others hold other
// versions.
func ReadOrder(disks []Disk, file *File, presented string, p ReadPolicy) []string {
	if !p.PreferSpinning || !oneVersion(file) {
		return []string{presented}
	}
	byID := make(map[string]*Disk, len(disks))
	for i := range disks {
		byID[disks[i].ID] = &disks[i]
	}
	type reader struct {
		id                string
		asleep, presented bool
		class, position   int
	}
	var list []reader
	add := func(id string) {
		r := reader{id: id, presented: id == presented, class: len(p.Classes)}
		if d := byID[id]; d != nil {
			r.asleep, r.class, r.position = d.State == solver.DiskStandby, classOf(d.Tags, p.Classes), d.Position
		}
		list = append(list, r)
	}
	aside := asideOf(disks, file)
	for i := range file.Copies {
		c := &file.Copies[i]
		d := byID[c.Disk]
		if c.Disk == presented || d == nil || d.Cache || !inSync(c) || !readsFrom(d.State) || slices.Contains(aside, c.Disk) ||
			slices.ContainsFunc(list, func(r reader) bool { return r.id == c.Disk }) {
			continue
		}
		add(c.Disk)
	}
	add(presented)
	slices.SortStableFunc(list, func(a, b reader) int {
		return cmp.Or(boolFirst(!a.asleep, !b.asleep), cmp.Compare(a.class, b.class), boolFirst(a.presented, b.presented), cmp.Compare(a.position, b.position))
	})
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].id
	}
	return out
}

// readsFrom says whether the view may read a copy on a disk in that state, as §7 makes it eligible to be the original.
func readsFrom(s solver.DiskState) bool {
	switch s {
	case solver.DiskOnline, solver.DiskStandby, solver.DiskReadOnly, solver.DiskDraining:
		return true
	case solver.DiskMissing, solver.DiskFailed, solver.DiskRetired:
	}
	return false
}

// classOf gives the rank of the first class of read.classes a disk carries, len(classes) for a disk that carries none.
func classOf(tags, classes []string) int {
	for i, class := range classes {
		if slices.Contains(tags, class) {
			return i
		}
	}
	return len(classes)
}

// boolFirst orders true before false.
func boolFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// WithRead sets how the view reads (specs.md §7), before it is served, and gives the tree.
func (t *Tree) WithRead(p ReadPolicy) *Tree {
	t.read = p
	return t
}

// WithCache says whether the view presents the cache disks, as Atoll's own view does with view.engine = "atoll", before
// it is served, and gives the tree (specs.md §19).
func (t *Tree) WithCache(inView bool) *Tree {
	t.cacheInView = inView
	return t
}

// Open opens the data of a file node for reading, one name at a time below a disk's root and following no symlink:
// from the disk the node presents with read.policy = "oldest", and from the first copy ReadOrder gives that opens with
// "prefer-spinning", which the file keeps until it is closed, or until a read of it fails and falls over to another
// copy in sync (ReadFile; specs.md §7, §21.2). With none, it gives the first one's error.
func (t *Tree) Open(ctx context.Context, path string, n *Node) (*ReadFile, error) {
	order := []string{n.Disk}
	if t.read.PreferSpinning && n.Kind == NodeFile && !n.Ignored {
		var err error
		if order, err = t.readOrder(ctx, path, n); err != nil {
			return nil, err
		}
	}
	var first error
	for _, disk := range order {
		f, err := t.openOn(disk, path)
		if err == nil {
			return t.reading(ctx, path, f, disk), nil
		}
		if first == nil {
			first = err
		}
	}
	if fsx.IsAbsent(first) && n.Kind == NodeFile {
		// Below a folder the view renamed, a disk that missed the rename, as one with no handle as it ran, holds the
		// file at the old name until a pass takes the rename there: the same disk is read there, for reading alone
		// (specs.md §21.2; conformance/models/README.md, observation 4, the maintainer's remedy, 2026-11-28). So is an
		// ignored file, which the view presents from its entry's disk: before, it answered that nothing was there for
		// the window of a pass (the maintainer, 2026-12-17, "the ignored too").
		old, err := t.oldNames(ctx, path)
		if err != nil {
			return nil, err
		}
		for _, p := range old {
			for _, disk := range order {
				if f, err := t.openOn(disk, p); err == nil {
					return t.reading(ctx, path, f, disk), nil
				}
			}
		}
	}
	// The copy presented may have just left its name, as a move of Atoll's own to the trash leaves it until its commit:
	// the next copy in sync, in the order of §7, is opened in its place (specs.md §21.2; conformance/models/README.md,
	// flaw 9, the maintainer's remedy), at its path, or at its old name on a disk that missed a folder's rename of the
	// view, as a fall-over opens it (the maintainer, 2026-12-18, "old names too": before, such a copy was not opened).
	if fsx.IsAbsent(first) && n.Kind == NodeFile && !n.Ignored {
		next, names, err := t.nextCopies(ctx, path, n, order)
		if err != nil {
			return nil, err
		}
		for _, disk := range next {
			for _, name := range names {
				if f, err := t.openOn(disk, name); err == nil {
					return t.reading(ctx, path, f, disk), nil
				}
			}
		}
	}
	// The copy presented cannot be opened, and is not gone from its name: its disk fails, or the view's check found it
	// lost. Another copy in sync holds the same bytes, and is opened in its place, rather than an error while one is
	// sound (specs.md §21.2; the maintainer, 2026-12-09).
	if first != nil && !fsx.IsAbsent(first) && n.Kind == NodeFile && !n.Ignored {
		next, names, err := t.openFallover(ctx, path, n, order)
		if err != nil {
			return nil, err
		}
		for _, disk := range next {
			for _, name := range names {
				if f, err := t.openOn(disk, name); err == nil {
					slog.Warn("the copy the view presents cannot be opened, and another copy in sync is read", "path", path, "disk", n.Disk, "from", disk, "error", first)
					return t.reading(ctx, path, f, disk), nil
				}
			}
		}
	}
	return nil, first
}

// oldNames gives the names a path had below the folders the view renamed that no pass has taken in, in the order
// Resolve reads them, the path itself left out: none when no such rename is at or above it, or when it presents what
// is not the catalog's.
func (t *Tree) oldNames(ctx context.Context, path string) ([]string, error) {
	ops, err := t.ops(ctx)
	if err != nil {
		return nil, err
	}
	s := Resolve(ops, path)
	if s.Kind != FromCatalog {
		return nil, nil
	}
	return slices.DeleteFunc(slices.Clone(s.Paths), func(p string) bool { return p == path }), nil
}

// nextCopies gives the disks of the other copies in sync that hold a file at its path, those Open did not try, in the
// order of §7: the original among them, then the original of the rest, and so on, with the names those copies may sit
// at, the path first, then its old names below the folders the view renamed that no pass has taken in. None when the
// path presents another thing now, or what the view's own operations made, which no row holds; none of a file in
// conflict, whose copies hold several versions; and never a corrupt copy, which holds its file's path only when the
// file has no copy in sync.
func (t *Tree) nextCopies(ctx context.Context, path string, n *Node, tried []string) ([]string, []string, error) {
	disks, err := t.disks(ctx)
	if err != nil {
		return nil, nil, err
	}
	ops, err := t.ops(ctx)
	if err != nil {
		return nil, nil, err
	}
	s := Resolve(ops, path)
	if s.Kind != FromCatalog {
		return nil, nil, nil
	}
	rows, err := catalog.ViewRowsOf(ctx, t.db, s.Paths)
	if err != nil {
		return nil, nil, fmt.Errorf("catalog: %w", err)
	}
	for _, p := range s.Paths {
		file := explained(fileOf(rows[p].File), &s, path, p)
		if file == nil {
			continue
		}
		if !oneVersion(file) {
			return nil, nil, nil
		}
		rest := *file
		rest.Copies = slices.DeleteFunc(slices.Clone(file.Copies), func(c Copy) bool { return slices.Contains(tried, c.Disk) || !inSync(&c) })
		var out []string
		for len(rest.Copies) > 0 {
			got, err := Present(disks, &rest, nil, t.self)
			if err != nil {
				return nil, nil, err
			}
			if got == nil || got.Kind != NodeFile || got.Ignored {
				break
			}
			out = append(out, got.Disk)
			rest.Copies = slices.DeleteFunc(rest.Copies, func(c Copy) bool { return c.Disk == got.Disk })
		}
		return out, namesOf(&s, path), nil
	}
	return nil, nil, nil
}

// readOrder reads a file's rows again, and gives ReadOrder of them: the copy a node presents alone when the path
// presents another thing now, or what no row holds, as what the view's own operations made.
func (t *Tree) readOrder(ctx context.Context, path string, n *Node) ([]string, error) {
	disks, err := t.disks(ctx)
	if err != nil {
		return nil, err
	}
	ops, err := t.ops(ctx)
	if err != nil {
		return nil, err
	}
	s := Resolve(ops, path)
	if s.Kind != FromCatalog {
		return []string{n.Disk}, nil
	}
	rows, err := catalog.ViewRowsOf(ctx, t.db, s.Paths)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for _, p := range s.Paths {
		at := rows[p]
		file := explained(fileOf(at.File), &s, path, p)
		got, err := Present(disks, file, entriesOf(at.Entries), t.self)
		switch {
		case err != nil:
			return nil, err
		case got == nil:
			continue
		case got.Kind != NodeFile || got.Ignored || file == nil || got.Disk != n.Disk:
			return []string{n.Disk}, nil
		}
		return ReadOrder(disks, file, n.Disk, t.read), nil
	}
	return []string{n.Disk}, nil
}

// openOn opens the data of a file on one disk.
func (t *Tree) openOn(disk, path string) (fsx.File, error) {
	// Kept by the disk's roots, which let go of it once its check finds the disk lost (specs.md §21.2).
	return t.roots.Open(disk, func(root fsx.Dir) (fsx.File, error) {
		var f fsx.File
		err := walk(root, path, func(dir fsx.Dir, name string) error {
			opened, err := dir.OpenFile(name)
			if err != nil {
				return fmt.Errorf("%w", err)
			}
			f = opened
			return nil
		})
		if err != nil {
			return nil, err
		}
		return f, nil
	})
}
