package view

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"sync"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
)

// CopyLook is what a descriptor says of the copy it holds open: what a walk compares with the copy's row to tell whether
// it changed (specs.md §15.10).
type CopyLook struct {
	Size, MtimeNS, CtimeNS int64
	// FileKey is the copy's file key on its disk, its inode, as copies.file_key holds it.
	FileKey string
}

// lookOf gives the look of what a descriptor says.
func lookOf(st *fsx.Stat) (*CopyLook, error) {
	mtime, err := solver.TimeNS(st.Mtime.Sec, st.Mtime.Nsec)
	if err != nil {
		return nil, fmt.Errorf("modification time: %w", err)
	}
	ctime, err := solver.TimeNS(st.Ctime.Sec, st.Ctime.Nsec)
	if err != nil {
		return nil, fmt.Errorf("change time: %w", err)
	}
	return &CopyLook{Size: st.Size, MtimeNS: mtime, CtimeNS: ctime, FileKey: strconv.FormatUint(st.Ino, 10)}, nil
}

// asItsRow says whether a look at a copy found what its row says: its size, its modification and change times and its
// file key, as a walk asks before it takes a copy for unchanged (specs.md §15.10). A row that lacks one says nothing
// of what its disk holds.
func asItsRow(c *Copy, l *CopyLook) bool {
	return c.Size != nil && *c.Size == l.Size && c.MtimeNS != nil && *c.MtimeNS == l.MtimeNS &&
		c.CtimeNS != nil && *c.CtimeNS == l.CtimeNS && c.FileKey != "" && c.FileKey == l.FileKey
}

// Fallover gives the disks whose copy a read through the view falls over to, best first, when a read of the copy on
// the disk read failed (specs.md §21.2; conformance/vectors/view_fallover.json): look is what that copy's descriptor
// says, nil when it says nothing, and failed the disks whose copy a read of this open file failed on. None of a file
// in conflict, whose copies hold several versions. None unless the copy read is, by the catalog, a copy ok, surplus or
// corrupt of the file, not set aside, that the look finds as its row has it: the catalog then knows what was read, and
// its copies in sync hold the same bytes (standIns). The view reads none before its own descriptor says what its row
// holds (Tree.fallover).
func Fallover(disks []Disk, file *File, read string, look *CopyLook, failed []string, p ReadPolicy) ([]string, error) {
	if look == nil || !oneVersion(file) {
		return nil, nil
	}
	aside := asideOf(disks, file)
	at := slices.IndexFunc(file.Copies, func(c Copy) bool { return c.Disk == read })
	if at < 0 || slices.Contains(aside, read) || !asItsRow(&file.Copies[at], look) {
		return nil, nil
	}
	if s := file.Copies[at].State; s != solver.CopyOK && s != solver.CopySurplus && s != solver.CopyCorrupt {
		return nil, nil
	}
	return standIns(disks, file, aside, append(slices.Clone(failed), read), look.Size, p)
}

// OpenFallover gives the disks whose copy the view opens, best first, when the copy a path presents cannot be opened
// for another reason than its absence, as on a disk that fails or one the view's check found lost (specs.md §21.2;
// conformance/vectors/view_fallover.json, at_open): tried are the disks whose copy the open tried. Nothing was read
// yet, so that any copy in sync stands for the one presented (standIns), of the size its row holds; none of a file in
// conflict, and none for a copy set aside.
func OpenFallover(disks []Disk, file *File, presented string, tried []string, p ReadPolicy) ([]string, error) {
	if !oneVersion(file) {
		return nil, nil
	}
	aside := asideOf(disks, file)
	at := slices.IndexFunc(file.Copies, func(c Copy) bool { return c.Disk == presented })
	if at < 0 || slices.Contains(aside, presented) || file.Copies[at].Size == nil {
		return nil, nil
	}
	return standIns(disks, file, aside, append(slices.Clone(tried), presented), *file.Copies[at].Size, p)
}

