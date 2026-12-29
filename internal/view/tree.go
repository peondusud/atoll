package view

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
)

// Tree answers what Atoll's own view presents, from the catalog alone, so that browsing wakes no disk (specs.md
// §21.2). Only Open reads a disk.
type Tree struct {
	db    *sql.DB
	self  Owner
	roots Roots
	// mountedNS is the time the view was mounted, which its root presents.
	mountedNS int64
	// read is how it reads a file's data (specs.md §7).
	read ReadPolicy
	// cacheInView says that it presents the cache disks, as Atoll's own view does with view.engine = "atoll"
	// (specs.md §19).
	cacheInView bool
	// unheld are, for a take-in, the folders' renames and removals of the view that journaled their holders (TakenIn).
	unheld []unheld
	// xattrsFromCatalog says that it gives the user. attributes of a file or a folder from a look's read the catalog
	// vouches for, view.xattrs_from_catalog (specs.md §21.2).
	xattrsFromCatalog bool
}

// NewTree makes the tree of a view, mounted at mountedNS, whose own process is owned by self.
func NewTree(db *sql.DB, roots Roots, self Owner, mountedNS int64) *Tree {
	return &Tree{db: db, self: self, roots: roots, mountedNS: mountedNS}
}

// ErrUnreadable says that the disk a node presents cannot be read now.
var ErrUnreadable = errors.New("the disk of that copy cannot be read now")

// Root is what the root presents: a folder, 0755, owned by the view's own process, of the time it was mounted.
func (t *Tree) Root() *Node {
	return &Node{Kind: NodeDir, Mode: defaultDirMode, UID: t.self.UID, GID: t.self.GID, MtimeNS: t.mountedNS, Nlink: 1}
}

// Lookup says what a path presents, nil when it is absent. The path is the logical path, "" for the root. The view's
// own operations that no pass has taken in are laid over the catalog's rows (specs.md §21.2): what one made or wrote
// is looked at on its disk, and ErrUnreadable says that its disk cannot be read now.
func (t *Tree) Lookup(ctx context.Context, path string) (*Node, error) {
	if path == "" {
		return t.Root(), nil
	}
	disks, err := t.disks(ctx)
	if err != nil {
		return nil, err
	}
	ops, err := t.ops(ctx)
	if err != nil {
		return nil, err
	}
	s := Resolve(ops, path)
	var rows map[string]catalog.ViewAt
	if s.Kind == FromCatalog {
		if rows, err = catalog.ViewRowsOf(ctx, t.db, s.Paths); err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
	}
	return t.present(disks, s, path, rows)
}

