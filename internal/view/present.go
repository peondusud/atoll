package view

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/peondusud/atoll/internal/solver"
)

// Disk is what Atoll's own view knows of a disk (specs.md §21.2).
type Disk struct {
	ID       string
	Position int
	State    solver.DiskState
	// Cache says that the disk is a cache disk the view leaves out, as mergerfs's line does, with view.engine =
	// "mergerfs" (specs.md §19). With Atoll's own view, a cache disk is part of the view, and is not one of these.
	Cache bool
	// Capacity and Free are what the catalog holds, nil when it holds none yet.
	Capacity, Free *int64
	// Tags are the disk's tags, which read.classes names (specs.md §7).
	Tags []string
}

// Copy is a copy of the file at a path, as the catalog holds it: a nil field is one its row holds none of.
type Copy struct {
	Disk          string
	State         solver.CopyState
	Size, MtimeNS *int64
	Mode          *uint32
	UID, GID      *uint32
	Nlink         *int64
	CreationNS    *int64
	// CtimeNS is the change time the copy's last look found (copies.ctime_ns): with Size, MtimeNS and FileKey, what the
	// descriptor of a copy unchanged since says (asItsRow).
	CtimeNS     *int64
	FirstSeenNS int64
	// GoneKind is what the last look found when the copy's clock runs (copies.gone_kind), "" when it does not; OldPath
	// is where the copy sits when it has not followed its file's rename (copies.old_lpath), "" otherwise. Either way,
	// it holds nothing at the path (specs.md §9, §13.4).
	GoneKind string
	OldPath  string
	// FileKey is the copy's file key on its disk, its inode (copies.file_key), "" when its row records none.
	FileKey string
	// CreatedBy is who made the copy (copies.created_by), and Unverified says that no read verified it
	// (copies.verified_ns NULL): with its file's FirstSeenNS, they say whether it is set aside (asideOf).
	CreatedBy  string
	Unverified bool
	// Deleted says that the copy's file's deletion is decided there: a trash job deleted for it waits, queued or
	// running, which never runs on a failed disk (stands).
	Deleted bool
}

// File is the file at a path, as its row holds it.
type File struct {
	// ID is the file's files.id, 0 where none is known.
	ID    int64
	State solver.State
	// Original is files.original_disk, "" when it names none; ConflictHeld says that the file, corrupt, holds a
	// conflict (specs.md §4).
	Original     string
	ConflictHeld bool
	Size         int64
	MtimeNS      int64
	FirstSeenNS  int64
	Copies       []Copy
}

// asideOf gives the disks of a file's copies set aside, nil for most files: a user copy first seen after its file and
// never verified, which may hold an older version a disk added brought, while another copy holds the file. The view
// presents one only when no other copy is eligible, and reads none but the copy it presents (adopted-pending, the
// maintainer's remedy of 2026-12-08 for flaw 65 of conformance/models/README.md; specs.md §7).
func asideOf(disks []Disk, file *File) []string {
	state := map[string]solver.DiskState{}
	at := func(i int) solver.AsideCopy {
		c := &file.Copies[i]
		return solver.AsideCopy{State: c.State, DiskState: state[c.Disk], CreatedBy: c.CreatedBy, FirstSeenNS: c.FirstSeenNS, Verified: !c.Unverified}
	}
	// Most files have no copy a disk added may have brought: they are told so with nothing made.
	some := false
	for i := range file.Copies {
		c := at(i)
		some = some || solver.Adopted(&c, file.FirstSeenNS)
	}
	if !some {
		return nil
	}
	for _, d := range disks {
		state[d.ID] = d.State
	}
	copies := make([]solver.AsideCopy, len(file.Copies))
	for i := range copies {
		copies[i] = at(i)
	}
	var out []string
	for i, aside := range solver.SetAside(file.FirstSeenNS, copies) {
		if aside {
			out = append(out, file.Copies[i].Disk)
		}
	}
	return out
}

// Entry is what one disk holds at a path that is no file of the catalog: a folder, a symlink or an ignored file.
type Entry struct {
	Disk          string
	Kind          solver.EntryKind
	Mode          *uint32
	UID, GID      *uint32
	Size, MtimeNS *int64
	Target        string
}

// NodeKind is what a path presents.
type NodeKind string

