package view

import (
	"maps"
	"slices"
	"strings"

	"github.com/peondusud/atoll/internal/solver"
)

// The kinds of the view's own operations, as view_ops holds them (specs.md §9).
const (
	OpCreate  = "create"
	OpMkdir   = "mkdir"
	OpSymlink = "symlink"
	OpWrite   = "write"
	// OpXattr is an extended attribute set or removed: what its disk holds at the path is presented, as for a write.
	OpXattr   = "xattr"
	OpRename  = "rename"
	OpReplace = "replace"
	// OpLink is a hard link: Path the name it was made from, Path2 the new name, on one disk (specs.md §21.2).
	OpLink   = "link"
	OpUnlink = "unlink"
	OpRmdir  = "rmdir"
	// OpMove is a new file whose write ran out of space, moved from Disk2 to Disk: what Disk2 holds at its path is
	// presented while Planned, and what Disk holds once its copy is at its name there (specs.md §21.2).
	OpMove = "move"
)

// Op is an operation of the view that no pass has taken in, as Resolve reads it (specs.md §21.2).
type Op struct {
	Kind string
	Disk string
	Path string
	// Path2 is the new path of a rename, a replacement or a hard link.
	Path2  string
	Folder bool
	// Disk2 is, for a move, the full disk the file leaves, and Planned says that its copy is not at its name on Disk yet:
	// the operation the move names is still its create there (specs.md §21.2).
	Disk2   string
	Planned bool
	// Holders are, for a folder's rename, the disks that held the folder when the view renamed it there
	// (view_op_holders): it renamed it on each (specs.md §21.2).
	Holders []string
}

// SourceKind says where what a path presents comes from.
type SourceKind string

// Where what a path presents comes from.
const (
	FromCatalog SourceKind = "catalog"
	FromDisk    SourceKind = "disk"
	Absent      SourceKind = "absent"
)

// Source is what a path resolves to once the view's own operations are laid over the catalog (specs.md §21.2).
type Source struct {
	Kind SourceKind
	// Disk is, from a disk, the disk whose look at the path presents it.
	Disk string
	// Paths are, from the catalog, the paths whose rows present it, the first that presents something: below a folder
	// renamed, the path below its old name, then below each later one, then the path itself, as a pass may have
	// recorded the rename before taking it in; and last each old name where the view made something since (Resolve).
	Paths []string
	// Through are the disks of the folders' renames of the view that carried the path to a row's path but its own: the
	// disks it renamed the folder on, each of which holds the path at the path itself (explained).
	Through []string
	// Via is, from a disk, the operation that decided it, its index among the operations given plus one: which file it
	// presents is that operation's to say (Tree.FileAt).
	Via int
}

// at says whether path is p or below it, by whole components.
func at(path, p string) bool {
	return path == p || strings.HasPrefix(path, p+"/")
}

// Resolve says what a path resolves to, the view's own operations given oldest first, the newest deciding: a path
// made, written, given an extended attribute, renamed or hard-linked to presents what its disk holds there, the name a hard link was made from
// staying as it was; a new file moved to another disk, what the disk it leaves holds while its copy is not at its name
// on the other yet, and what the other holds from then on; one deleted, removed, replaced or renamed from, or below a folder removed or renamed from,
// presents nothing; any other, the catalog's rows, below a folder renamed at its old name (specs.md §21.2). A folder is
// renamed on every disk that holds it, so a disk always holds a path at the path the view presents it at.
//
// An old name at or below which a later operation of the view, but for the folder's own renames, made something, or
// renamed or hard-linked something to, and left it there, is read last: a pass that took in what the disks hold has
// the view's own thing there, and the folder at its new name (conformance/models/README.md, flaw 44's cases at the old
// name, the maintainer's remedy of 2026-12-05, "made-past"). Before, the folder at its new name presented that thing
// once a pass had taken it in, a file the view renamed onto the old name among them, and the rename was never taken in.
func Resolve(ops []Op, path string) Source {
	q, qMade := path, false
	type name struct {
		path string
		made bool
	}
	var later []name
	chain := map[int]bool{}
	through := map[string]bool{}
	for i := len(ops) - 1; i >= 0; i-- {
		o := &ops[i]
		switch o.Kind {
		case OpCreate, OpMkdir, OpSymlink, OpWrite, OpXattr:
			if q == o.Path {
				return Source{Kind: FromDisk, Disk: o.Disk, Via: i + 1}
			}
		case OpUnlink:
			if q == o.Path {
				return Source{Kind: Absent}
			}
		case OpRmdir:
			if at(q, o.Path) {
				return Source{Kind: Absent}
			}
		case OpRename, OpReplace:
			switch {
			case o.Folder && at(q, o.Path2):
				through[o.Disk] = true
				for _, h := range o.Holders {
					through[h] = true
				}
				later = append(later, name{q, qMade})
				q = o.Path + q[len(o.Path2):]
				qMade = madeOver(ops, i, chain, o.Path, q)
				chain[i] = true
			case o.Folder && at(q, o.Path):
				return Source{Kind: Absent}
			case !o.Folder && q == o.Path2:
				return Source{Kind: FromDisk, Disk: o.Disk, Via: i + 1}
			case !o.Folder && q == o.Path:
				return Source{Kind: Absent}
			}
		case OpLink:
			if q == o.Path2 {
				return Source{Kind: FromDisk, Disk: o.Disk, Via: i + 1}
			}
		case OpMove:
			if q == o.Path {
				if o.Planned {
					return Source{Kind: FromDisk, Disk: o.Disk2, Via: i + 1}
				}
				return Source{Kind: FromDisk, Disk: o.Disk, Via: i + 1}
			}
		}
	}
	names := []name{{q, qMade}}
	for i := len(later) - 1; i >= 0; i-- {
		names = append(names, later[i])
	}
	var paths, last []string
	for _, n := range names {
		if n.made {
			last = append(last, n.path)
		} else {
			paths = append(paths, n.path)
		}
	}
	var disks []string
	if len(later) > 0 {
		disks = slices.Sorted(maps.Keys(through))
	}
	return Source{Kind: FromCatalog, Paths: append(paths, last...), Through: disks}
}