// FileAt gives the file of the catalog the view presents at a path, its files.id, 0 when it presents none there, or
// what it made itself (specs.md §21.2; flaw 148 of conformance/models/README.md, the maintainer's remedy of 2026-12-21,
// "journal the file presented"), which a replacement journals: the file the catalog's rows present there; or, where an
// operation of the view decides what the path presents, the file whose copy the disk it presents from holds there, by
// its inode, the catalog's copy of that disk with that file key (flaw 156, the maintainer's remedy of 2026-12-21, "by
// the inode"). Where the catalog knows no copy by that inode, or that disk cannot be looked at now, it is the file the
// operation carried there, along the operations before it, whose names no disk is looked at for, as they may hold
// something else since: a file renamed there is the file renamed; one renamed onto
// it too, unless the view made it itself, as the temporary file of a save, which leaves the file it replaced at that
// name, the one its row names, in a version of its own; one written or given an extended attribute there stays the file it was; anything
// made, linked or moved there for room is the view's own. Before, the operations alone said it, and a rename of the
// view left planned by an error, which never ran, made the save that followed it another file's.
func (t *Tree) FileAt(ctx context.Context, path string) (int64, error) {
	disks, err := t.disks(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := catalog.OpenViewOps(ctx, t.db)
	if err != nil {
		return 0, fmt.Errorf("catalog: %w", err)
	}
	return t.fileAt(ctx, disks, rows, opsOf(rows), path, 0)
}

func (t *Tree) fileAt(ctx context.Context, disks []Disk, rows []catalog.ViewOp, ops []Op, path string, beforeNS int64) (int64, error) {
	s := Resolve(ops, path)
	switch s.Kind {
	case Absent:
		return 0, nil
	case FromDisk:
		if beforeNS == 0 {
			if id, err := t.fileByKey(ctx, s.Disk, path); err != nil || id != 0 {
				return id, err
			}
		}
		if s.Via == 0 {
			return 0, nil
		}
		o, before := &ops[s.Via-1], ops[:s.Via-1]
		switch o.Kind {
		case OpRename, OpReplace:
			id, err := t.fileAt(ctx, disks, rows, before, o.Path, rows[s.Via-1].AtNS)
			if err != nil || id != 0 || o.Kind == OpRename {
				return id, err
			}
			if replaced := rows[s.Via-1].Presented; replaced.Valid {
				return replaced.Int64, nil
			}
			return t.fileAt(ctx, disks, rows, before, o.Path2, rows[s.Via-1].AtNS)
		case OpWrite, OpXattr:
			return t.fileAt(ctx, disks, rows, before, path, beforeNS)
		}
		return 0, nil
	case FromCatalog:
	}
	at, err := catalog.ViewRowsOf(ctx, t.db, s.Paths)
	if err != nil {
		return 0, fmt.Errorf("catalog: %w", err)
	}
	n, err := t.present(disks, s, path, at)
	if err != nil || n == nil {
		return 0, err
	}
	for _, rows := range at {
		if beforeNS != 0 && rows.File != nil && rows.File.ID == n.FileID && rows.File.FirstSeenNS > beforeNS {
			return 0, nil
		}
	}
	return n.FileID, nil
}

func (t *Tree) ReplacedCopyAt(ctx context.Context, disk, path string, replacing int64) (*catalog.KnownCopy, error) {
	id, err := t.fileByKey(ctx, disk, path)
	if err != nil || id == 0 {
		return nil, err
	}
	f, err := catalog.FileByID(ctx, t.db, id)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if f == nil || f.State == string(solver.StateConflict) || f.State == string(solver.StateCorrupt) || f.ConflictHeld {
		return nil, nil
	}
	rows, err := catalog.OpenViewOps(ctx, t.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	by := -1
	for i := range rows {
		v := &rows[i]
		if v.State != catalog.OpDone || v.Folder {
			continue
		}
		if v.Kind == catalog.ViewReplace && v.Path2 == path && v.Presented.Valid && v.Presented.Int64 == id {
			by = i
		} else if by >= 0 && v.Disk == disk && (v.Path == path || v.Path2 == path) {
			by = -1
		}
	}
	if id != replacing && (by < 0 || slices.ContainsFunc(rows[by+1:], func(v catalog.ViewOp) bool { return v.Folder })) {
		return nil, nil
	}
	for i := range f.Copies {
		c := &f.Copies[i]
		if c.Disk != disk || !c.FileKey.Valid || c.State != string(solver.CopyOK) && c.State != string(solver.CopySurplus) || id != replacing && c.CtimeNS.Int64 > rows[by].AtNS {
			continue
		}
		return &catalog.KnownCopy{Path: path, FilePath: f.Path, FileID: id, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, FileKey: c.FileKey}, nil
	}
	return nil, nil
}

func (t *Tree) NameOfCopy(ctx context.Context, disk, path string) (string, error) {
	id, err := t.fileByKey(ctx, disk, path)
	if err != nil || id == 0 {
		return "", err
	}
	name, places, err := catalog.PlacesOfCopy(ctx, t.db, id, disk)
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	disks, err := t.disks(ctx)
	if err != nil {
		return "", err
	}
	rows, err := catalog.OpenViewOps(ctx, t.db)
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	ops := opsOf(rows)
	for i := range ops {
		o := &ops[i]
		if o.Kind == OpReplace && !o.Folder && o.Path2 == name {
			return "", nil
		}
		name = takenAlong(o, name)
		if o.Disk == disk || slices.Contains(o.Holders, disk) {
			for j := range places {
				places[j] = takenAlong(o, places[j])
			}
		}
	}
	if name == path || !slices.Contains(places, path) {
		return "", nil
	}
	if now, err := t.fileAt(ctx, disks, rows, ops, name, 0); err != nil || now != id {
		return "", err
	}
	if s := Resolve(ops, name); s.Kind == FromDisk {
		if n, err := t.look(s.Disk, name); err == nil && n != nil && n.Kind != NodeFile {
			return "", nil
		}
	}
	return name, nil
}

func takenAlong(o *Op, path string) string {
	switch {
	case o.Kind != OpRename && o.Kind != OpReplace:
	case o.Folder && at(path, o.Path):
		return o.Path2 + path[len(o.Path):]
	case !o.Folder && path == o.Path:
		return o.Path2
	}
	return path
}

// fileByKey gives the file of the catalog whose copy a disk holds at a path, by the inode a look finds there: the copy
// of that disk the catalog knows by that file key, of the same birth time where both are known, as an inode reused is
// another file's; the one the catalog places at that path where two have that key. It gives 0 where the disk holds no
// regular file there, where the catalog knows none or two at other paths, and where the disk cannot be looked at now.
func (t *Tree) fileByKey(ctx context.Context, disk, path string) (int64, error) {
	var st fsx.Stat
	found := false
	err := t.roots.Root(disk, func(root fsx.Dir) error {
		return walk(root, path, func(dir fsx.Dir, name string) error {
			s, err := dir.Stat(name)
			if err != nil {
				return fmt.Errorf("%w", err)
			}
			st, found = s, true
			return nil
		})
	})
	if err != nil {
		return 0, nil //nolint:nilerr // a disk that cannot be looked at now names no file
	}
	if !found || st.Kind != fsx.KindFile {
		return 0, nil
	}
	born, hasBorn, bornErr := solver.CreationTimeNS(st.Birth.Sec, st.Birth.Nsec)
	hasBorn = hasBorn && st.HasBirth && bornErr == nil
	id, err := catalog.FileOfKey(ctx, t.db, disk, path, strconv.FormatUint(st.Ino, 10), born, hasBorn)
	if err != nil {
		return 0, fmt.Errorf("catalog: %w", err)
	}
	return id, nil
}

// present says what a path presents from what it resolves to: from the catalog, the rows at the first of its paths
// that presents something; from a disk, what a look finds there.
func (t *Tree) present(disks []Disk, s Source, path string, rows map[string]catalog.ViewAt) (*Node, error) {
	switch s.Kind {
	case Absent:
		return nil, nil
	case FromDisk:
		return t.look(s.Disk, path)
	case FromCatalog:
	}
	for _, p := range s.Paths {
		at := rows[p]
		n, err := Present(disks, explained(fileOf(at.File), &s, path, p), entriesOf(at.Entries), t.self)
		if err != nil || n != nil {
			return n, err
		}
	}
	return nil, nil
}

// ops gives the view's own operations that no pass has taken in, oldest first.
func (t *Tree) ops(ctx context.Context) ([]Op, error) {
	rows, err := catalog.OpenViewOps(ctx, t.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return opsOf(rows), nil
}

func opsOf(rows []catalog.ViewOp) []Op {
	out := make([]Op, 0, len(rows))
	for i := range rows {
		out = append(out, OpOf(&rows[i]))
	}
	return out
}

// look says what a disk holds at a path, as a look there finds it, nil when it holds nothing. A folder presents one
// link, as one of the catalog does (specs.md §21.2).
func (t *Tree) look(disk, path string) (*Node, error) {
	var n *Node
	err := t.roots.Root(disk, func(root fsx.Dir) error {
		return walk(root, path, func(dir fsx.Dir, name string) error {
			st, target, err := fsx.LookAt(dir, name)
			if err != nil {
				return fmt.Errorf("%w", err)
			}
			n = NodeOfStat(disk, &st, target)
			return nil
		})
	})
	switch {
	case fsx.IsAbsent(err):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return n, nil
}

// walk opens each folder of a path below a root, one name at a time and following no symlink, and gives the last
// one, with the path's last name, to use.
func walk(root fsx.Dir, path string, use func(dir fsx.Dir, name string) error) error {
	parts := strings.Split(path, "/")
	dir := root
	for i, name := range parts[:len(parts)-1] {
		next, err := dir.OpenDir(name)
		if i > 0 {
			_ = dir.Close()
		}
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		dir = next
	}
	if len(parts) > 1 {
		defer func() { _ = dir.Close() }()
	}
	return use(dir, parts[len(parts)-1])
}

// Child is a name directly below a folder, and what it presents.
type Child struct {
	Name string
	Node Node
}

// List gives each name directly below a folder that presents something, with what it presents, in byte order
// (specs.md §21.2).
func (t *Tree) List(ctx context.Context, dir string) ([]Child, error) {
	disks, err := t.disks(ctx)
	if err != nil {
		return nil, err
	}
	ops, err := t.ops(ctx)
	if err != nil {
		return nil, err
	}
	l := ListOf(ops, dir)
	set := map[string]bool{}
	for _, name := range l.Names {
		set[name] = true
	}
	for _, d := range l.CatalogDirs {
		names, err := catalog.ViewNames(ctx, t.db, d)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		for _, name := range names {
			set[name] = true
		}
	}
	names := slices.Sorted(maps.Keys(set))
	sources := make([]Source, len(names))
	var paths []string
	for i, name := range names {
		sources[i] = Resolve(ops, join(dir, name))
		paths = append(paths, sources[i].Paths...)
	}
	rows, err := catalog.ViewRowsOf(ctx, t.db, paths)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	out := make([]Child, 0, len(names))
	for i, name := range names {
		n, err := t.present(disks, sources[i], join(dir, name), rows)
		switch {
		case errors.Is(err, ErrUnreadable):
			// What the view made on a disk that cannot be read now is left out of a listing, as a file none of whose
			// copies can be presented is.
		case err != nil:
			return nil, err
		case n != nil:
			out = append(out, Child{Name: name, Node: *n})
		}
	}
	return out, nil
}

// join gives the logical path of a name in a folder, "" for the root.
func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// Statfs sums the disks, from the catalog.
func (t *Tree) Statfs(ctx context.Context) (Statfs, error) {
	disks, err := t.disks(ctx)
	if err != nil {
		return Statfs{}, err
	}
	return StatfsOf(disks), nil
}

func (t *Tree) disks(ctx context.Context) ([]Disk, error) {
	rows, err := catalog.ViewDisks(ctx, t.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	out := make([]Disk, 0, len(rows))
	for _, r := range rows {
		d := Disk{ID: r.ID, Position: r.Position, State: solver.DiskState(r.State), Cache: r.Cache && !t.cacheInView, Tags: r.Tags}
		if r.Capacity.Valid {
			d.Capacity = &r.Capacity.Int64
		}
		if r.Free.Valid {
			d.Free = &r.Free.Int64
		}
		out = append(out, d)
	}
	return out, nil
}

func fileOf(f *catalog.ViewFile) *File {
	if f == nil {
		return nil
	}
	out := &File{ID: f.ID, State: solver.State(f.State), Original: f.Original, ConflictHeld: f.ConflictHeld, Size: f.Size, MtimeNS: f.MtimeNS, FirstSeenNS: f.FirstSeenNS}
	for i := range f.Copies {
		c := &f.Copies[i]
		out.Copies = append(out.Copies, Copy{
			Disk: c.Disk, State: solver.CopyState(c.State), Size: int64Of(c.Size), MtimeNS: int64Of(c.MtimeNS), Nlink: int64Of(c.Nlink),
			Mode: uint32Of(c.Mode), UID: uint32Of(c.UID), GID: uint32Of(c.GID), CreationNS: int64Of(c.BtimeNS), CtimeNS: int64Of(c.CtimeNS), FirstSeenNS: c.FirstSeenNS,
			GoneKind: c.GoneKind, OldPath: c.OldPath, FileKey: c.FileKey, CreatedBy: c.CreatedBy, Unverified: !c.Verified, Deleted: c.Deleted,
		})
	}
	return out
}

func entriesOf(rows []catalog.ViewEntry) []Entry {
	out := make([]Entry, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, Entry{
			Disk: r.Disk, Kind: solver.EntryKind(r.Kind), Mode: uint32Of(r.Mode), UID: uint32Of(r.UID), GID: uint32Of(r.GID),
			Size: int64Of(r.Size), MtimeNS: int64Of(r.MtimeNS), Target: string(r.Target),
		})
	}
	return out
}

func int64Of(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

func uint32Of(v sql.NullInt64) *uint32 {
	if !v.Valid || v.Int64 < 0 || v.Int64 > 1<<32-1 {
		return nil
	}
	u := uint32(v.Int64)
	return &u
}