// What a path presents.
const (
	NodeFile    NodeKind = "file"
	NodeDir     NodeKind = "dir"
	NodeSymlink NodeKind = "symlink"
)

// Node is what a path of the view presents: its attributes, and the disk whose copy or entry they are.
type Node struct {
	Kind NodeKind
	Disk string
	// Ignored says that a file is an ignored one, read from its entry's disk.
	Ignored  bool
	Mode     uint32
	UID, GID uint32
	Size     int64
	MtimeNS  int64
	Nlink    int64
	// FileKey is the file key of the copy a file presents, its inode on Disk, "" when none is known: with Nlink, it
	// says which paths share their inode number through the view (specs.md §21.2).
	FileKey string
	// FileID is the file of the catalog it presents, its files.id, 0 for anything else: what the view made or brought
	// there itself, looked at on its disk, a folder, a symbolic link, an ignored file. A replacement journals it
	// (view_ops.presented_id; specs.md §21.2; flaw 148).
	FileID int64
	Target string
}

// Owner is the owner of the view's own process, which presents what a row lacks.
type Owner struct {
	UID, GID uint32
}

// Defaults of what a row lacks (specs.md §21.2).
const (
	defaultDirMode  = 0o755
	defaultFileMode = 0o644
)

// presentOrder gives each disk that presents its rank: those online, standby, readonly or draining, by position, then
// those failed, by position, as mergerfs reads its branches (specs.md §21.1, §21.2). A disk missing or retired has
// none, and nor has a cache disk the view leaves out, as mergerfs's line does (specs.md §19).
func presentOrder(disks []Disk) map[string]int {
	var first, last []Disk
	for _, d := range disks {
		if d.Cache {
			continue
		}
		switch d.State {
		case solver.DiskOnline, solver.DiskStandby, solver.DiskReadOnly, solver.DiskDraining:
			first = append(first, d)
		case solver.DiskFailed:
			last = append(last, d)
		case solver.DiskMissing, solver.DiskRetired:
			// It presents nothing.
		}
	}
	byPosition := func(a, b Disk) int { return cmp.Compare(a.Position, b.Position) }
	slices.SortFunc(first, byPosition)
	slices.SortFunc(last, byPosition)
	rank := map[string]int{}
	for i, d := range append(first, last...) {
		rank[d.ID] = i
	}
	return rank
}

// inSync says whether a copy holds its file's version at its path on its disk: one ok or surplus does, its clock not
// running and its file's rename followed, as a source of the plan (specs.md §13.4). A copy its last look did not find
// at its name, or that sits at an old one, has nothing to read there.
func inSync(c *Copy) bool {
	return (c.State == solver.CopyOK || c.State == solver.CopySurplus) && c.GoneKind == "" && c.OldPath == ""
}

// holds says whether a copy holds its file at its path on its disk, for the view: one in sync does. So does a corrupt
// copy, at its name, of a file that has no copy ok or surplus left on any disk: the last copy of its version, which
// nothing can repair, and which mergerfs goes on presenting. The view presents it too, rather than a file gone from
// it, at whose path a file made anew would meet it or land on another disk (the maintainer, 2026-12-09; specs.md §7,
// §21.2; the exception of invariant 14). While a copy in sync is left, on a disk away too, a corrupt one holds nothing.
func holds(file *File, c *Copy) bool {
	if inSync(c) {
		return true
	}
	return c.State == solver.CopyCorrupt && c.GoneKind == "" && c.OldPath == "" && !slices.ContainsFunc(file.Copies, func(o Copy) bool {
		return o.State == solver.CopyOK || o.State == solver.CopySurplus
	})
}

// stands says whether a copy that holds its file at the path may stand for it: any on a disk not failed; one on a failed
// disk only where failed-branch-alone would keep that disk's mergerfs branch for it (catalog.FailedNeeded): not once
// the file's deletion is decided there, a trash job deleted for the copy, which never runs on a failed disk, nor while
// another copy's clock runs, but one Atoll's own operation set, as a deletion through mergerfs or directly may wait for
// deletes.debounce. A trash job counts for its copy alone, as catalog.FailedNeeded counts it for its disk; and it goes
// by file, where mergerfs's branch is the disk's: a failed disk's copy of a file deleted is never presented, whatever
// the other files there (failed-deleted-hidden, the maintainer's remedy of 2026-12-08 for flaw 67 of
// conformance/models/README.md; specs.md §21.2).
func stands(file *File, c *Copy, failed bool) bool {
	if !failed {
		return true
	}
	if c.Deleted {
		return false
	}
	for i := range file.Copies {
		if o := &file.Copies[i]; o.Disk != c.Disk && o.GoneKind != "" && o.GoneKind != string(solver.VerdictOwn) {
			return false
		}
	}
	return true
}

