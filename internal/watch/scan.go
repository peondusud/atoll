package watch

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/rules"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/value"
)

// Options says what a scan does (specs.md §25).
type Options struct {
	Disk string // the one disk to walk; every disk when empty
	Full bool   // also read every copy
}

// Report is what a scan says about one disk. Reason and Message are in the Verdict.
type Report struct {
	ID          string
	Verdict     disks.Verdict
	Walked      bool
	Files       int
	Bytes       int64
	Folders     int
	Symlinks    int
	Ignored     int
	New         int
	Known       int
	Hashed      int
	Changed     []string
	Moved       []MovedCopy
	Absent      []string
	PathTaken   []string
	Unreadable  []string
	OtherMounts []string
	// Refused holds the names of Unreadable that refused the account that asked, EACCES, in the walk's order: what
	// lasts until someone gives the right, where a name that went during the walk is there again at the next
	// (specs.md §15.10). An alert says so (§23); the output of a scan lists them with the others. The files that could
	// not be opened for their hash, for a reason that says nothing of their disk, come after them.
	Refused []string
	// TooLong holds the names the walk neither recorded nor went below, as their path through the disk's mount is past
	// the limit of its mergerfs branch while their folder's is not (specs.md §15.8). Nothing is concluded of them or of
	// what is below them, and while there is one, a copy the walk found nowhere is uncertain, never gone: it may be there.
	TooLong []string
	// NoRow holds the names of the files the walk found and left with no row, as another copy's says that name is its
	// own, though it went from there, or as a folder above was found renamed and its move is not decided yet: each gets
	// a row of its own by a look once that is (specs.md §15.12, The next pass, at once).
	NoRow  []string
	NewAt  []string
	Beside []int64
	// Seen holds the verdict about each copy that is not as its row says, by file id, and FolderMoves
	// the folders renamed: what a pass decides on (specs.md §15.12).
	Seen        []CopySeen
	FolderMoves []FolderMove
	// PutOff holds the folders found renamed from a name that waits, an operation planned at or above it, whose move
	// waits with it (waited-move), from that name to the one the walk found them at, in byte order: a folder's rename
	// of the view between those names waits for them (conformance/models/README.md, flaw 54, the maintainer's remedy of
	// 2026-12-07, "put-off-waits"). Their clocks are left as they are: the walk that finds the move counts the debounce.
	PutOff []FolderMove
	// UnfoundFolders holds the folders found at neither name whose rows stay for the copies below them. What their
	// rows say of a name is on its way out.
	UnfoundFolders []string
	// NewFolders holds the folders where the walk found copies new to the catalog, each once, in the walk's order, ""
	// for the top of the root: the daemon tells the media servers of them (specs.md §21.5).
	NewFolders []string
	newFolders map[string]bool
	// Looked holds, for a look limited to names, the names it read in the end, in byte order: those it was given, and
	// those it took in for the inodes it found (specs.md §15.13). Whole says that it concluded nothing of a copy it no
	// longer found, which a walk of the whole disk must look for.
	Looked []string
	Whole  bool
	// unread holds the files whose copy the look found changed, moved or gone: a full scan reads none of these.
	unread map[int64]bool
}

// notAsTheirRows gives the files whose copy a look found other than its row says, by their id: by its name, the copy of
// another file there, as one a user moved onto it, would be left unread too, and the files that wait for a read of it
// would wait on (specs.md §15.12, Rivals; the random test of the passes, seed 204625).
func notAsTheirRows(seen []CopySeen) map[int64]bool {
	out := map[int64]bool{}
	for i := range seen {
		if v := seen[i].Verdict; v != solver.VerdictThere && v != solver.VerdictUnknown {
			out[seen[i].FileID] = true
		}
	}
	return out
}

// MovedCopy is a copy found at a new name.
type MovedCopy struct {
	Path string
	To   string
}

// Outcome is what a scan says.
type Outcome struct {
	Disks     []Report
	Conflicts []string
}

// Partial says that a disk asked for was skipped or failed.
func (o *Outcome) Partial() bool {
	for i := range o.Disks {
		if !o.Disks[i].Walked || o.Disks[i].Verdict.State == disks.Missing {
			return true
		}
	}
	return false
}