// standIns gives the disks of the copies that hold the same bytes as a copy of a file that cannot be read, those of
// tried left out, best first: the copies ok or surplus at the file's path, their clock not running and their file's
// rename followed, of that size by their row, on a data disk online, standby, readonly or draining, but those set
// aside. In the order of §7, the original among them, then the original of the rest; with "prefer-spinning", those on
// a disk not in standby first, then by the first class of read.classes the disk carries, then in that order.
func standIns(disks []Disk, file *File, aside, tried []string, size int64, p ReadPolicy) ([]string, error) {
	byID := make(map[string]*Disk, len(disks))
	for i := range disks {
		byID[disks[i].ID] = &disks[i]
	}
	var rest []solver.Candidate
	for i := range file.Copies {
		c := &file.Copies[i]
		d := byID[c.Disk]
		// A disk missing, failed or retired makes its copy eligible for nothing: the choice below leaves it out (§7).
		if slices.Contains(tried, c.Disk) || d == nil || d.Cache || !inSync(c) || slices.Contains(aside, c.Disk) || c.Size == nil || *c.Size != size {
			continue
		}
		rest = append(rest, solver.Candidate{Disk: c.Disk, Position: d.Position, State: c.State, DiskState: d.State, CreationNS: c.CreationNS,
			FirstSeenNS: c.FirstSeenNS})
	}
	var out []string
	for len(rest) > 0 {
		next, err := solver.SelectOriginal(rest, "")
		if err != nil {
			return nil, fmt.Errorf("view: %w", err)
		}
		if next == "" {
			break
		}
		out = append(out, next)
		rest = slices.DeleteFunc(rest, func(c solver.Candidate) bool { return c.Disk == next })
	}
	if p.PreferSpinning {
		slices.SortStableFunc(out, func(a, b string) int {
			da, db := byID[a], byID[b]
			return cmp.Or(boolFirst(da.State != solver.DiskStandby, db.State != solver.DiskStandby),
				cmp.Compare(classOf(da.Tags, p.Classes), classOf(db.Tags, p.Classes)))
		})
	}
	return out, nil
}

// ReadFile is a file of the view open for reading: the copy Open chose, which it keeps until it is closed, or until a
// read of it fails. A read that fails, but at the end of the file, falls over within the same call to the next copy in
// sync that may stand for the copy read (Fallover), which the file then keeps; with none, it fails as it did (specs.md
// §21.2; the maintainer, 2026-12-09). ReadAt may be called from several goroutines; Read, from one at a time.
type ReadFile struct {
	tree *Tree
	// ctx is the open's, which no interrupt cancels: a read that falls over asks the catalog with it.
	ctx  context.Context //nolint:containedctx // a read has none of its own, as io.ReaderAt gives none
	path string

	mu sync.Mutex
	// cur is the copy the file reads now, on disk, and was what its descriptor said last: after the last read that
	// gave bytes, or when it was opened, nil when it said nothing; turn counts the copies it fell over to, and failed
	// are the disks of those a read failed on.
	cur    fsx.File
	disk   string
	was    *CopyLook
	turn   int
	failed []string
	closed bool
	// off is where Read reads next.
	off int64
}

// reading makes the open file of a copy just opened on a disk.
func (t *Tree) reading(ctx context.Context, path string, f fsx.File, disk string) *ReadFile {
	return &ReadFile{tree: t, ctx: context.WithoutCancel(ctx), path: path, cur: f, disk: disk, was: lookAt(f)}
}

// lookAt gives what a descriptor says of its copy, nil when it says nothing.
func lookAt(f fsx.File) *CopyLook {
	st, err := f.Info()
	if err != nil {
		return nil
	}
	l, err := lookOf(&st)
	if err != nil {
		return nil
	}
	return l
}

// Disk gives the disk whose copy the file reads now.
func (f *ReadFile) Disk() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.disk
}