// Present says what a path presents, from the catalog's rows for it: nil when it is absent (specs.md §21.2). The first
// disk that holds a copy ok or surplus of the file, or an entry, says what the path is, as mergerfs's ff does.
func Present(disks []Disk, file *File, entries []Entry, self Owner) (*Node, error) {
	rank := presentOrder(disks)
	failed := map[string]bool{}
	for _, d := range disks {
		failed[d.ID] = d.State == solver.DiskFailed
	}
	best, copyFirst := -1, false
	var entry *Entry
	if file != nil {
		for i := range file.Copies {
			c := &file.Copies[i]
			if r, ok := rank[c.Disk]; ok && holds(file, c) && stands(file, c, failed[c.Disk]) && (best < 0 || r < best) {
				best, copyFirst = r, true
			}
		}
	}
	for i := range entries {
		// A copy at the same rank comes first: one disk holds one thing at a path, and its file's row is the newer.
		if r, ok := rank[entries[i].Disk]; ok && (best < 0 || r < best) {
			best, copyFirst, entry = r, false, &entries[i]
		}
	}
	switch {
	case best < 0:
		return nil, nil
	case copyFirst:
		return presentFile(disks, rank, file, self)
	}
	n := presentEntry(entry, self)
	if n.Kind == NodeDir {
		// What is below a folder spans its disks, and the kernel checks a caller against one mode alone (specs.md §21.2).
		for i := range entries {
			if e := &entries[i]; e != entry && e.Kind == solver.EntryDir {
				if _, ok := rank[e.Disk]; ok {
					n.Mode = narrow(n, presentEntry(e, self))
				}
			}
		}
	}
	return n, nil
}

// Classes of a mode's permission bits, as the kernel picks one for a caller.
const (
	classOwner = iota
	classGroup
	classOthers
)

// classBits gives the permission bits of a class of a mode.
func classBits(mode uint32, class int) uint32 {
	return mode >> (3 * (classOthers - class)) & 0o7
}

// narrow gives the mode of the folder n presents, narrowed by another folder at its path on another disk, so that no
// caller is given through n, by its permission bits, what that folder may refuse it there (specs.md §21.2;
// conformance/vectors/view_node.json). A caller of n's owner is, there, of that folder's owner when it is the same
// account, and otherwise of its group or of its others, as nothing here says which groups an account is in; a caller of
// n's group or of its others may be that folder's owner when it is another account, and is of its group, or of its
// others, when the two have one group, or may be of either otherwise. Each class keeps the bits every class it may be
// there gives. The sticky bit of either is kept, as it narrows who removes a name; setuid and setgid are n's, as are its
// owner and group.
func narrow(n, other *Node) uint32 {
	sameOwner, sameGroup := other.UID == n.UID, other.GID == n.GID
	var may [3][]int
	if sameOwner {
		may[classOwner] = []int{classOwner}
	} else {
		may[classOwner] = []int{classGroup, classOthers}
		may[classGroup] = []int{classOwner}
		may[classOthers] = []int{classOwner}
	}
	if sameGroup {
		may[classGroup] = append(may[classGroup], classGroup)
		may[classOthers] = append(may[classOthers], classOthers)
	} else {
		may[classGroup] = append(may[classGroup], classGroup, classOthers)
		may[classOthers] = append(may[classOthers], classGroup, classOthers)
	}
	mode := n.Mode&0o6000 | (n.Mode|other.Mode)&0o1000
	for class := classOwner; class <= classOthers; class++ {
		bits := classBits(n.Mode, class)
		for _, there := range may[class] {
			bits &= classBits(other.Mode, there)
		}
		mode |= bits << (3 * (classOthers - class))
	}
	return mode
}