// Scan records what the disks hold, writes nothing to them, moves nothing and starts no job
// (specs.md §15.10).
func Scan(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, opts Options) (*Outcome, error) {
	now := m.Now()
	seen, err := markersSeen(ctx, db)
	if err != nil {
		return nil, err
	}
	verdicts, err := CheckDisks(ctx, db, c, m, now)
	if err != nil {
		return nil, err
	}
	// What an operation left planned names, only its reprise can tell of, which a scan does not run: it gets no row, as
	// in a pass, and a copy there is not absent (specs.md §15.10, §17.2).
	planned, err := catalog.PlannedOps(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	// The ids the catalog had given before this scan gave any: a link past its files is no link of this scan's
	// (specs.md §9).
	began, err := catalog.IDsGiven(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	out := &Outcome{Disks: []Report{}}
	for i := range c.Disks {
		d := &c.Disks[i]
		// A failed disk is never read again, so it is not walked and has no report (specs.md §18).
		if opts.Disk != "" && d.ID != opts.Disk || d.State == config.DiskFailed {
			continue
		}
		// Confirmed as a pass's look is, and every time, as a scan records what it found (specs.md §10, §15.10).
		look := &Look{Write: true, Confirm: confirmPastCache(m, c.PoolID, seen), ConfirmEach: true, Planned: catalog.PlannedNamesOn(planned, d.ID), Began: &began}
		report, err := LookAtDisk(ctx, db, c, m, d, verdicts[i], now, look)
		if err != nil {
			return nil, err
		}
		if opts.Full {
			report.unread = notAsTheirRows(report.Seen)
		}
		// What the look found of each copy is for a pass to decide on, and a scan reports none of it: held through
		// the plan, it is one more entry for each copy of a disk renamed whole (specs.md §26).
		report.Seen = nil
		out.Disks = append(out.Disks, *report)
	}
	leaves := LeavesOf(c, verdicts)
	if err := Settle(ctx, db, c, now, leaves); err != nil {
		return nil, err
	}
	if opts.Full {
		if err := hashCopies(ctx, db, c, m, out, now); err != nil {
			return nil, err
		}
		if err := Settle(ctx, db, c, now, leaves); err != nil {
			return nil, err
		}
	}
	for i := range out.Disks {
		sortPaths(&out.Disks[i])
	}
	if out.Conflicts, err = catalog.ConflictPaths(ctx, db); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return out, nil
}

// CheckOnly runs a mount check on every disk of the configuration, its marker's question included, and records
// nothing: what a command that writes nothing finds (specs.md §10). A disk the catalog holds missing is confirmed
// at once, as CheckDisks confirms it.
func CheckOnly(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine) ([]disks.Verdict, error) {
	verdicts, _, err := checkAll(ctx, db, c, m)
	return verdicts, err
}

// ConfirmOnly is CheckOnly with the confirmation of every disk at once, whatever the catalog holds of it, but a failed
// one, which nothing reads: what atoll disk remove counts from, remove-confirms, the maintainer's remedy of flaw 70
// (2026-12-09; specs.md §18, §25; conformance/models/README.md). A mount answers the mount check from the cache while
// its device fails every read, so that check alone counts the copies of a disk that reads nothing, with no pass since
// to find it missing. It records nothing.
func ConfirmOnly(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine) ([]disks.Verdict, error) {
	seen, err := markersSeen(ctx, db)
	if err != nil {
		return nil, err
	}
	every := make(disks.Held, len(c.Disks))
	for i := range c.Disks {
		every[c.Disks[i].ID] = true
	}
	verdicts, err := disks.CheckAllKnown(ctx, m, c.Disks, c.PoolID, seen, every)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return verdicts, nil
}

// ConfirmDisks is ConfirmOnly, and records what it found as CheckDisks does: a disk whose confirmation fails is
// missing, its row keeping when it was last seen.
func ConfirmDisks(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, now int64) ([]disks.Verdict, error) {
	verdicts, err := ConfirmOnly(ctx, db, c, m)
	if err != nil {
		return nil, err
	}
	if err := catalog.SyncDisks(ctx, db, diskRows(c, verdicts, m, now)); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return verdicts, nil
}

// checkAll runs the mount check of every disk as one that knows the catalog does: with the question of the marker,
// and, of a disk the catalog holds missing, the confirmation at once, so that a mount that answers from the cache
// while its device fails every read is not taken for the disk back (specs.md §10; the maintainer, 2026-12-09). It
// gives the markers seen with the verdicts.
func checkAll(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine) ([]disks.Verdict, disks.Seen, error) {
	seen, err := markersSeen(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	held, err := catalog.HeldMissing(ctx, db)
	if err != nil {
		return nil, nil, fmt.Errorf("catalog: %w", err)
	}
	verdicts, err := disks.CheckAllKnown(ctx, m, c.Disks, c.PoolID, seen, held)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	return verdicts, seen, nil
}

// CheckDisks runs a mount check on every disk of the configuration, and records what it found. A disk the catalog
// holds missing stays so, its row keeping when it was last seen, until its confirmation passes (specs.md §10, §18).
func CheckDisks(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, now int64) ([]disks.Verdict, error) {
	verdicts, _, err := checkAll(ctx, db, c, m)
	if err != nil {
		return nil, err
	}
	if err := catalog.SyncDisks(ctx, db, diskRows(c, verdicts, m, now)); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return verdicts, nil
}

// CheckUnrecorded is CheckDisks for a run that records nothing: the verdicts, and every disk's row as that check would
// have left it, which a session reads its disks from. Nothing is written, not even when a disk was last seen: atoll
// scrub --dry-run takes no lock (specs.md §25).
func CheckUnrecorded(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, now int64) ([]disks.Verdict, []catalog.Disk, error) {
	verdicts, _, err := checkAll(ctx, db, c, m)
	if err != nil {
		return nil, nil, err
	}
	rows, err := catalog.DisksIfSynced(ctx, db, diskRows(c, verdicts, m, now))
	if err != nil {
		return nil, nil, fmt.Errorf("catalog: %w", err)
	}
	return verdicts, rows, nil
}

func sortPaths(r *Report) {
	for _, list := range [][]string{r.Changed, r.Absent, r.PathTaken, r.Unreadable, r.OtherMounts, r.TooLong} {
		slices.Sort(list)
	}
	slices.SortFunc(r.Moved, func(a, b MovedCopy) int { return cmp.Compare(a.Path, b.Path) })
}

// diskRows says what to record of each disk. One that passed its check and cannot say how full it is
// counts as failed, in the verdict too, and keeps what the last check measured (specs.md §15.10). A disk the
// configuration marks failed is failed, whatever its check says, and nothing is measured on it; one it marks
// draining is draining, unless its check finds it missing (specs.md §9, §18).
func diskRows(c *config.Config, verdicts []disks.Verdict, m disks.Machine, now int64) []catalog.Disk {
	rows := make([]catalog.Disk, 0, len(c.Disks))
	for i := range c.Disks {
		d := &c.Disks[i]
		row := catalog.Disk{
			ID: d.ID, UUID: d.UUID, FS: string(d.FS), Mount: d.Mount, Root: d.Root, Workdir: d.Workdir, Role: d.Role,
			Position: i, Domain: d.Domain, Tags: d.Tags, State: string(verdicts[i].State),
		}
		if d.State == config.DiskFailed {
			row.State = config.DiskFailed
			rows = append(rows, row)
			continue
		}
		if verdicts[i].State != disks.Missing {
			capacity, free, err := m.Space(d.Mount)
			if err != nil {
				verdicts[i] = disks.Verdict{State: disks.Missing, Reason: disks.IOError, Message: err.Error()}
				row.State = string(disks.Missing)
			} else {
				row.Seen, row.Capacity, row.Free, row.LastSeenNS = true, capacity, free, now
				row.TimePrecisionNS = verdicts[i].TimePrecisionNS
			}
		}
		// Draining while it can be read and written: one mounted read-only is readonly, and its evacuation waits.
		if d.State == config.DiskDraining && row.State == string(disks.Online) {
			row.State = config.DiskDraining
		}
		rows = append(rows, row)
	}
	return rows
}

// ViewRename is a rename of a file Atoll's own view made on a disk: from its old name to its new one, the inode it
// renamed, and the id of the operation, in whose order the view made them.
type ViewRename struct {
	ID                int64
	From, To, FileKey string
}

// ViewTrash is a copy Atoll's own view sent to the trash of a disk: the name it was at, its inode, and the id of the
// operation that sent it, a deletion's, or a replacement's, which found it at its new name. Planned says that this
// operation is left planned or under way: whether that copy goes, or comes back, only it can say.
type ViewTrash struct {
	ID            int64
	Path, FileKey string
	Planned       bool
}

// Look says what a look at a disk may do besides reading it. Write says that it records what it found.
// Own and Confirm are a pass's: a scan has neither (specs.md §15.12).
type Look struct {
	Write bool
	// Planned holds the paths of operations left planned on this disk, which the reprise could not reach.
	Planned []string
	// ViewPlanned holds those of them the view's operations left planned or under way: a copy found moved to one says
	// nothing yet of where it went, which only that operation can say (specs.md §15.12).
	ViewPlanned []string
	Since       func(context.Context) ([]string, error)
	// ViewRenamed holds the renames of files the view made on this disk, done, which no pass has taken in, its
	// replacements' among them, in the order of their ids: a copy gone from the old name of one went where it took the
	// inode it renamed, whatever inode its row holds (specs.md §15.12, §21.2).
	ViewRenamed []ViewRename
	// ViewTrashed holds the copies of this disk the view sent to the trash by operations no pass has taken in: such a copy
	// followed no rename the view made later (specs.md §15.12, §21.2).
	ViewTrashed []ViewTrash
	// ViewLeft holds the places on this disk of versions the view replaced, on another disk, that the pass could not send
	// to the trash yet, or that a dry run leaves: the look takes each for gone (specs.md §21.2).
	ViewLeft []string
	// ViewSaved holds the copies saves through the view put on this disk, over something else than a copy in sync of their
	// file, and that the view moved or sent to the trash since: a look that writes gives each its row before it compares
	// anything (specs.md §21.2).
	ViewSaved []catalog.SavedCopy
	// Own gives what the disk's own trash and tmp hold of those inodes.
	Own func(d *config.Disk, inodes map[string]bool) (map[string][]solver.FileLook, error)
	// Confirm is asked before anything is concluded from an absence, or with ConfirmEach before anything a walk found is
	// written, as a scan does. It says false for a disk that fails.
	Confirm     func(ctx context.Context, d *config.Disk) (bool, error)
	ConfirmEach bool
	// Names limits the look to the names the watcher gave, and to what they hold (specs.md §15.13); nil walks the whole
	// disk.
	Names []Named
	// Began is the highest ids the catalog had given as the run began, which a look that writes compares the names of
	// the disk's links/ with, before it records anything (specs.md §9); nil reads them as the look begins.
	Began *catalog.Given
}

// Compare walks each disk not failed and compares it with the catalog, as a scan would, and writes nothing, to the
// catalog or to a disk: atoll catalog verify (specs.md §9, §25). Each disk is confirmed past the cache before what its
// walk found is compared, as a scan's is.
func Compare(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine) (*Outcome, error) {
	now := m.Now()
	verdicts, seen, err := checkAll(ctx, db, c, m)
	if err != nil {
		return nil, err
	}
	out := &Outcome{Disks: []Report{}}
	for i := range c.Disks {
		d := &c.Disks[i]
		if d.State == config.DiskFailed {
			continue
		}
		report, err := compareOne(ctx, db, c, m, d, verdicts[i], now, seen)
		if err != nil {
			return nil, err
		}
		out.Disks = append(out.Disks, *report)
	}
	return out, nil
}

// CompareDisk walks one disk, given its mount check's verdict, and compares it with the catalog as Compare does,
// confirmed past the cache, writing nothing: the look of atoll disk remove at the disk it takes out (specs.md §18,
// §25).
func CompareDisk(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, d *config.Disk, verdict disks.Verdict) (*Report, error) {
	seen, err := markersSeen(ctx, db)
	if err != nil {
		return nil, err
	}
	return compareOne(ctx, db, c, m, d, verdict, m.Now(), seen)
}

func compareOne(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, d *config.Disk, verdict disks.Verdict, now int64, seen disks.Seen) (*Report, error) {
	report, err := LookAtDisk(ctx, db, c, m, d, verdict, now, &Look{Confirm: confirmPastCache(m, c.PoolID, seen), ConfirmEach: true})
	if err != nil {
		return nil, err
	}
	report.Seen = nil
	sortPaths(report)
	return report, nil
}

// confirmPastCache confirms a disk as a session does before it writes: a mount check, then a read of its head past
// the page cache, whose identifier must be the disk's (specs.md §10).
func confirmPastCache(m disks.Machine, poolID string, seen disks.Seen) func(context.Context, *config.Disk) (bool, error) {
	return func(_ context.Context, d *config.Disk) (bool, error) {
		return disks.ConfirmKnown(m, d, poolID, seen.Of(d)).State != disks.Missing, nil
	}
}

// markersSeen reads which disks' own marker the catalog records seen, which a mount check asks (specs.md §9, §10).
func markersSeen(ctx context.Context, db *sql.DB) (disks.Seen, error) {
	seen, err := catalog.MarkersSeen(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return disks.Seen(seen), nil
}

// LookAtDisk walks one disk and writes what it found, whole or not at all.
func LookAtDisk(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, d *config.Disk, verdict disks.Verdict, now int64, look *Look) (*Report, error) {
	r := &Report{ID: d.ID, Verdict: verdict, Changed: []string{}, Moved: []MovedCopy{}, Absent: []string{}, PathTaken: []string{}, Unreadable: []string{}, OtherMounts: []string{}}
	if verdict.State == disks.Missing {
		return r, nil
	}
	var found *catalog.Walk
	// A catalog older than what the disk holds records nothing of it: its next ids would be ones the disk already names
	// (specs.md §9). A disk whose names cannot be read is one that could not be read through; a catalog that cannot be
	// read is the run's failure below, as the catalog older is, never the disk's.
	var err error
	if look.Write {
		if err = CatalogOlder(ctx, db, m, d, look.Began); errors.Is(err, ErrNamesUnread) {
			err = fmt.Errorf("%w: %w", ErrInterrupted, err)
		}
	}
	// The look's time, before anything of the disk is looked at: what its copies hold now was stamped no later, and a
	// change made after it is stamped at it or later (specs.md §9, §15.4).
	stamp := fsx.StampTime()
	if err == nil && look.Write {
		if err := catalog.RecordSaved(ctx, db, d.ID, look.ViewSaved); err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
	}
	if err == nil {
		found, err = lookAt(ctx, db, c, m, d, r, now, look)
	}
	switch {
	case errors.Is(err, ErrInterrupted):
		r.Verdict = disks.Verdict{State: disks.Missing, Reason: disks.IOError, Message: err.Error()}
		if look.Write {
			if err := catalog.SetDiskState(ctx, db, d.ID, string(disks.Missing)); err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
		}
		return r, nil
	case err != nil:
		return nil, fmt.Errorf("%w", err)
	}
	if look.Confirm != nil && (look.ConfirmEach || needsConfirming(r)) {
		ok, err := look.Confirm(ctx, d)
		if err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		if !ok {
			if look.Write {
				if err := catalog.SetDiskState(ctx, db, d.ID, string(disks.Missing)); err != nil {
					return nil, fmt.Errorf("catalog: %w", err)
				}
			}
			return &Report{ID: d.ID, Verdict: disks.Verdict{State: disks.Missing, Reason: disks.IOError, Message: "the disk failed its confirmation"},
				Changed: []string{}, Moved: []MovedCopy{}, Absent: []string{}, PathTaken: []string{}, Unreadable: []string{}, OtherMounts: []string{}}, nil
		}
	}
	if look.Write {
		found.StampNS = stamp
		written, err := catalog.WriteWalk(ctx, db, d.ID, now, found)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		// A copy at a name the view renamed its file away from, which no pass took in yet, is another file: it waits with
		// no row, and the next pass, at once, records it once the rename is taken in (flaw 150).
		r.NoRow, r.NewAt = append(r.NoRow, written.NoRow...), append(r.NewAt, written.Behind...)
		r.New -= len(written.NoRow)
		// The file made again at the path of one whose deletion waits is a change of that file, which the pass decides
		// once due, as it does an atomic save's: what it looks at is a copy replaced by a regular file, at the change
		// time the walk found (made-again-replaces; specs.md §15.10).
		for _, a := range written.Again {
			r.Seen = append(r.Seen, CopySeen{FileID: a.FileID, Verdict: solver.VerdictReplaced, CtimeNS: a.CtimeNS, Nlink: a.Nlink, Regular: true})
		}
		r.Beside = written.Beside
	}
	r.Walked = true
	return r, nil
}

// lookAt walks a disk, or looks at the names the watcher gave, and compares what it finds with the catalog.
func lookAt(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, d *config.Disk, r *Report, now int64, look *Look) (*catalog.Walk, error) {
	var found *catalog.Walk
	// What the view gives of the attributes from the catalog is read now, with the walk (§21.2).
	reads, err := newXattrReader(ctx, db, c, d, look, now)
	if err != nil {
		return nil, err
	}
	if look.Names != nil {
		found, err = lookNamed(ctx, db, c, m, d, r, look, now, reads)
	} else {
		var walked *Walked
		// Room for the copies the disk is known to hold, which is what a walk finds when nothing changed.
		var known int64
		if known, err = catalog.CopyCount(ctx, db, d.ID); err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if walked, err = walkRoot(ctx, m, d, LimitsOf(c, d), reads, int(known)); err == nil {
			found, err = compareWalk(ctx, db, c, d, walked, r, look, now, nil)
		}
	}
	if found != nil {
		found.Xattrs = reads.look()
	}
	return found, err
}

func needsConfirming(r *Report) bool {
	return slices.ContainsFunc(r.Seen, func(s CopySeen) bool {
		return s.Verdict == solver.VerdictMoved || s.Verdict == solver.VerdictGone || s.Verdict == solver.VerdictUncertain || s.Verdict == solver.VerdictOwn
	})
}

func walkRoot(ctx context.Context, m disks.Machine, d *config.Disk, limits Limits, reads *xattrReader, files int) (*Walked, error) {
	root, err := m.OpenRoot(d.Mount, d.Root)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInterrupted, err)
	}
	opened, err := root.Info()
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("%w: %w", ErrInterrupted, err)
	}
	walked, err := walkWithRoom(ctx, root, limits, files)
	if err == nil {
		err = reads.readAll(ctx, root, walked)
	}
	// A folder only read, whose close failing changes nothing that was read from it.
	_ = root.Close()
	if err != nil {
		return walked, err
	}
	if err := walkedTheDisk(m, d, &opened); err != nil {
		return nil, err
	}
	if err := withoutOwnLinks(m, d, walked); err != nil {
		return nil, err
	}
	return walked, nil
}

// walkedTheDisk says whether the folder a walk read is the root of the disk mounted at its mount point, once it is
// read (specs.md §10). A walk opens its root by its path, some time after the check that found the disk: a disk
// unmounted in between leaves its mount point, and whatever folder sits at the root's path there was read in its
// place, every file of the disk absent from it. A disk mounted again before those absences are confirmed would then
// pass its confirmation, for a walk of another folder. So the mount check must hold now, and the mount point, and
// the root's path, must still lead to the mount and the folder the walk held open. Anything else is an interrupted
// walk, which says nothing of the disk (invariant 4).
func walkedTheDisk(m disks.Machine, d *config.Disk, opened *fsx.Stat) error {
	if v := disks.Check(m, d); v.State == disks.Missing {
		return fmt.Errorf("%w: after the walk, %s: %s", ErrInterrupted, v.Reason, v.Message)
	}
	top, err := fsx.StatPath(d.Mount)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInterrupted, err)
	}
	now, err := fsx.StatPath(path.Join(d.Mount, d.Root))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInterrupted, err)
	}
	if top.MountID != opened.MountID || now.MountID != opened.MountID || now.Dev != opened.Dev || now.Ino != opened.Ino {
		return fmt.Errorf("%w: the folder that was walked is not the root of what is mounted at %q now", ErrInterrupted, d.Mount)
	}
	return nil
}