// explained gives the file at a row's path p for the path asked, its copies' clocks read as the view's renames explain
// them: below a folder's rename of the view done on a disk and not taken in, a copy of that disk at a row's path other
// than the path itself, whose clock is moved, a walk having found it at the place the rename put it, is in sync, and
// the view presents it at the path, as it presents a file's rename of the view from its disk; the take-in still waits
// for the decision of its move (moveUndecided). Before, the view presented nothing of it from that walk until a pass
// decided the move, settle later, the folder empty, and a removal of it through the view then hid its files for good
// (conformance/models/README.md, flaw 90, the maintainer's remedy of 2026-12-15, "the view's rename explains the
// clock"; specs.md §21.2).
func explained(file *File, s *Source, path, p string) *File {
	if file == nil || p == path || len(s.Through) == 0 {
		return file
	}
	var out *File
	for i := range file.Copies {
		c := &file.Copies[i]
		if c.GoneKind != string(solver.VerdictMoved) || c.OldPath != "" || !slices.Contains(s.Through, c.Disk) {
			continue
		}
		if out == nil {
			clone := *file
			clone.Copies = slices.Clone(file.Copies)
			out = &clone
		}
		out.Copies[i].GoneKind = ""
	}
	if out == nil {
		return file
	}
	return out
}

// madeOver says whether an operation of the view after the folder's rename at index i, but for the renames that carried
// the path asked (chain), made something at or above name within the folder's old name from, or renamed or hard-linked
// something there, and left it: the catalog's rows there are that thing's once a pass took it in ("made-past").
func madeOver(ops []Op, i int, chain map[int]bool, from, name string) bool {
	over := func(p string) bool { return p != "" && at(name, p) && at(p, from) }
	made := false
	for j := i + 1; j < len(ops); j++ {
		w := &ops[j]
		if chain[j] {
			continue
		}
		switch w.Kind {
		case OpCreate, OpMkdir, OpSymlink:
			if over(w.Path) {
				made = true
			}
		case OpLink:
			if over(w.Path2) {
				made = true
			}
		case OpRename, OpReplace:
			switch {
			case over(w.Path2):
				made = true
			case over(w.Path):
				made = false
			}
		case OpUnlink, OpRmdir:
			if over(w.Path) {
				made = false
			}
		}
	}
	return made
}

// Listing is what a folder's listing may hold once the view's own operations are laid over the catalog: the names the
// catalog lists at each of CatalogDirs, and Names, which the operations made or renamed directly below it, in byte
// order. Each is then resolved on its own, and one that presents nothing left out (specs.md §21.2).
type Listing struct {
	CatalogDirs []string
	Names       []string
}

// ListOf says what a folder's listing may hold, "" for the root.
func ListOf(ops []Op, dir string) Listing {
	var out Listing
	switch s := Resolve(ops, dir); s.Kind {
	case FromCatalog:
		out.CatalogDirs = s.Paths
	case FromDisk:
		out.CatalogDirs = []string{dir}
	case Absent:
		return out
	}
	for k := range ops {
		var target string
		switch o := &ops[k]; o.Kind {
		case OpCreate, OpMkdir, OpSymlink, OpWrite, OpXattr, OpMove:
			target = o.Path
		case OpRename, OpReplace, OpLink:
			target = o.Path2
		default:
			continue
		}
		for _, newer := range ops[k+1:] {
			if newer.Kind == OpRename && newer.Folder && at(target, newer.Path) {
				target = newer.Path2 + target[len(newer.Path):]
			}
		}
		parent, name := "", target
		if i := strings.LastIndexByte(target, '/'); i >= 0 {
			parent, name = target[:i], target[i+1:]
		}
		if parent == dir && !slices.Contains(out.Names, name) {
			out.Names = append(out.Names, name)
		}
	}
	slices.Sort(out.Names)
	return out
}
