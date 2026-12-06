package watch

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/solver"
)

// maxXattrBytes bounds the set of attributes a look keeps for a name, names and values together: a larger one, as
// macOS's resource forks through Samba can make, stays the disk's to give.
const maxXattrBytes = 64 << 10

// coarsestPrecisionNS is the coarsest time precision a disk of the pool holds a change time to, a second: a look
// reads a name again unless its read began past its change time by the racy margin and that, whatever its disk's
// precision, so that the view, which asks the disk's own, never finds a read it cannot vouch for left as it is.
const coarsestPrecisionNS = 1_000_000_000

// xattrReader reads, in a look that records what it found, with view.xattrs_from_catalog, the extended attributes of
// the user. namespace of each file and each folder the look found that the catalog holds no read of as it is now: none,
// one of another inode or change time, or one that began too close to its change time to vouch for it (specs.md
// §21.2). Settled is the id of view_ops the look began at, taken before anything was read.
type xattrReader struct {
	known   map[string]catalog.XattrKnown
	settled int64
	now     int64
	read    []catalog.XattrRead
	seen    map[string]bool
}

// newXattrReader gives the reader of a look, nil when the look writes nothing or view.xattrs_from_catalog is off.
// names are those of a look limited to the names the watcher gave, nil for a walk of the whole disk.
func newXattrReader(ctx context.Context, db *sql.DB, c *config.Config, d *config.Disk, look *Look, now int64) (*xattrReader, error) {
	if on, _ := c.Effective()["view.xattrs_from_catalog"].(bool); !on || !look.Write {
		return nil, nil
	}
	settled, err := catalog.ViewSettled(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	var names, above []string
	if look.Names != nil {
		names = []string{}
		for _, n := range look.Names {
			names = append(names, n.Path)
			// The folders on its way, which a look at a name finds too.
			for at := strings.LastIndexByte(n.Path, '/'); at > 0; at = strings.LastIndexByte(n.Path[:at], '/') {
				above = append(above, n.Path[:at])
			}
		}
	}
	known, err := catalog.XattrReadsOf(ctx, db, d.ID, names)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	slices.Sort(above)
	more, err := catalog.XattrReadsAt(ctx, db, d.ID, slices.Compact(above))
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	maps.Copy(known, more)
	return &xattrReader{known: known, settled: settled, now: now, seen: map[string]bool{}}, nil
}

// look gives what the reader read, for the walk's rows.
func (x *xattrReader) look() *catalog.XattrLook {
	if x == nil {
		return nil
	}
	return &catalog.XattrLook{Settled: x.settled, Read: x.read, Seen: x.seen}
}

// xattrTarget is a name a look found, with the inode and the change time it found there.
type xattrTarget struct {
	path, key string
	ctime     int64
}

// readAll reads what it must of what a walk found below root, in byte order of the paths, holding one folder open at
// a time. A name gone or replaced since the walk found it, or one it cannot reach, is not read: the next look reads it.
// A read the disk answers otherwise interrupts the look, as a walk's would (specs.md §15.10).
func (x *xattrReader) readAll(ctx context.Context, root fsx.Dir, w *Walked) error {
	if x == nil {
		return nil
	}
	var targets []xattrTarget
	for i := range w.Files {
		f := &w.Files[i]
		targets = append(targets, xattrTarget{path: f.Path, key: f.FileKey, ctime: f.CtimeNS})
	}
	for i := range w.Entries {
		if e := &w.Entries[i]; e.Kind == solver.EntryDir && e.FileKey != nil {
			targets = append(targets, xattrTarget{path: e.Path, key: *e.FileKey, ctime: e.CtimeNS})
		}
	}
	slices.SortFunc(targets, func(a, b xattrTarget) int { return strings.Compare(a.path, b.path) })
	folders := &folderHandles{root: root}
	defer folders.close()
	for i := range targets {
		t := &targets[i]
		x.seen[t.path] = true
		if k, ok := x.known[t.path]; ok && k.FileKey == t.key && k.CtimeNS == t.ctime &&
			integrity.TimesVouch(&k.ReadNS, k.CtimeNS, coarsestPrecisionNS) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("look: %w", err)
		}
		if err := x.readOne(folders, t); err != nil {
			return err
		}
	}
	return nil
}

// readOne reads the attributes of one name, and keeps them when its inode and its change time are those the walk found
// both before and after the read: no change came in between, but one in the same tick of the disk's clock, which the
// time the read began at says.
func (x *xattrReader) readOne(folders *folderHandles, t *xattrTarget) error {
	parent, name := "", t.path
	if at := strings.LastIndexByte(t.path, '/'); at >= 0 {
		parent, name = t.path[:at], t.path[at+1:]
	}
	dir, err := folders.open(parent)
	switch {
	case err == nil:
	case fsx.IsAbsent(err), unreachable(err):
		return nil
	default:
		return fmt.Errorf("%w: %q: %w", ErrInterrupted, parent, err)
	}
	attrs, err := dir.Xattrs(name, fsx.UserNamespace)
	switch {
	case err == nil:
	case fsx.IsAbsent(err), unreachable(err):
		return nil
	default:
		return fmt.Errorf("%w: %q: %w", ErrInterrupted, t.path, err)
	}
	maps.DeleteFunc(attrs, func(name string, _ []byte) bool { return !solver.KeptXattr(name) })
	size := 0
	for n, v := range attrs {
		size += len(n) + len(v)
	}
	if size > maxXattrBytes {
		return nil
	}
	st, err := dir.Stat(name)
	switch {
	case err == nil:
	case fsx.IsAbsent(err), unreachable(err):
		return nil
	default:
		return fmt.Errorf("%w: %q: %w", ErrInterrupted, t.path, err)
	}
	ctime, err := solver.TimeNS(st.Ctime.Sec, st.Ctime.Nsec)
	if err != nil || strconv.FormatUint(st.Ino, 10) != t.key || ctime != t.ctime {
		return nil //nolint:nilerr // changed since the walk, or a time no row holds: the next look reads it
	}
	x.read = append(x.read, catalog.XattrRead{Path: t.path, FileKey: t.key, CtimeNS: t.ctime, ReadNS: x.now, Attrs: attrs})
	return nil
}

// folderHandles opens the folders of a look's reads from its root, one component at a time, and holds the last one
// open, as the reads come in byte order of their paths, a folder's names together.
type folderHandles struct {
	root fsx.Dir
	path string
	dir  fsx.Dir
}

func (h *folderHandles) open(path string) (fsx.Dir, error) {
	if path == "" {
		return h.root, nil
	}
	if h.dir != nil && h.path == path {
		return h.dir, nil
	}
	h.close()
	dir := h.root
	for part := range strings.SplitSeq(path, "/") {
		below, err := dir.OpenDir(part)
		if dir != h.root {
			// A folder only read, whose close failing changes nothing that was read from it.
			_ = dir.Close()
		}
		if err != nil {
			return nil, err //nolint:wrapcheck // the caller says which name
		}
		dir = below
	}
	h.path, h.dir = path, dir
	return dir, nil
}

func (h *folderHandles) close() {
	if h.dir != nil {
		_ = h.dir.Close()
		h.dir = nil
	}
}