// withoutOwnLinks takes the link guard's links out of the count of names of each file a walk found: they are Atoll's,
// in <workdir>/links/, and no count of a file's names includes them (specs.md §17). Only a file with two names or more
// can have one, so a walk that found none spares the folder.
func withoutOwnLinks(m disks.Machine, d *config.Disk, w *Walked) error {
	if !slices.ContainsFunc(w.Files, func(f FoundFile) bool { return f.Nlink >= 2 }) {
		return nil
	}
	dir, err := m.OpenRoot(d.Mount, path.Join(d.Workdir, layout.LinksFolder))
	switch {
	case fsx.IsAbsent(err):
		return nil
	case err != nil:
		return fmt.Errorf("%w: %w", ErrInterrupted, err)
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Names()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInterrupted, err)
	}
	own := make(map[string]int64, len(names))
	for _, name := range names {
		st, err := dir.Stat(name)
		switch {
		case fsx.IsAbsent(err):
			continue
		case err != nil:
			return fmt.Errorf("%w: %w", ErrInterrupted, err)
		case st.Kind == fsx.KindFile:
			own[strconv.FormatUint(st.Ino, 10)]++
		}
	}
	for i := range w.Files {
		if f := &w.Files[i]; own[f.FileKey] > 0 {
			f.Nlink -= min(own[f.FileKey], f.Nlink-1)
		}
	}
	return nil
}