func (f *ReadFile) Info() (string, fsx.Stat, error) {
	f.mu.Lock()
	cur, disk := f.cur, f.disk
	f.mu.Unlock()
	st, err := cur.Info()
	return disk, st, err //nolint:wrapcheck // fsx says what failed
}

// ReadAt reads from the copy the file holds, and from the next one a read that fails falls over to. A read that gave
// bytes takes its descriptor's look again: on a disk lost, which gives none, it is what a fallover asks of the copy
// read, and an edit the bytes given hold shows there (the maintainer's remedy of 2026-12-13 for flaw 86, "look at
// each read"; specs.md §21.2).
func (f *ReadFile) ReadAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	cur, turn := f.cur, f.turn
	f.mu.Unlock()
	n, err := cur.ReadAt(p, off)
	for err != nil && !errors.Is(err, io.EOF) {
		next, nextTurn := f.fallOver(turn, err)
		if next == nil {
			break
		}
		cur, turn = next, nextTurn
		n, err = cur.ReadAt(p, off)
	}
	if n > 0 {
		f.looked(turn, lookAt(cur))
	}
	return n, err //nolint:wrapcheck // fsx says what failed, io.EOF as it is
}

// looked keeps the look a read of the copy at a turn took once it gave bytes, while the file still reads that copy:
// the latest by change time, as reads at once may take theirs in any order, and a look that says nothing changes
// nothing. A change time never goes back, so a look of an edit is never replaced by one taken before it.
func (f *ReadFile) looked(turn int, l *CopyLook) {
	if l == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.turn == turn && (f.was == nil || l.CtimeNS >= f.was.CtimeNS) {
		f.was = l
	}
}

// Read reads on from where the last Read ended.
func (f *ReadFile) Read(p []byte) (int, error) {
	f.mu.Lock()
	off := f.off
	f.mu.Unlock()
	n, err := f.ReadAt(p, off)
	f.mu.Lock()
	f.off = off + int64(n)
	f.mu.Unlock()
	return n, err
}

// Close closes the copy the file holds, once.
func (f *ReadFile) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	cur := f.cur
	f.mu.Unlock()
	return cur.Close() //nolint:wrapcheck // fsx says what failed
}

// fallOver gives the copy a read that failed at a turn goes on from, and its turn: the copy the file holds now when
// another read fell over since, the next copy in sync otherwise, which the file then keeps; nil with none. The copy
// that failed is closed once no call on it is under way.
func (f *ReadFile) fallOver(turn int, cause error) (fsx.File, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.closed:
		return nil, 0
	case f.turn != turn:
		return f.cur, f.turn
	}
	// What the copy's descriptor said after the last read that gave bytes, or at the open, which its row must hold,
	// and what it says now, where it still says something, which must be the same: a copy written since the bytes
	// given, the change taken in by a pass or not, stands for nothing, as one written before them. A disk lost says
	// nothing now, and the last look stands (the maintainer's remedies of 2026-12-13 for flaw 86, "look at each read"
	// and "both looks"; specs.md §21.2).
	look := f.was
	if now := lookAt(f.cur); now != nil {
		if look != nil && *now != *look {
			look = nil
		} else if look == nil {
			look = now
		}
	}
	failed := append(slices.Clone(f.failed), f.disk)
	next, disk, was, err := f.tree.fallover(f.ctx, f.path, f.disk, look, failed)
	switch {
	case err != nil:
		slog.Warn("a read through the view failed, and the catalog cannot say which copy stands for the one read", "path", f.path, "disk", f.disk, "error", err)
		return nil, 0
	case next == nil:
		return nil, 0
	}
	slog.Warn("a read through the view failed, and goes on from another copy in sync", "path", f.path, "disk", f.disk, "to", disk, "error", cause)
	old := f.cur
	f.cur, f.disk, f.was, f.failed = next, disk, was, failed
	f.turn++
	// Its close waits for the calls under way on it, which a disk in trouble may hold for long: apart.
	go func() { _ = old.Close() }()
	return f.cur, f.turn
}