// presentFile presents a file's original (specs.md §7), or, when no copy is eligible, its first copy that holds its
// path and stands for it: one on a failed disk, or its last copy, corrupt.
func presentFile(disks []Disk, rank map[string]int, file *File, self Owner) (*Node, error) {
	position := map[string]int{}
	state := map[string]solver.DiskState{}
	for _, d := range disks {
		position[d.ID], state[d.ID] = d.Position, d.State
	}
	candidates := make([]solver.Candidate, 0, len(file.Copies))
	aside := asideOf(disks, file)
	for _, c := range file.Copies {
		dstate, ok := state[c.Disk]
		if _, ranked := rank[c.Disk]; !ok || !ranked || !holds(file, &c) {
			continue
		}
		candidates = append(candidates, solver.Candidate{Disk: c.Disk, Position: position[c.Disk], State: c.State, DiskState: dstate,
			CreationNS: c.CreationNS, FirstSeenNS: c.FirstSeenNS, Aside: slices.Contains(aside, c.Disk)})
	}
	previous := ""
	if file.State == solver.StateConflict || file.ConflictHeld {
		previous = file.Original
	}
	original, err := solver.SelectOriginal(candidates, previous)
	if err != nil {
		return nil, fmt.Errorf("view: %w", err)
	}
	var chosen *Copy
	for i := range file.Copies {
		c := &file.Copies[i]
		r, ok := rank[c.Disk]
		switch {
		case original != "":
			if c.Disk == original && holds(file, c) {
				chosen = c
			}
		case ok && holds(file, c) && stands(file, c, state[c.Disk] == solver.DiskFailed) && (chosen == nil || r < rank[chosen.Disk]):
			chosen = c
		}
	}
	if chosen == nil {
		return nil, nil
	}
	n := &Node{Kind: NodeFile, Disk: chosen.Disk, Mode: defaultFileMode, UID: self.UID, GID: self.GID, Size: file.Size, MtimeNS: file.MtimeNS, Nlink: 1,
		FileKey: chosen.FileKey, FileID: file.ID}
	if chosen.Mode != nil {
		n.Mode = *chosen.Mode
	}
	if chosen.UID != nil && chosen.GID != nil {
		n.UID, n.GID = *chosen.UID, *chosen.GID
	}
	if chosen.Size != nil {
		n.Size = *chosen.Size
	}
	if chosen.MtimeNS != nil {
		n.MtimeNS = *chosen.MtimeNS
	}
	if chosen.Nlink != nil {
		n.Nlink = *chosen.Nlink
	}
	return n, nil
}

// presentEntry presents a folder, a symlink or an ignored file from its first disk's row.
func presentEntry(e *Entry, self Owner) *Node {
	n := &Node{Kind: NodeFile, Disk: e.Disk, Ignored: true, Mode: defaultFileMode, UID: self.UID, GID: self.GID, Nlink: 1}
	switch e.Kind {
	case solver.EntryDir:
		n.Kind, n.Ignored, n.Mode = NodeDir, false, defaultDirMode
	case solver.EntrySymlink:
		n.Kind, n.Ignored, n.Mode, n.Target, n.Size = NodeSymlink, false, defaultDirMode, e.Target, int64(len(e.Target))
	case solver.EntryIgnored:
	}
	if e.Mode != nil {
		n.Mode = *e.Mode
	}
	if e.UID != nil && e.GID != nil {
		n.UID, n.GID = *e.UID, *e.GID
	}
	if e.Size != nil {
		n.Size = *e.Size
	}
	if e.MtimeNS != nil {
		n.MtimeNS = *e.MtimeNS
	}
	return n
}

// Statfs is what statfs gives of the view.
type Statfs struct {
	Bsize, Blocks, Bfree, Bavail, Namemax uint64
}

// blockSize is the block statfs counts in.
const blockSize = 4096

// StatfsOf sums the data disks that present, from what the catalog holds (specs.md §21.2): the size and the free
// space, each disk rounded down to whole blocks; the free space is also the space available.
func StatfsOf(disks []Disk) Statfs {
	out := Statfs{Bsize: blockSize, Namemax: 255}
	rank := presentOrder(disks)
	for _, d := range disks {
		if _, ok := rank[d.ID]; !ok || d.Cache {
			continue
		}
		if d.Capacity != nil && *d.Capacity > 0 {
			out.Blocks += uint64(*d.Capacity) / blockSize
		}
		if d.Free != nil && *d.Free > 0 {
			out.Bfree += uint64(*d.Free) / blockSize
		}
	}
	out.Bavail = out.Bfree
	return out
}