// compareWalk says what a walk means against what the catalog knows, and fills the report. Both
// sides are in the byte order of paths, so it is a merge. Only what is not where its row says is looked
// up, and only what no row claims is indexed for that.
// A look limited to names compares the rows at or below what it read alone, and concludes of a copy it no longer finds
// only what NamedVerdict says (specs.md §15.13); named is nil for a walk of the whole disk.
func compareWalk(ctx context.Context, db *sql.DB, c *config.Config, d *config.Disk, w *Walked, r *Report, look *Look, now int64, named *namedLook) (*catalog.Walk, error) {
	r.Unreadable, r.Refused = w.Unreadable, w.Refused
	r.OtherMounts, r.TooLong = w.OtherMounts, w.TooLong
	if look.Since != nil {
		since, err := look.Since(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		look.Planned, look.ViewPlanned = slices.Concat(look.Planned, since), slices.Concat(look.ViewPlanned, since)
	}
	if len(look.ViewLeft) > 0 {
		left := pathSet(look.ViewLeft)
		w.Files = slices.DeleteFunc(w.Files, func(f FoundFile) bool { return left[f.Path] })
	}
	slices.SortFunc(w.Files, func(a, b FoundFile) int { return cmp.Compare(a.Path, b.Path) })
	found := func(f *FoundFile) {
		r.Files++
		r.Bytes += f.Size
	}
	cmpr := compared{notReached: pathSet(w.Unreadable, w.OtherMounts, w.TooLong, look.Planned), planned: pathSet(look.Planned), viewPlanned: pathSet(look.ViewPlanned), viewRenamed: renamedFrom(look.ViewRenamed), viewTrashed: look.ViewTrashed,
		r: r, found: found,
		quiet: look.Own != nil, named: named, tooLong: len(w.TooLong) > 0}
	next := 0
	each := func(fn func(*catalog.KnownCopy)) error { return catalog.EachKnownCopy(ctx, db, d.ID, fn) }
	if named != nil {
		each = func(fn func(*catalog.KnownCopy)) error {
			return catalog.EachKnownCopyAt(ctx, db, d.ID, named.names, fn)
		}
	}
	err := each(func(k *catalog.KnownCopy) {
		for next < len(w.Files) && w.Files[next].Path < k.Path {
			w.Files[next].rowless = true
			cmpr.rowless = append(cmpr.rowless, &w.Files[next])
			next++
		}
		var at *FoundFile
		if next < len(w.Files) && w.Files[next].Path == k.Path {
			at = &w.Files[next]
			next++
		}
		cmpr.row(k, at)
	})
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	for ; next < len(w.Files); next++ {
		w.Files[next].rowless = true
		cmpr.rowless = append(cmpr.rowless, &w.Files[next])
	}
	if err := cmpr.markStraddled(ctx, db, d, w); err != nil {
		return nil, err
	}
	out := &catalog.Walk{}
	// A name the walk could not read may be a folder renamed since it was listed, which only says so by its
	// row: this look may find the new name, and the next look otherwise.
	tops, err := moveFolders(ctx, db, d.ID, w, r, out, pathSet(w.OtherMounts, w.TooLong, look.Planned), pathSet(look.Planned), named)
	if err != nil {
		return nil, err
	}
	if err := cmpr.resolve(ctx, db, d, w, look); err != nil {
		return nil, err
	}
	out.Clocks, out.Modes = cmpr.clocks, cmpr.modes
	planned := pathSet(look.Planned)
	if err := keepPlanned(ctx, db, d.ID, pathSet(look.Planned, w.Unreadable, w.TooLong), out); err != nil {
		return nil, err
	}
	for _, f := range cmpr.rowless {
		switch {
		case f.isTarget:
			found(f)
		case cmpr.behind[f.Path]:
			found(f)
			r.PathTaken = append(r.PathTaken, f.Path)
			r.NoRow, r.NewAt = append(r.NoRow, f.Path), append(r.NewAt, f.Path)
		case atOrBelow(planned, f.Path), f.straddled:
			found(f)
		default:
			freshFile(c, f, r, out, tops, found)
		}
	}
	for i := range w.Entries {
		e := &w.Entries[i]
		switch e.Kind {
		case solver.EntryDir:
			r.Folders++
		case solver.EntrySymlink:
			r.Symlinks++
		case solver.EntryIgnored:
			r.Ignored++
		}
		if !atOrBelow(tops, e.Path) && !atOrBelow(out.Kept, e.Path) {
			out.Entries = append(out.Entries, catalog.EntryRow{Path: e.Path, Kind: string(e.Kind), Mode: e.Mode, MtimeNS: e.MtimeNS, Target: e.Target, FileKey: e.FileKey, BtimeNS: e.BtimeNS,
				Size: e.Size, UID: e.UID, GID: e.GID})
		}
	}
	return out, nil
}

// keepPlanned keeps the entries at or below the names of an operation left planned, which only its reprise
// can tell of, and those a walk could not read, which it says nothing of.
func keepPlanned(ctx context.Context, db *sql.DB, disk string, planned map[string]bool, out *catalog.Walk) error {
	if len(planned) == 0 {
		return nil
	}
	if out.Kept == nil {
		out.Kept = map[string]bool{}
	}
	for path := range planned {
		out.Kept[path] = true
		below, err := catalog.EntriesBelow(ctx, db, disk, path)
		if err != nil {
			return fmt.Errorf("%w", err)
		}
		for _, p := range below {
			out.Kept[p] = true
		}
	}
	return nil
}

func freshFile(c *config.Config, f *FoundFile, r *Report, out *catalog.Walk, tops map[string]bool, found func(*FoundFile)) {
	size := f.Size
	policy := c.Policy(f.Path, &size)
	if policy.Action == rules.Ignore {
		if !atOrBelow(tops, f.Path) && !atOrBelow(out.Kept, f.Path) {
			out.Entries = append(out.Entries, catalog.EntryRow{Path: f.Path, Kind: string(solver.EntryIgnored), Mode: f.Mode, MtimeNS: f.MtimeNS, Size: f.Size, UID: f.UID, GID: f.GID})
		}
		r.Ignored++
		return
	}
	// Below a folder renamed and not yet decided, nothing gets a row: what says that a copy moved with the
	// folder is that one sits below its new name, and a new file must not pass for that. Nor in a folder made
	// again at its old name, where it would read as a copy left behind, and the folder would wait for good.
	if atOrBelow(tops, f.Path) || isStrictlyBelow(out.Kept, f.Path) {
		r.NoRow = append(r.NoRow, f.Path)
		found(f)
		return
	}
	out.Copies = append(out.Copies, catalog.NewCopy{
		Path: f.Path, Size: f.Size, MtimeNS: f.MtimeNS, CtimeNS: f.CtimeNS, BtimeNS: f.BtimeNS, FileKey: f.FileKey, Nlink: f.Nlink, Mode: f.Mode,
		UID: f.UID, GID: f.GID,
	})
	r.New++
	folder := ""
	if at := strings.LastIndexByte(f.Path, '/'); at >= 0 {
		folder = f.Path[:at]
	}
	if !r.newFolders[folder] {
		if r.newFolders == nil {
			r.newFolders = map[string]bool{}
		}
		r.newFolders[folder] = true
		r.NewFolders = append(r.NewFolders, folder)
	}
	found(f)
}

// pathSet makes one set of several lists of paths.
func pathSet(lists ...[]string) map[string]bool {
	set := map[string]bool{}
	for _, list := range lists {
		for _, path := range list {
			set[path] = true
		}
	}
	return set
}

// isStrictlyBelow says whether a path is below a folder in the set.
func isStrictlyBelow(set map[string]bool, path string) bool {
	at := strings.LastIndexByte(path, '/')
	return at >= 0 && atOrBelow(set, path[:at])
}

// atOrBelow says whether a path is in the set, or below a folder that is.
func atOrBelow(set map[string]bool, path string) bool {
	for len(set) > 0 {
		if set[path] {
			return true
		}
		at := strings.LastIndexByte(path, '/')
		if at < 0 {
			return false
		}
		path = path[:at]
	}
	return false
}

// Unchanged says whether a look at a copy found what its row says (specs.md §15.10).
func Unchanged(f *FoundFile, k *catalog.KnownCopy) bool {
	return k.Size.Valid && k.Size.Int64 == f.Size &&
		k.MtimeNS.Valid && k.MtimeNS.Int64 == f.MtimeNS &&
		k.CtimeNS.Valid && k.CtimeNS.Int64 == f.CtimeNS &&
		k.FileKey.Valid && k.FileKey.String == f.FileKey
}

// settled is what a file must remember while the plan runs: at 200,000 files, keeping the rows
// themselves cost more than the plan's input (specs.md §26). update is set when the file already
// changed, whatever the plan says.
type settled struct {
	id    int64
	state string
	// held says that the file, corrupt, holds a conflict (specs.md §4).
	held      bool
	firstSeen int64
	update    *catalog.FileUpdate
}

// Settle gives each file its original, its policy and what the plan says, on the whole catalog.
func Settle(ctx context.Context, db *sql.DB, c *config.Config, now int64, leaves Leaves) error {
	return SettleFor(ctx, db, c, now, nil, leaves)
}

// Leaves says of a disk, by its id, whether it leaves its copies at a wildcard name as they are: a disk of the type
// ntfs, as a mount check of this run found it (disks.LeavesWildcards, specs.md §15.8). The plan reads nothing from such
// a copy, moves it nowhere and marks it with nothing, and its file is name-incompatible. Nil leaves none, as a plan
// from the catalog alone, which knows no mount, does.
type Leaves func(id string) bool

// LeavesOf gives what the mount checks of the disks of a configuration, in its order, say of each.
func LeavesOf(c *config.Config, verdicts []disks.Verdict) Leaves {
	leaves := map[string]bool{}
	for i := range verdicts {
		if i < len(c.Disks) && verdicts[i].LeavesWildcards {
			leaves[c.Disks[i].ID] = true
		}
	}
	return func(id string) bool { return leaves[id] }
}

// leftBy says whether leaves says so of a disk, nil saying no.
func leftBy(leaves Leaves, id string) bool {
	return leaves != nil && leaves(id)
}

// Replicate is what atoll replicate and the daemon ask of a plan (specs.md §14.1, §14.3).
type Replicate struct {
	// Release says whether a manual file no longer waits for atoll replicate; nil releases none.
	Release func(path string) bool
	// Queue gets every copy the plan wants of a file not in conflict, in plan order, a batch at a time, before
	// anything of the plan is written: at 200,000 files, all of them at once would cost more than the plan
	// (specs.md §26). The copies of one file come together, in one batch. The batch is reused after the call,
	// so a caller copies what it keeps.
	Queue func(jobs []PlannedJob) error
	// DryRun writes nothing of the plan.
	DryRun bool
	// Balance makes the plan of atoll balance (specs.md §13.3): Misplaced gets each file with an Atoll copy that
	// breaks a strict setting, and the disks of those copies, and nothing of the plan is written, as its results are
	// not the pool's.
	Balance   bool
	Misplaced func(path string, disks []string) error
	// MoveOriginals makes a user copy that breaks a strict setting count as misplaced too, with Balance: atoll
	// balance --move-originals (specs.md §13.3).
	MoveOriginals bool
	// Only limits the plan to the files that may have changed since the last; nil plans every file.
	Only *Only
}

// Only limits a plan to the files that may have changed since the last one, and those it must place with them
// (specs.md §15.13): the files at or below the names a pass looked at, given by disk, and those catalog.PlanSet adds to
// them, with every file of the same group of colocate. The others keep what the last plan gave them.
type Only struct {
	Names map[string][]string
	// IDs are more files to plan: those a pass made a copy of, or transferred, which may be at their level now.
	IDs map[int64]bool
}

// SettleOnly is Settle for the files only says, and those it adds.
func SettleOnly(ctx context.Context, db *sql.DB, c *config.Config, now int64, only *Only, leaves Leaves) error {
	return settle(ctx, db, c, now, nil, only, leaves)
}

// PlannedJob is a job of the plan, with what queueing it needs of its file.
type PlannedJob struct {
	solver.Job
	FileID      int64
	Size        int64
	Priority    int64
	FirstSeenNS int64
}

// SettleFor is Settle, and with a Replicate, also what atoll replicate asks of the plan. A file in
// conflict is never given a job, as nothing says which version to copy (specs.md §14.1).
func SettleFor(ctx context.Context, db *sql.DB, c *config.Config, now int64, rep *Replicate, leaves Leaves) error {
	var only *Only
	if rep != nil {
		only = rep.Only
	}
	return settle(ctx, db, c, now, rep, only, leaves)
}

func settle(ctx context.Context, db *sql.DB, c *config.Config, now int64, rep *Replicate, only *Only, leaves Leaves) error {
	diskList, err := catalog.Disks(ctx, db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	entries, err := catalog.Entries(ctx, db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	minFree, err := c.MinFree()
	if err != nil {
		return err
	}
	grace, err := MissingGraceOf(c)
	if err != nil {
		return err
	}
	// The plan asks the catalog of the names an NTFS disk holds, and holds none of them (specs.md §13.4).
	taken, done := catalog.KeysTaken(ctx, db)
	defer done()
	newFiles, fillTo, err := NewFilesOf(c)
	if err != nil {
		return err
	}
	input := solver.Input{MinFree: minFree, Disks: planDisks(diskList, now, grace, leaves), Entries: planEntries(entries), Balance: rep != nil && rep.Balance,
		MoveOriginals: rep != nil && rep.Balance && rep.MoveOriginals, Taken: taken, NewFiles: newFiles, FillTo: fillTo, Equalize: EqualizeOf(c)}
	var release func(string) bool
	if rep != nil {
		release = rep.Release
	}
	cacheSettings, err := c.Cache()
	if err != nil {
		return err
	}
	input.CacheMirror, input.CacheEarly = cacheSettings.Mirror, cacheSettings.Early
	residency, err := Residencies(ctx, db, c, diskList, now, release)
	if err != nil {
		return err
	}
	var remembered []settled
	if only == nil {
		remembered, err = filesForPlan(ctx, db, c, diskList, &input, release, residency)
	} else {
		remembered, err = filesOnly(ctx, db, c, diskList, &input, release, residency, only)
	}
	if err != nil {
		return err
	}
	var results []solver.Result
	if rep == nil {
		// No job runs here: the plan's results are all a scan or a pass keeps of it.
		results, err = solver.PlanResults(input)
	} else {
		q := &copyQueue{queue: rep.Queue, files: input.Files, remembered: remembered}
		if results, err = solver.PlanEach(input, q.add); err == nil {
			err = q.flush()
		}
	}
	if err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	if input.Balance {
		for i := range results {
			if len(results[i].Misplaced) > 0 && rep.Misplaced != nil {
				if err := rep.Misplaced(results[i].Path, results[i].Misplaced); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if rep != nil && rep.DryRun {
		return nil
	}
	changed, states, marks, err := applyResults(input.Files, remembered, results, neverRead(input.Disks))
	if err != nil {
		return err
	}
	if err := catalog.ApplyPlan(ctx, db, now, changed, states, marks); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// copyBatch is how many copies Queue gets at a time, at least: a file's copies are never split.
const copyBatch = 1000

// copyQueue hands the replicate jobs of the plan to Queue as the plan makes them, leaving out those of a file in
// conflict, or that holds one: nothing says which version to copy (specs.md §4, §13).
type copyQueue struct {
	queue      func(jobs []PlannedJob) error
	files      []solver.File
	remembered []settled
	batch      []PlannedJob
}

func (q *copyQueue) add(i int, jobs []solver.Job) error {
	if q.remembered[i].state == string(solver.StateConflict) || q.remembered[i].held {
		return nil
	}
	for _, job := range jobs {
		if job.Kind != solver.JobReplicate {
			continue
		}
		q.batch = append(q.batch, PlannedJob{Job: job, FileID: q.remembered[i].id, Size: q.files[i].Size, Priority: int64(q.files[i].Placement.Priority), FirstSeenNS: q.remembered[i].firstSeen})
	}
	if len(q.batch) >= copyBatch {
		return q.flush()
	}
	return nil
}

func (q *copyQueue) flush() error {
	if len(q.batch) == 0 {
		return nil
	}
	err := q.queue(q.batch)
	q.batch = q.batch[:0]
	return err
}

func MissingGraceOf(c *config.Config) (time.Duration, error) {
	text, _ := c.Effective()["health.missing_grace"].(string)
	grace, err := value.ParseDuration(text)
	if err != nil {
		return 0, fmt.Errorf("health.missing_grace: %w", err)
	}
	return grace, nil
}

// EqualizeOf gives balance.equalize: with percent, the plan places Atoll's copies by the most free share, and the view
// still lands what is new as placement.new_files says (specs.md §12.4).
func EqualizeOf(c *config.Config) string {
	equalize, _ := c.Effective()["balance.equalize"].(string)
	return equalize
}

// NewFilesOf gives placement.new_files and placement.fill_to (specs.md §12.4).
func NewFilesOf(c *config.Config) (string, value.Percent, error) {
	newFiles, _ := c.Effective()["placement.new_files"].(string)
	text, _ := c.Effective()["placement.fill_to"].(string)
	fillTo, err := value.ParsePercent(text)
	if err != nil {
		return "", value.Percent{}, fmt.Errorf("placement.fill_to: %w", err)
	}
	return newFiles, fillTo, nil
}

func planDisks(list []catalog.Disk, now int64, grace time.Duration, leaves Leaves) []solver.Disk {
	out := make([]solver.Disk, 0, len(list))
	// Two disks on one physical disk count as one (R-06).
	shared := catalog.SharedDevices(list)
	for i := range list {
		d := &list[i]
		out = append(out, solver.Disk{
			ID: d.ID, Position: d.Position, State: solver.DiskState(d.State), Role: d.Role,
			Capacity: d.Capacity, Free: d.Free, FS: names.Filesystem(d.FS), Domain: d.Domain, Tags: d.Tags, Mount: d.Mount, Root: d.Root,
			// The plan looks at this only for a disk that is missing. A disk never seen holds nothing.
			PastGrace: d.LastSeenNS > 0 && now-d.LastSeenNS > int64(grace),
			Physical:  shared[d.ID],
			// What a mount check of this run found of its driver (specs.md §15.8).
			LeavesWildcards: leftBy(leaves, d.ID),
		})
	}
	return out
}

func planEntries(list []catalog.EntryKey) []solver.Entry {
	out := make([]solver.Entry, 0, len(list))
	for i := range list {
		out = append(out, solver.Entry{Disk: list[i].Disk, Path: list[i].Path, Kind: solver.EntryKind(list[i].Kind)})
	}
	return out
}

// filesForPlan works out each file's original and policy, gives the plan what it needs of them, and
// says what else must be remembered of each, in the same order.
func filesForPlan(ctx context.Context, db *sql.DB, c *config.Config, diskList []catalog.Disk, input *solver.Input, released func(string) bool,
	residency map[int64]solver.Residency) ([]settled, error) {
	k, err := newPlanKit(ctx, db, c, diskList, released)
	if err != nil {
		return nil, err
	}
	// Sized once: grown file by file, each list is for a moment both its old size and its new one.
	count, err := catalog.FileCount(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	input.Files = slices.Grow(input.Files, count)
	remembered := make([]settled, 0, count)
	reader := catalog.NewFileReader(db)
	for {
		page, err := reader.Next(ctx)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			return remembered, nil
		}
		leaving, err := catalog.Leaving(ctx, db, page[0].Path, page[len(page)-1].Path)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		for i := range page {
			f := &page[i]
			file, update, err := k.planFile(f, leaving[f.ID], residency[f.ID])
			if err != nil {
				return nil, err
			}
			input.Files = append(input.Files, file)
			remembered = append(remembered, remember(f, update))
		}
	}
}

// filesOnly is filesForPlan for the files only says, catalog.PlanSet adds, and those of their groups of colocate, by
// path in byte order as a plan of every file has them.
func filesOnly(ctx context.Context, db *sql.DB, c *config.Config, diskList []catalog.Disk, input *solver.Input, released func(string) bool,
	residency map[int64]solver.Residency, only *Only) (_ []settled, err error) {
	var cacheDisks []string
	for i := range diskList {
		if diskList[i].Role == solver.RoleCache {
			cacheDisks = append(cacheDisks, diskList[i].ID)
		}
	}
	ids, err := catalog.PlanSet(ctx, db, only.Names, cacheDisks)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for id := range only.IDs {
		ids[id] = true
	}
	finder, err := catalog.NewFileFinder(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	defer func() { err = errors.Join(err, finder.Close()) }()
	var rows []catalog.FileRow
	read := func(list []int64) error {
		for _, id := range list {
			f, err := finder.ByID(ctx, id)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if f != nil {
				rows = append(rows, *f)
			}
		}
		return nil
	}
	if err := read(slices.Sorted(maps.Keys(ids))); err != nil {
		return nil, err
	}
	// A group of colocate is placed whole: the disk that holds the most of it is the best for each of its files (specs.md
	// §12.4).
	groups := map[string]bool{}
	for i := range rows {
		if folder, ok := solver.GroupFolder(rows[i].Path, colocateOf(c, &rows[i])); ok {
			groups[folder] = true
		}
	}
	var more []int64
	for _, folder := range slices.Sorted(maps.Keys(groups)) {
		below, err := catalog.FileIDsBelow(ctx, db, folder)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		for _, id := range below {
			if !ids[id] {
				ids[id] = true
				more = append(more, id)
			}
		}
	}
	// A file at a name above another's stands in the way of its copies, as a folder of that name cannot be made there.
	parents := map[string]bool{}
	for i := range rows {
		for at := strings.IndexByte(rows[i].Path, '/'); at >= 0; at = strings.IndexByte(rows[i].Path[at+1:], '/') + at + 1 {
			parents[rows[i].Path[:at]] = true
			if strings.IndexByte(rows[i].Path[at+1:], '/') < 0 {
				break
			}
		}
	}
	above, err := catalog.FileIDsAt(ctx, db, slices.Sorted(maps.Keys(parents)))
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for i := range rows {
		parents[rows[i].Path] = true
	}
	left, err := catalog.FileIDsLeftAt(ctx, db, parents)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for _, id := range slices.Concat(above, left) {
		if !ids[id] {
			ids[id] = true
			more = append(more, id)
		}
	}
	if err := read(more); err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b catalog.FileRow) int { return strings.Compare(a.Path, b.Path) })
	k, err := newPlanKit(ctx, db, c, diskList, released)
	if err != nil {
		return nil, err
	}
	input.Files = slices.Grow(input.Files, len(rows))
	remembered := make([]settled, 0, len(rows))
	for i := range rows {
		f := &rows[i]
		leaving, err := catalog.Leaving(ctx, db, f.Path, f.Path)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		file, update, err := k.planFile(f, leaving[f.ID], residency[f.ID])
		if err != nil {
			return nil, err
		}
		input.Files = append(input.Files, file)
		remembered = append(remembered, remember(f, update))
	}
	return remembered, nil
}

// remember gives what a plan must remember of a file (settled), its update only when its row changed. Only then is
// the update copied to the heap: kept by its address, the variable went there at every file of every pass, 22 MB at
// 200,000 files of a pass with nothing to do (specs.md §26).
func remember(f *catalog.FileRow, update catalog.FileUpdate) settled {
	entry := settled{id: f.ID, state: f.State, held: f.ConflictHeld, firstSeen: f.FirstSeenNS}
	if fileChanged(f, &update) {
		entry.update = new(update)
	}
	return entry
}

// colocateOf gives a file's colocate, as its plan reads it: its policy's, or the pool's for a file a rule now ignores.
func colocateOf(c *config.Config, f *catalog.FileRow) string {
	size := f.Size
	if policy := c.Policy(f.Path, &size); policy.Action != rules.Ignore {
		return policy.Colocate
	}
	return c.Pool.Colocate
}

// planKit is what giving the plan a file needs of the pool and of the configuration, and the placements made so far.
type planKit struct {
	c          *config.Config
	position   map[string]int
	state      map[string]solver.DiskState
	placements map[placementKey]*solver.Placement
	released   func(string) bool
	// running gives, by file, the disks of its pending copies whose job is running (specs.md §14.1).
	running map[int64][]string
	// refresh gives, by file, the disks of its pending copies whose job is a stale copy's refresh (specs.md §15.4).
	refresh map[int64][]string
}

func newPlanKit(ctx context.Context, db *sql.DB, c *config.Config, diskList []catalog.Disk, released func(string) bool) (*planKit, error) {
	running, err := catalog.RunningCopies(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	refresh, err := catalog.RefreshCopies(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	k := &planKit{c: c, position: make(map[string]int, len(diskList)), state: make(map[string]solver.DiskState, len(diskList)),
		placements: map[placementKey]*solver.Placement{}, released: released, running: running, refresh: refresh}
	for i := range diskList {
		k.position[diskList[i].ID] = diskList[i].Position
		k.state[diskList[i].ID] = solver.DiskState(diskList[i].State)
	}
	return k, nil
}

// planFile gives the plan a file of the catalog, and what its original and policy make of its row.
func (k *planKit) planFile(f *catalog.FileRow, leaving bool, residency solver.Residency) (solver.File, catalog.FileUpdate, error) {
	c := k.c
	update, err := settleFile(c, f, k.position, k.state)
	if err != nil {
		return solver.File{}, update, fmt.Errorf("%q: %w", f.Path, err)
	}
	// A rule that now ignores a file leaves it what it was, with the pool's placement (specs.md §15.10).
	placement := placementKey{replicas: update.ReplicasTarget, priority: c.Pool.Priority, spread: c.Pool.Spread,
		spreadMode: c.Pool.SpreadMode, tagsMode: c.Pool.TagsMode, overflow: c.Pool.Overflow, colocate: c.Pool.Colocate}
	size := update.Size
	if policy := c.Policy(f.Path, &size); policy.Action != rules.Ignore {
		placement = placementKey{replicas: policy.Replicas, priority: policy.Priority, spread: policy.Spread, spreadMode: policy.SpreadMode,
			tagsMode: policy.TagsMode, overflow: policy.Overflow, tags: joinNames(policy.Tags), domains: joinNames(policy.Domains),
			colocate: policy.Colocate}
	}
	copies := make([]solver.Copy, 0, len(f.Copies))
	aside := AsideDisks(f, k.state)
	for j := range f.Copies {
		cp := &f.Copies[j]
		// A copy whose clock runs is no source: nothing is at its name until its file is decided (specs.md §13.4).
		plan := solver.Copy{Disk: cp.Disk, State: solver.CopyState(cp.State), CreatedBy: cp.CreatedBy, FirstSeenNS: cp.FirstSeenNS, Away: cp.GoneNS.Valid,
			Unverified: !cp.VerifiedNS.Valid, Aside: slices.Contains(aside, cp.Disk)}
		// A pending copy whose job is running is kept and counted, never canceled (specs.md §13.4, §14.1).
		plan.Running = plan.State == solver.CopyPending && slices.Contains(k.running[f.ID], cp.Disk)
		// A stale copy's refresh, or a copy of a file in manual mode, which atoll replicate asked for, is owed to its
		// disk, whatever atoll replicate's own plan releases (owed-kept; specs.md §12.3, §13.4, §15.4).
		plan.Owed = plan.State == solver.CopyPending && (update.Mode == "manual" || slices.Contains(k.refresh[f.ID], cp.Disk))
		if cp.OldPath != nil {
			plan.OldPath = *cp.OldPath
		}
		copies = append(copies, plan)
	}
	hold := update.Mode == "manual" && (k.released == nil || !k.released(f.Path))
	return solver.File{
		Path: f.Path, Size: update.Size, Placement: placementFor(k.placements, placement), Hold: hold, Leaving: leaving, Copies: copies,
		Cache: residency,
	}, update, nil
}

// settleFile gives what a file's original and policy make of its row. The state is the plan's. With
// no eligible copy it keeps its original, as it keeps that copy's size and date (specs.md §7).
func settleFile(c *config.Config, f *catalog.FileRow, position map[string]int, state map[string]solver.DiskState) (catalog.FileUpdate, error) {
	update := catalog.FileUpdate{ID: f.ID, Size: f.Size, MtimeNS: f.MtimeNS, ReplicasTarget: f.ReplicasTarget, Rule: f.Rule, Mode: f.Mode, State: f.State, Original: f.Original}
	original, err := originalOf(f, position, state)
	if err != nil {
		return update, err
	}
	if original != "" {
		update.Original = sql.NullString{String: original, Valid: true}
		for j := range f.Copies {
			if cp := &f.Copies[j]; cp.Disk == original && cp.Size.Valid && cp.MtimeNS.Valid {
				update.Size, update.MtimeNS = cp.Size.Int64, cp.MtimeNS.Int64
			}
		}
	}
	// A rule that now ignores a file leaves it what it was (specs.md §15.10).
	size := update.Size
	policy := c.Policy(f.Path, &size)
	if policy.Action != rules.Ignore {
		update.ReplicasTarget, update.Mode = policy.Replicas, policy.Mode
		update.Rule = sql.NullString{}
		if policy.Rule != nil {
			update.Rule = sql.NullString{String: policy.Rule.Label, Valid: true}
		}
	}
	return update, nil
}

// placementKey is what a file's effective policy says of where its copies go (specs.md §12.4), as a map key: its
// tags and domains joined by a NUL, which no name holds.
type placementKey struct {
	replicas, priority                     int
	spread, spreadMode, tagsMode, overflow string
	tags, domains                          string
	colocate                               string
}

func joinNames(list []string) string {
	return strings.Join(list, "\x00")
}

func splitNames(joined string) []string {
	if joined == "" {
		return nil
	}
	return strings.Split(joined, "\x00")
}

// placementFor gives the plan the placement of a policy, made once for all the files that share it.
func placementFor(known map[placementKey]*solver.Placement, key placementKey) *solver.Placement {
	if p, ok := known[key]; ok {
		return p
	}
	p := &solver.Placement{
		Replicas: key.replicas, Priority: key.priority, Spread: key.spread, SpreadMode: key.spreadMode, TagsMode: key.tagsMode, Overflow: key.overflow,
		Tags: splitNames(key.tags), Domains: splitNames(key.domains), Colocate: key.colocate,
	}
	known[key] = p
	return p
}

func originalOf(f *catalog.FileRow, position map[string]int, state map[string]solver.DiskState) (string, error) {
	candidates := make([]solver.Candidate, 0, len(f.Copies))
	aside := AsideDisks(f, state)
	for i := range f.Copies {
		cp := &f.Copies[i]
		candidate := solver.Candidate{
			Disk: cp.Disk, Position: position[cp.Disk], State: solver.CopyState(cp.State), DiskState: state[cp.Disk], FirstSeenNS: cp.FirstSeenNS,
			Aside: slices.Contains(aside, cp.Disk),
		}
		if cp.BtimeNS.Valid {
			candidate.CreationNS = &cp.BtimeNS.Int64
		}
		candidates = append(candidates, candidate)
	}
	// A file corrupt that holds a conflict keeps its original too: its copies differ (specs.md §4, §7).
	previous := ""
	if f.State == string(solver.StateConflict) || f.ConflictHeld {
		previous = f.Original.String
	}
	original, err := solver.SelectOriginal(candidates, previous)
	if err != nil {
		return "", fmt.Errorf("original: %w", err)
	}
	return original, nil
}

// AsideDisks gives the disks of a file's copies set aside, nil for most files: a user copy first seen after its file
// and never verified, as one a disk added brings, while another copy holds the file (adopted-pending, the maintainer's
// remedy of 2026-12-08 for flaw 65 and observation 15 of conformance/models/README.md; specs.md §7, §13.4, §15.10). The
// state of each disk is the catalog's.
func AsideDisks(f *catalog.FileRow, state map[string]solver.DiskState) []string {
	return asideDisks(f, state, solver.SetAside)
}

// AsideDisksOfAChange gives the same for the decision of a changed copy alone, where such a copy stays set aside
// whatever the state of the disk of the copy that holds the file (solver.SetAsideOfAChange; specs.md §15.4).
func AsideDisksOfAChange(f *catalog.FileRow, state map[string]solver.DiskState) []string {
	return asideDisks(f, state, solver.SetAsideOfAChange)
}

func asideDisks(f *catalog.FileRow, state map[string]solver.DiskState, rule func(int64, []solver.AsideCopy) []bool) []string {
	at := func(i int) solver.AsideCopy {
		c := &f.Copies[i]
		return solver.AsideCopy{State: solver.CopyState(c.State), DiskState: state[c.Disk], CreatedBy: c.CreatedBy, FirstSeenNS: c.FirstSeenNS,
			Verified: c.VerifiedNS.Valid || c.VerifyBeganNS.Valid}
	}
	// Most files have no copy a disk added may have brought: they are told so with nothing made.
	some := false
	for i := range f.Copies {
		c := at(i)
		some = some || solver.Adopted(&c, f.FirstSeenNS)
	}
	if !some {
		return nil
	}
	copies := make([]solver.AsideCopy, len(f.Copies))
	for i := range copies {
		copies[i] = at(i)
	}
	var out []string
	for i, aside := range rule(f.FirstSeenNS, copies) {
		if aside {
			out = append(out, f.Copies[i].Disk)
		}
	}
	return out
}

// applyResults gives each file the state the plan says, with conflict and corrupt kept, as they
// come from elsewhere (specs.md §13.4), and keeps only what changed. Files and results are both by
// path in byte order, so it is a merge. A corrupt copy on a disk of lost, failed or out of the pool, which nothing
// reads again, holds its file corrupt no more.
func applyResults(files []solver.File, remembered []settled, results []solver.Result, lost map[string]bool) ([]*catalog.FileUpdate, []catalog.StateChange, []catalog.CopyMark, error) {
	// The updates are remembered already: a copy of each would hold them twice.
	var changed []*catalog.FileUpdate
	var states []catalog.StateChange
	var marks []catalog.CopyMark
	next := 0
	for i := range files {
		f, r := &files[i], &remembered[i]
		var applying []solver.State
		// Corrupt holds while a copy is: once that copy was repaired or went to the trash, the file takes the state its
		// copies give it, and the conflict it held, found while it was corrupt, comes first (specs.md §4, §16).
		corrupt := r.state != string(solver.StateConflict) && slices.ContainsFunc(f.Copies, func(c solver.Copy) bool {
			return c.State == solver.CopyCorrupt && !lost[c.Disk]
		})
		switch {
		case corrupt:
			applying = append(applying, solver.StateCorrupt)
		case r.state == string(solver.StateConflict):
			applying = append(applying, solver.StateConflict)
		case r.held:
			applying = append(applying, solver.StateConflict)
		}
		if next < len(results) && results[next].Path == f.Path {
			result := &results[next]
			next++
			applying = append(applying, result.States...)
			for _, disk := range result.Surplus {
				marks = append(marks, catalog.CopyMark{FileID: r.id, Disk: disk, State: string(solver.CopySurplus)})
			}
			for _, disk := range result.Back {
				marks = append(marks, catalog.CopyMark{FileID: r.id, Disk: disk, State: string(solver.CopyOK)})
			}
			for _, disk := range result.Cancel {
				marks = append(marks, catalog.CopyMark{FileID: r.id, Disk: disk, State: catalog.MarkCanceled})
			}
		}
		shown, err := solver.ShownState(applying)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%q: %w", f.Path, err)
		}
		switch {
		case r.update != nil:
			r.update.State = string(shown)
			changed = append(changed, r.update)
		case r.state != string(shown):
			states = append(states, catalog.StateChange{ID: r.id, State: string(shown)})
		}
	}
	return changed, states, marks, nil
}

func neverRead(list []solver.Disk) map[string]bool {
	lost := map[string]bool{}
	for i := range list {
		if list[i].State == solver.DiskFailed || list[i].State == solver.DiskRetired {
			lost[list[i].ID] = true
		}
	}
	return lost
}

func fileChanged(f *catalog.FileRow, u *catalog.FileUpdate) bool {
	return f.Size != u.Size || f.MtimeNS != u.MtimeNS || f.ReplicasTarget != u.ReplicasTarget ||
		f.Rule != u.Rule || f.Mode != u.Mode || f.Original != u.Original
}

// hashShare is how long the hashes of the files read wait for one transaction (specs.md §15.10).
const hashShare = int64(time.Second)

// hashWriter commits what reading files gave: the files read within a second together, and a file of more than a
// chunk alone, what waited committed before it is read (specs.md §15.10). A transaction for each file made a library
// of small files cost a sync of the catalog each, 31 minutes for 400,000 copies of a few bytes, and a slow system
// disk one fsync a file. An interruption loses no more than the second under way, and the file being read.
type hashWriter struct {
	db      *sql.DB
	machine disks.Machine
	// stamp is the time the catalog records: when the run began.
	stamp int64
	// states are the disks' states the catalog holds, which say whether a copy is set aside (AsideDisks).
	states  map[string]solver.DiskState
	pending []catalog.HashWrite
	since   int64
	// found says that a copy was found corrupt, or a file in conflict, by a copy that cannot be read (specs.md §16).
	found bool
	wrote bool
}

// newHashWriter gives a run of reads its writer, with the disks' states the catalog holds.
func newHashWriter(ctx context.Context, db *sql.DB, m disks.Machine, stamp int64) (*hashWriter, error) {
	list, err := catalog.Disks(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	states := make(map[string]solver.DiskState, len(list))
	for i := range list {
		states[list[i].ID] = solver.DiskState(list[i].State)
	}
	return &hashWriter{db: db, machine: m, stamp: stamp, states: states}, nil
}

// add takes what reading one file gave, and commits what waits when a second has gone by, or at once for a file
// that is alone.
func (w *hashWriter) add(ctx context.Context, write *catalog.HashWrite, alone bool) error {
	if len(w.pending) == 0 {
		w.since = w.machine.Now()
	}
	w.pending = append(w.pending, *write)
	if alone || w.machine.Now()-w.since >= hashShare {
		return w.flush(ctx)
	}
	return nil
}

// addBegun takes what reading one file gave, of a read that began at began: this run's time, as add takes it, or an
// earlier one for a read a slice left and this run went on with. That file is committed alone at its own time, what
// waits before it: the catalog records when the read that verified a copy began, at most (specs.md §16), and this
// run's time is past the read of the file's first bytes.
func (w *hashWriter) addBegun(ctx context.Context, write *catalog.HashWrite, alone bool, began int64) error {
	w.wrote = true
	if began == w.stamp {
		return w.add(ctx, write, alone)
	}
	if err := w.flush(ctx); err != nil {
		return err
	}
	if err := catalog.WriteHashes(ctx, w.db, began, write); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// flush commits what waits.
func (w *hashWriter) flush(ctx context.Context) error {
	if len(w.pending) == 0 {
		return nil
	}
	if err := catalog.WriteHashesOf(ctx, w.db, w.stamp, w.pending); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	w.pending = w.pending[:0]
	return nil
}

// kept commits what waits once a reading is over, whatever stopped it, an error or a cancellation: what was read
// is not read again for that.
func (w *hashWriter) kept(ctx context.Context, err error) error {
	return errors.Join(err, w.flush(context.WithoutCancel(ctx)))
}

// hashCopies reads the copies on the disks that were walked, file after file (specs.md §15.10).
func hashCopies(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, out *Outcome, now int64) error {
	w, err := newHashWriter(ctx, db, m, now)
	if err != nil {
		return err
	}
	return w.kept(ctx, hashWalked(ctx, db, c, m, out, w))
}

func hashWalked(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, out *Outcome, w *hashWriter) error {
	var err error
	readers := make(map[string]*diskReader, len(out.Disks))
	defer func() {
		for _, r := range readers {
			r.close()
		}
	}()
	for i := range out.Disks {
		report := &out.Disks[i]
		if !report.Walked {
			continue
		}
		reader := &diskReader{report: report, skip: report.unread,
			notReached: pathSet(report.Unreadable, report.OtherMounts, report.TooLong), machine: m}
		if d := diskOf(c, report.ID); d != nil {
			reader.disk = d
			reader.root, err = m.OpenRoot(d.Mount, d.Root)
			if err != nil {
				reader.fail(err)
			}
		}
		readers[report.ID] = reader
	}
	order := make(map[string]int, len(c.Disks))
	for i := range c.Disks {
		order[c.Disks[i].ID] = i
	}
	files := catalog.NewFileReader(db)
	for {
		page, err := files.Next(ctx)
		if err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			break
		}
		for i := range page {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("scan: %w", err)
			}
			if _, err := hashFile(ctx, w, &page[i], readers, order, nil); err != nil {
				return err
			}
		}
	}
	for _, r := range readers {
		if r.failed {
			if err := catalog.SetDiskState(ctx, db, r.report.ID, string(disks.Missing)); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		}
	}
	return nil
}

// HashSlice is what a slice of the hashes of new files says (specs.md §15.13).
type HashSlice struct {
	// Left says that it stopped at its time with files left to read.
	Left bool
	// Refused holds, by disk, the files it could not open, for a reason that says nothing of their disk, in the order
	// it tried them: the alert no-access counts them (specs.md §23).
	Refused map[string][]string
	// Found says that it found a copy corrupt, or a file in conflict, by a copy that cannot be read on a disk that
	// confirms: a pass is due, whose alerts tell of it (specs.md §15.13, §16).
	Found bool
}

// hashNew is a slice of the hashes of new files (HashKeeper.HashNew). It may end inside a file, whose read end's
// keeper takes, and it goes on first with the read that keeper holds, whatever files come before it; without
// startNew it reads nothing else, and says that some may be left.
func hashNew(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, until int64, w *hashWriter, end *sliceEnd, startNew bool) (*HashSlice, error) {
	verdicts, _, err := checkAll(ctx, db, c, m)
	if err != nil {
		return nil, err
	}
	readers := make(map[string]*diskReader, len(c.Disks))
	defer func() {
		for _, r := range readers {
			r.close()
		}
	}()
	order := make(map[string]int, len(c.Disks))
	for i := range c.Disks {
		d := &c.Disks[i]
		order[d.ID] = i
		if verdicts[i].State == disks.Missing || d.State == config.DiskFailed {
			continue
		}
		reader := &diskReader{report: &Report{ID: d.ID, Verdict: verdicts[i], Walked: true}, skip: map[int64]bool{}, notReached: map[string]bool{},
			disk: d, machine: m}
		if reader.root, err = m.OpenRoot(d.Mount, d.Root); err != nil {
			reader.fail(err)
		}
		readers[d.ID] = reader
	}
	out := &HashSlice{Refused: map[string][]string{}}
	said := func() *HashSlice {
		for id, r := range readers {
			if len(r.report.Refused) > 0 {
				out.Refused[id] = r.report.Refused
			}
		}
		out.Found = w.found
		return out
	}
	files := catalog.NewFileReader(db)
	// went is the file whose read this slice went on with: what it gave may still wait to be written, and the file is
	// not one to start in the same slice.
	went := ""
	if end.keeper.kept != nil {
		// The read kept goes on first, whatever files come before its own: one read is kept at a time.
		went = end.keeper.kept.row.Path
		f, err := catalog.FileAt(ctx, db, went)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f == nil || f.Hash != nil {
			// It has its hash by now, or is gone: nothing takes its read up.
			end.keeper.Drop()
		} else {
			left, err := hashFile(ctx, w, f, readers, order, end)
			if err != nil {
				return nil, err
			}
			if left {
				out.Left = true
				return said(), nil
			}
		}
	}
	if !startNew {
		// No file is started: whether one waits is the next slice's to see.
		out.Left = true
		return said(), nil
	}
	for {
		page, err := files.NextUnhashed(ctx)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			return said(), nil
		}
		for i := range page {
			if m.Now() >= until {
				out.Left = true
				return said(), nil
			}
			if went != "" && page[i].Path == went {
				continue
			}
			left, err := hashFile(ctx, w, &page[i], readers, order, end)
			if err != nil {
				return nil, err
			}
			if left {
				out.Left = true
				return said(), nil
			}
		}
	}
}

func diskOf(c *config.Config, id string) *config.Disk {
	for i := range c.Disks {
		if c.Disks[i].ID == id {
			return &c.Disks[i]
		}
	}
	return nil
}

// diskReader reads the copies of one disk, until it stops answering.
type diskReader struct {
	report *Report
	root   fsx.Dir
	skip   map[int64]bool // the files whose copy there is not as its row says, by id
	// notReached holds what the walk did not get to. A path through another mount would even
	// lead to a file of that mount.
	notReached map[string]bool
	failed     bool
	// disk and machine are what confirms the disk after a read that failed, and precision how finely it holds a time,
	// as that confirmation's head says (specs.md §9, §10).
	disk      *config.Disk
	machine   disks.Machine
	precision int64
}

func (r *diskReader) fail(err error) {
	r.failed = true
	r.report.Verdict = disks.Verdict{State: disks.Missing, Reason: disks.IOError, Message: err.Error()}
}

func (r *diskReader) close() {
	if r.root != nil {
		// A folder only read, whose close failing changes nothing that was read from it.
		_ = r.root.Close()
	}
}

type copyHash struct {
	cp     *catalog.CopyRow
	file   [integrity.HashSize]byte
	chunks []byte
	// seen is the copy as the end of its read saw it.
	seen fsx.Stat
}

// ReadReplicas re-reads the copies Atoll made of the files below a path, as a full scan reads a copy, on
// the disks it may read: what atoll replicate --force does besides --now (specs.md §14.3).
func ReadReplicas(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, now int64, readable func(id string) bool, below func(string) bool) error {
	w := &hashWriter{db: db, machine: m, stamp: now}
	return w.kept(ctx, readReplicas(ctx, db, c, m, w, readable, below))
}

func ReadUnverified(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, now int64, readable func(id string) bool, ids []int64) (bool, error) {
	w, err := newHashWriter(ctx, db, m, now)
	if err != nil {
		return false, err
	}
	err = w.kept(ctx, withReaders(ctx, db, c, m, readable, func(readers map[string]*diskReader, order map[string]int) error {
		for _, id := range ids {
			f, err := catalog.FileByID(ctx, db, id)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if f == nil {
				continue
			}
			f.Copies = slices.DeleteFunc(f.Copies, func(c catalog.CopyRow) bool {
				return c.State != string(solver.CopyOK) && c.State != string(solver.CopySurplus) || c.VerifiedNS.Valid
			})
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("read: %w", err)
			}
			if _, err := hashFile(ctx, w, f, readers, order, nil); err != nil {
				return err
			}
		}
		return nil
	}))
	return w.wrote || w.found, err
}

func withReaders(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, readable func(id string) bool,
	read func(readers map[string]*diskReader, order map[string]int) error,
) error {
	readers := make(map[string]*diskReader, len(c.Disks))
	defer func() {
		for _, r := range readers {
			r.close()
		}
	}()
	order := make(map[string]int, len(c.Disks))
	for i := range c.Disks {
		d := &c.Disks[i]
		order[d.ID] = i
		if !readable(d.ID) {
			continue
		}
		reader := &diskReader{report: &Report{ID: d.ID}, skip: map[int64]bool{}, notReached: map[string]bool{}, disk: d, machine: m}
		root, err := m.OpenRoot(d.Mount, d.Root)
		if err != nil {
			reader.fail(err)
		}
		reader.root = root
		readers[d.ID] = reader
	}
	if err := read(readers, order); err != nil {
		return err
	}
	for _, r := range readers {
		if r.failed {
			if err := catalog.SetDiskState(ctx, db, r.report.ID, string(disks.Missing)); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		}
	}
	return nil
}

func readReplicas(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, w *hashWriter, readable func(id string) bool, below func(string) bool) error {
	return withReaders(ctx, db, c, m, readable, func(readers map[string]*diskReader, order map[string]int) error {
		files := catalog.NewFileReader(db)
		for {
			page, err := files.Next(ctx)
			if err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
			if len(page) == 0 {
				return nil
			}
			for i := range page {
				f := page[i]
				if !below(f.Path) {
					continue
				}
				f.Copies = slices.DeleteFunc(f.Copies, func(c catalog.CopyRow) bool { return c.CreatedBy != "atoll" })
				if len(f.Copies) == 0 {
					continue
				}
				if err := ctx.Err(); err != nil {
					return fmt.Errorf("replicate: %w", err)
				}
				if _, err := hashFile(ctx, w, &f, readers, order, nil); err != nil {
					return err
				}
			}
		}
	})
}

// hashFile reads the copies of a file and records what they say. With end, the end of a slice may leave the read
// inside a copy, which hashFile says, the read given to end's keeper; and the read that keeper holds of this file is
// gone on with, when it can be.
func hashFile(ctx context.Context, w *hashWriter, f *catalog.FileRow, readers map[string]*diskReader, order map[string]int, end *sliceEnd) (bool, error) {
	// A file of more than a chunk has a transaction of its own: what waits is committed before it is read.
	alone := f.Size > integrity.ChunkSize
	if alone {
		if err := w.flush(ctx); err != nil {
			return false, err
		}
	}
	copies := make([]*catalog.CopyRow, 0, len(f.Copies))
	for i := range f.Copies {
		if state := solver.CopyState(f.Copies[i].State); state != solver.CopyPending && state != solver.CopyCorrupt && state != solver.CopyStale {
			copies = append(copies, &f.Copies[i])
		}
	}
	slices.SortFunc(copies, func(a, b *catalog.CopyRow) int { return cmp.Compare(order[a.Disk], order[b.Disk]) })
	// A file with no hash takes it from a copy that stands for it, never from one set aside, which may hold an older
	// version a disk added brought (adopted-pending, specs.md §15.10): those come after the others, each by position.
	var aside []string
	if f.Hash == nil {
		aside = AsideDisks(f, w.states)
	}
	slices.SortStableFunc(copies, func(a, b *catalog.CopyRow) int {
		return cmp.Compare(asideRank(aside, a), asideRank(aside, b))
	})
	var kept *keptRead
	var reading []string
	if end != nil {
		for _, cp := range copies {
			reading = append(reading, cp.Disk)
		}
		kept = end.keeper.take(f, reading, aside, readers)
	}
	// When the read began: this run's time, or that of the slice a read it goes on with began in.
	began := w.stamp
	if kept != nil {
		// The copy it was left in, should this slice not come to it.
		defer kept.close()
		began = kept.began
	}
	var read []copyHash
	var bad []*catalog.CopyRow
	for _, cp := range copies {
		// Read alone, a copy set aside would give its file no hash, and be read whole again at each pass for nothing
		// while the copies that stand for the file cannot be: it is read only beside one of them.
		if len(read) == 0 && slices.Contains(aside, cp.Disk) {
			break
		}
		reader := readers[cp.Disk]
		place := cp.Place(f)
		if reader == nil || reader.failed || reader.skip[f.ID] || atOrBelow(reader.notReached, place) || carriedOutOfReach(reader.report.FolderMoves, reader.notReached, place) {
			continue
		}
		var going *copyReading
		if kept != nil {
			if done, ok := kept.doneOn(cp.Disk); ok {
				read = append(read, copyHash{cp: cp, file: done.file, chunks: done.chunks, seen: done.seen})
				continue
			}
			if slices.Contains(kept.bad, cp.Disk) {
				bad = append(bad, cp)
				continue
			}
			if kept.cur != nil && kept.cur.disk == cp.Disk {
				going, kept.cur = kept.cur, nil
			}
		}
		if going == nil {
			begun, got, err := beginCopy(reader, place, cp)
			if err != nil {
				return false, err
			}
			if begun == nil {
				if got == copyUnreadable {
					bad = append(bad, cp)
				}
				continue
			}
			going = begun
		}
		hash, got, err := going.goOn(ctx, reader, place, cp, end)
		if err != nil {
			return false, err
		}
		switch got {
		case copyPaused:
			end.keeper.keep(f, reading, aside, read, bad, going, began)
			return true, nil
		case copyRead:
			read = append(read, hash)
		case copyUnreadable:
			bad = append(bad, cp)
		}
	}
	write := catalog.HashWrite{FileID: f.ID}
	for _, cp := range bad {
		if err := w.unreadable(ctx, f, cp, readers[cp.Disk].precision, &write); err != nil {
			return false, err
		}
	}
	if len(read) == 0 {
		if !write.Conflict {
			return false, nil
		}
		return false, w.addBegun(ctx, &write, alone, began)
	}
	reference := f.Hash
	if reference == nil {
		// The reference is the original's copy, when it was read, or the first read, which stands for the file; never a
		// copy set aside, which the catalog's original may be, chosen while no other copy was eligible.
		pick := &read[0]
		for i := range read {
			if read[i].cp.Disk == f.Original.String && !slices.Contains(aside, read[i].cp.Disk) {
				pick = &read[i]
			}
		}
		reference = pick.file[:]
		write.Hash, write.Chunks = reference, pick.chunks
	}
	for i := range read {
		switch {
		case bytes.Equal(read[i].file[:], reference):
			write.Verified = append(write.Verified, read[i].cp.Disk)
		case read[i].cp.VerifiedNS.Valid:
			// Whether this is a modification or corruption is for the scrub (specs.md §16). Until
			// then nothing may rely on it: prune counts verified copies as what stays.
			readers[read[i].cp.Disk].report.Changed = append(readers[read[i].cp.Disk].report.Changed, read[i].cp.Place(f))
			write.Unverified = append(write.Unverified, read[i].cp.Disk)
		default:
			write.Conflict = true
		}
	}
	return false, w.addBegun(ctx, &write, alone, began)
}

// asideRank sorts a copy set aside after the others.
func asideRank(aside []string, c *catalog.CopyRow) int {
	if slices.Contains(aside, c.Disk) {
		return 1
	}
	return 0
}

// beginCopy opens a copy to read it for its hashes, and looks at it before a byte of it is read. It gives no read
// for one that is not to be read, with copyNothing when that gives no hash to use: the name can no longer be reached,
// or cannot be opened, or the copy is no longer what its row says, or the disk stopped answering. Only a process that
// can open no more files is an error.
func beginCopy(reader *diskReader, path string, cp *catalog.CopyRow) (*copyReading, int, error) {
	file, err := fsx.OpenFileAt(reader.root, path)
	switch {
	case err == nil:
	case fsx.IsUnreadableName(err):
		reader.report.Unreadable = append(reader.report.Unreadable, path)
		return nil, copyNothing, nil
	case fsx.IsDiskLost(err):
		// An I/O error alone says that the disk cannot be relied on (invariant 4).
		reader.fail(err)
		return nil, copyNothing, nil
	case fsx.IsOutOfFiles(err):
		// Nothing else opens either, on this disk or another: the reading stops, and no disk is the worse for it.
		return nil, copyNothing, fmt.Errorf("read %q on %s: %w", path, reader.report.ID, err)
	default:
		// It refuses the account that asks, as EACCES, or its key is not loaded, ENOKEY: that says nothing of its
		// disk, whose other files are read. It stopped them, and each slice of the daemon stopped at it again, the
		// files after it never hashed, with nothing to say so (specs.md §15.10).
		slog.Warn("a file cannot be opened to read it: it stays without a hash", "disk", reader.report.ID, "path", path, "error", err)
		reader.report.Unreadable = append(reader.report.Unreadable, path)
		reader.report.Refused = append(reader.report.Refused, path)
		return nil, copyNothing, nil
	}
	before, err := file.Info()
	if err != nil {
		_ = file.Close()
		reader.fail(err)
		return nil, copyNothing, nil
	}
	// Before a byte of it is read: a copy that is no longer what its row says is the next pass's to look at, and a
	// file still being written would otherwise be read from end to end, each time, to be left aside.
	if !matchesRow(&before, cp) {
		_ = file.Close()
		reader.report.Changed = append(reader.report.Changed, path)
		return nil, copyNothing, nil
	}
	hasher, err := integrity.NewHasher(integrity.ChunkSize)
	if err != nil {
		_ = file.Close()
		return nil, copyNothing, fmt.Errorf("read %q on %s: %w", path, reader.report.ID, err)
	}
	return &copyReading{disk: reader.report.ID, place: path, file: file, before: before, hasher: hasher}, copyNothing, nil
}

// goOn reads the copy on, to its end, whose hashes it gives, the file closed; or, with end, to the end of the slice,
// which it says with copyPaused, the file left open for the next slice. It says copyNothing when the read gives no
// hash to use: the copy moved during the read, or the disk stopped answering; and copyUnreadable for a copy a part of
// which cannot be read on a disk that confirms, which is the copy's fault (invariant 4). Only a canceled context is
// an error.
func (r *copyReading) goOn(ctx context.Context, reader *diskReader, path string, cp *catalog.CopyRow, end *sliceEnd) (copyHash, int, error) {
	source := &copyReader{reader: reader, file: r.file, before: &r.before, path: path, off: r.off}
	paused, err := hashOn(ctx, source, r.hasher, end)
	r.off = source.off
	if paused {
		return copyHash{}, copyPaused, nil
	}
	// A file only read, whose close failing changes nothing that was read from it.
	defer func() { _ = r.file.Close() }()
	switch {
	case ctx.Err() != nil:
		return copyHash{}, copyNothing, fmt.Errorf("scan: %w", ctx.Err())
	case err != nil && source.unread == partBad:
		// The disk confirmed, twice: the read that fails is the copy's fault, and its disk's other files are read.
		slog.Warn("a copy cannot be read, on a disk that confirms", "disk", reader.report.ID, "path", path, "error", err)
		return copyHash{}, copyUnreadable, nil
	case err != nil && source.unread == partMoved:
		reader.report.Changed = append(reader.report.Changed, path)
		return copyHash{}, copyNothing, nil
	case err != nil:
		reader.fail(err)
		return copyHash{}, copyNothing, nil
	}
	after, err := r.file.Info()
	if err != nil {
		reader.fail(err)
		return copyHash{}, copyNothing, nil
	}
	reader.report.Hashed++
	if !sameVersion(&r.before, &after) {
		reader.report.Changed = append(reader.report.Changed, path)
		return copyHash{}, copyNothing, nil
	}
	sum, chunks := r.hasher.Sum()
	return copyHash{cp: cp, file: sum, chunks: chunks, seen: after}, copyRead, nil
}

// sameVersion compares two looks at one open file.
func sameVersion(a, b *fsx.Stat) bool {
	return a.Size == b.Size && a.Mtime == b.Mtime && a.Ctime == b.Ctime
}

// matchesRow says whether a copy is still what the walk of this scan recorded.
func matchesRow(st *fsx.Stat, cp *catalog.CopyRow) bool {
	mtime, err := solver.TimeNS(st.Mtime.Sec, st.Mtime.Nsec)
	if err != nil {
		return false
	}
	ctime, err := solver.TimeNS(st.Ctime.Sec, st.Ctime.Nsec)
	if err != nil {
		return false
	}
	return cp.Size.Valid && cp.Size.Int64 == st.Size &&
		cp.MtimeNS.Valid && cp.MtimeNS.Int64 == mtime &&
		cp.CtimeNS.Valid && cp.CtimeNS.Int64 == ctime
}