// fallover opens the first copy a read that failed on a disk's copy falls over to (Fallover) whose own descriptor says
// what its row holds: a copy in sync by the catalog that changed since is no longer one. It reads the file's rows
// again; none when the path presents what no row holds, as what the view's own operations made or wrote, an ignored
// file or a folder.
func (t *Tree) fallover(ctx context.Context, path, read string, look *CopyLook, failed []string) (fsx.File, string, *CopyLook, error) {
	disks, err := t.disks(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	ops, err := t.ops(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	s := Resolve(ops, path)
	if s.Kind != FromCatalog {
		return nil, "", nil, nil
	}
	rows, err := catalog.ViewRowsOf(ctx, t.db, s.Paths)
	if err != nil {
		return nil, "", nil, fmt.Errorf("catalog: %w", err)
	}
	for _, p := range s.Paths {
		file := explained(fileOf(rows[p].File), &s, path, p)
		if file == nil {
			continue
		}
		order, err := Fallover(disks, file, read, look, failed, t.read)
		if err != nil {
			return nil, "", nil, err
		}
		for _, disk := range order {
			at := slices.IndexFunc(file.Copies, func(c Copy) bool { return c.Disk == disk })
			for _, name := range namesOf(&s, path) {
				f, err := t.openOn(disk, name)
				if err != nil {
					continue
				}
				if was := lookAt(f); was != nil && asItsRow(&file.Copies[at], was) {
					return f, disk, was, nil
				}
				_ = f.Close()
			}
		}
		return nil, "", nil, nil
	}
	return nil, "", nil, nil
}

// holdsNode says whether a file's copy on a node's disk is that node's: its row holds the node's file key.
func holdsNode(file *File, n *Node) bool {
	at := slices.IndexFunc(file.Copies, func(c Copy) bool { return c.Disk == n.Disk })
	return at >= 0 && n.FileKey != "" && file.Copies[at].FileKey == n.FileKey
}

// namesOf gives the names a copy of the file at a path may sit at on its disk: the path, then, below a folder the view
// renamed that no pass has taken in, the old ones, where a disk that missed the rename holds it (specs.md §21.2).
func namesOf(s *Source, path string) []string {
	return append([]string{path}, slices.DeleteFunc(slices.Clone(s.Paths), func(o string) bool { return o == path })...)
}

// openFallover reads a file's rows again, and gives OpenFallover of them with the names its copies may sit at: none
// when the path presents another thing now than the node's file, or what no row holds. A path that presents another
// disk's copy of the node's file now, the node's disk found lost meanwhile while the kernel still holds the node for a
// second (EntryTimeout), gives that copy first: it is in sync, and opened rather than an error while a copy is sound
// (specs.md §21.2; the maintainer's remedy of 2026-12-11, "the copy the path presents now is opened"). Before, such an
// open answered EIO, where with the disk in standby it fell over.
func (t *Tree) openFallover(ctx context.Context, path string, n *Node, tried []string) ([]string, []string, error) {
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
		at := rows[p]
		file := explained(fileOf(at.File), &s, path, p)
		got, err := Present(disks, file, entriesOf(at.Entries), t.self)
		switch {
		case err != nil:
			return nil, nil, err
		case got == nil:
			continue
		case got.Kind != NodeFile || got.Ignored || file == nil || got.Disk != n.Disk && !holdsNode(file, n):
			return nil, nil, nil
		}
		order, err := OpenFallover(disks, file, n.Disk, tried, t.read)
		if at := slices.Index(order, got.Disk); at > 0 {
			order = append([]string{got.Disk}, slices.Delete(order, at, at+1)...)
		}
		return order, namesOf(&s, path), err
	}
	return nil, nil, nil
}
