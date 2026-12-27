package trash

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/rules"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/watch"
)

// The outcomes of a copy or an entry, besides those of solver.PruneOutcome (specs.md §17.3, §17.4).
const (
	OutcomeTrashed       = "trashed"
	OutcomeRestored      = "restored"
	OutcomeRenamed       = "renamed"
	OutcomeToRestore     = "to-restore"
	OutcomePurged        = "purged"
	OutcomeToPurge       = "to-purge"
	OutcomePathTaken     = "path-taken"
	OutcomeNameRefused   = "name-refused"
	OutcomeNameCollision = "name-collision"
	OutcomeIOError       = "io-error"
	// OutcomeNotACopy says that an entry holds the chunks a repair overwrote, which are never restored (specs.md §17).
	OutcomeNotACopy    = "not-a-copy"
	OutcomeChanged     = string(solver.PruneChanged)
	outcomeUnavailable = string(solver.PruneDiskUnavailable)
	// OutcomeDiskUnavailable says that a disk was not confirmed in this run.
	OutcomeDiskUnavailable = outcomeUnavailable
)

const reasonSurplus = "surplus"

// slot is what a session knows of one disk.
type slot struct {
	config *config.Disk // nil for a disk the configuration no longer lists
	state  solver.DiskState
	handle *ops.Disk
	tried  bool
	// precision is how finely the disk holds a time, as its row says (specs.md §9): 0 when no check read it.
	precision int64
	// markerSeen says that the disk's own marker was seen, as its row says, or this session saw it (specs.md §10).
	markerSeen bool
}

// Session is one run of a command that writes: it confirms each disk once, before it first reads or
// writes it, and resolves what a crash left (specs.md §10, §17.2). Without apply it writes nothing
// to a disk, and looks at them through what a mount check found.
type Session struct {
	db      *sql.DB
	config  *config.Config
	machine disks.Machine
	apply   bool
	// writes says that the session may write to the disks: false for one that only confirms them to read through
	// them, which then resolves nothing a crash left and cleans no tmp/ (specs.md §17.2).
	writes bool
	// began is the highest ids the catalog had given as the session opened: a link past its files is no link of this
	// run's (specs.md §9).
	began     catalog.Given
	now       int64
	retention time.Duration
	// newest is the newest time the catalog saw when the session opened, and behind whether the clock was earlier
	// then: the clock guard stands (specs.md §15.6).
	newest   int64
	behind   bool
	slots    map[string]*slot
	verdicts []disks.Verdict
	changed  bool
	lost     bool
	// reprised holds, by path, the restore this run's reprise finished: an entry from before it is
	// what it was asked for, and one from after it is not.
	reprised map[string]int64
	// repriseTrashed holds the operations whose copy reached the trash in this run's reprise.
	repriseTrashed map[int64]bool
	// emptied holds, by disk, the folders a copy left in this run through Atoll's own operation, and those a run stopped
	// before its end left, as the journal says (specs.md §17.5).
	emptied map[string]map[string]bool
	// tidying says that this run took in the folders earlier runs left, so that its look at them may be recorded, and
	// untidy that a folder of a disk it could not write to was left unlooked at, by any of its looks. journalRead is
	// the last operation up to which it read the journal for them.
	tidying, untidy bool
	journalRead     int64
	// full holds the disks that had no room for a move to their trash in this run (Full).
	full map[string]bool
}

// Open checks every disk and, when it is going to write, resolves what a crash left.
func Open(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, apply bool) (*Session, error) {
	return openSession(ctx, db, c, m, apply, apply, true)
}

// OpenUnrecorded opens a session that writes nothing, to no disk and not to the catalog: what its mount check finds
// of the disks, which every other session records, is only read by it. atoll scrub --dry-run is one, which takes no
// lock: it "reads, and records nothing" (specs.md §25).
func OpenUnrecorded(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine) (*Session, error) {
	return openSession(ctx, db, c, m, false, false, false)
}

// OpenToRead opens a session that confirms each disk it reads through, as one that writes does, and writes to none: it
// resolves nothing of what a crash left, and cleans no tmp/ (specs.md §17.2). A scrub that was not told --yes is one:
// it reads copies through confirmed handles, and records what it finds.
func OpenToRead(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine) (*Session, error) {
	return openSession(ctx, db, c, m, true, false, true)
}

// retentionOf reads [trash].retention.
func retentionOf(c *config.Config) (time.Duration, error) {
	text, _ := c.Effective()["trash.retention"].(string)
	retention, err := value.ParseDuration(text)
	if err != nil {
		return 0, fmt.Errorf("trash.retention: %w", err)
	}
	return retention, nil
}

// openSession is Open, with whether the session may write to the disks: only one that may runs the reprise; and
// whether it records what its mount check finds of the disks.
func openSession(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, apply, writes, records bool) (*Session, error) {
	s := &Session{
		db: db, config: c, machine: m, apply: apply, writes: writes, now: m.Now(), slots: map[string]*slot{},
		reprised: map[string]int64{}, repriseTrashed: map[int64]bool{}, emptied: map[string]map[string]bool{}, full: map[string]bool{},
	}
	retention, err := retentionOf(c)
	if err != nil {
		return nil, err
	}
	s.retention = retention
	if s.newest, s.behind, err = catalog.ClockBehind(ctx, db, s.now); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if s.began, err = catalog.IDsGiven(ctx, db); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	rows, err := s.checkDisks(ctx, records)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		s.slots[rows[i].ID] = &slot{state: solver.DiskState(rows[i].State), precision: rows[i].TimePrecisionNS, markerSeen: rows[i].MarkerSeen}
	}
	for i := range c.Disks {
		if sl := s.slots[c.Disks[i].ID]; sl != nil {
			sl.config = &c.Disks[i]
		}
	}
	if writes {
		if err := s.recoverAll(ctx); err != nil {
			s.Close()
			return nil, err
		}
		if apply {
			if err := s.leftByEarlierRuns(ctx); err != nil {
				s.Close()
				return nil, err
			}
		}
	}
	return s, nil
}

// checkDisks runs the session's mount check, and gives every disk's row after it: as the check recorded it, or, for a
// session that records nothing, as it would have.
func (s *Session) checkDisks(ctx context.Context, records bool) ([]catalog.Disk, error) {
	if !records {
		verdicts, rows, err := watch.CheckUnrecorded(ctx, s.db, s.config, s.machine, s.now)
		if err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		s.verdicts = verdicts
		return rows, nil
	}
	verdicts, err := watch.CheckDisks(ctx, s.db, s.config, s.machine, s.now)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	s.verdicts = verdicts
	rows, err := catalog.Disks(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	return rows, nil
}

// VerdictOf says what the mount check found of a disk of the configuration, by its order there, and what a
// confirmation in this session made of its marker since: readonly, other-marker or no-marker (specs.md §10).
func (s *Session) VerdictOf(i int) disks.Verdict {
	return s.verdicts[i]
}

// setVerdict records what a confirmation made of a disk's marker, for VerdictOf.
func (s *Session) setVerdict(id string, v disks.Verdict) {
	for i := range s.config.Disks {
		if s.config.Disks[i].ID == id && i < len(s.verdicts) {
			s.verdicts[i] = v
		}
	}
}

// Readable says whether a disk can still be looked at in this session.
func (s *Session) Readable(id string) bool {
	sl := s.slots[id]
	return sl != nil && readable(sl.state)
}

// Away says whether a disk cannot be looked at in this session and may be again: missing, as its row says or as this
// session found it. A disk failed or retired is out of the pool for good, and is not away.
func (s *Session) Away(id string) bool {
	sl := s.slots[id]
	return sl != nil && sl.state == solver.DiskMissing
}

// Writable says whether a disk can still be written to in this session.
func (s *Session) Writable(id string) bool {
	return s.writable(id)
}

// TimePrecision says how finely a disk holds a time (specs.md §9), 0 when nothing read it.
func (s *Session) TimePrecision(id string) int64 {
	if sl := s.slots[id]; sl != nil {
		return sl.precision
	}
	return 0
}

// MountOwner says whether a disk of the configuration gives every file the owner and the mode of its mount, as its
// mount check found it (specs.md §15.4).
func (s *Session) MountOwner(id string) bool {
	for i := range s.config.Disks {
		if s.config.Disks[i].ID == id && i < len(s.verdicts) {
			return s.verdicts[i].MountOwner
		}
	}
	return false
}

// LeavesWildcards says whether a disk of the configuration leaves its copies at a wildcard name as they are, as its
// mount check found it: one of the type ntfs, which cannot move or remove such a name without setting its volume
// read-only (specs.md §15.8). Such a copy is never moved, written to or sent to the trash; it may be read.
func (s *Session) LeavesWildcards(id string) bool {
	for i := range s.config.Disks {
		if s.config.Disks[i].ID == id && i < len(s.verdicts) {
			return s.verdicts[i].LeavesWildcards
		}
	}
	return false
}

// Opened says that this session opened a handle on a disk, to read or write it: the disk is awake.
func (s *Session) Opened(id string) bool {
	sl := s.slots[id]
	return sl != nil && sl.handle != nil
}

// Handle gives a handle on a disk, confirmed if this session writes, and nil when it cannot be reached.
func (s *Session) Handle(ctx context.Context, id string) (*ops.Disk, error) {
	return s.open(ctx, id)
}

// Confirms says whether a disk still confirms, once a read of one of its copies failed: a mount check, a read of its
// head past the page cache, and the mount path still leading to the handle the session reads through (specs.md §10).
// A disk that does is there, and the read that failed is its copy's fault (§16). One that does not is lost, as a
// disk that fails always was, and Confirms records it.
func (s *Session) Confirms(ctx context.Context, id string, why error) (bool, error) {
	confirmed, cause := s.StillConfirms(id, why)
	if cause != nil {
		return false, s.lose(ctx, id, cause)
	}
	return confirmed, nil
}

// StillConfirms asks what Confirms asks, and records nothing: a disk that no longer confirms comes with why it does
// not, for whoever shares the session to lose it once nothing under way uses its handle (specs.md §14). A disk the
// session holds no handle on confirms nothing, and has nothing to lose.
func (s *Session) StillConfirms(id string, why error) (bool, error) {
	sl := s.slots[id]
	if sl == nil || sl.config == nil || sl.handle == nil {
		return false, nil
	}
	verdict := disks.Confirm(s.machine, sl.config)
	if verdict.State == disks.Missing {
		return false, fmt.Errorf("%w: after a read that failed, %s: %s", why, verdict.Reason, verdict.Message)
	}
	if err := sl.handle.Verify(); err != nil {
		return false, err //nolint:wrapcheck // ops says what the handle found
	}
	return true, nil
}

// Lose records that a disk cannot be relied on any more.
func (s *Session) Lose(ctx context.Context, id string, why error) error {
	return s.lose(ctx, id, why)
}

// MarkMissing says that a look found a disk missing.
func (s *Session) MarkMissing(ctx context.Context, id string) error {
	sl := s.slots[id]
	if sl == nil {
		return nil
	}
	sl.state = solver.DiskMissing
	sl.tried = true
	if sl.handle != nil {
		sl.handle.Close()
		sl.handle = nil
	}
	if !s.apply {
		return nil
	}
	if err := catalog.SetDiskState(ctx, s.db, id, string(disks.Missing)); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// MarkChanged says that something moved, so that each file is worked out again.
func (s *Session) MarkChanged() {
	s.changed = true
}

// Changed says that something this session did, or was told of, may have changed the state of a file.
func (s *Session) Changed() bool {
	return s.changed
}

// Lost says that a disk could not be relied on, or an operation stayed planned, in this run.
func (s *Session) Lost() bool {
	return s.lost
}

// Settle works out the original, policy and state of each file, whatever happened.
func (s *Session) Settle(ctx context.Context) error {
	if err := watch.Settle(ctx, s.db, s.config, s.now, s.LeavesWildcards); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// Close lets go of the disks.
func (s *Session) Close() {
	for _, sl := range s.slots {
		if sl.handle != nil {
			sl.handle.Close()
			sl.handle = nil
		}
	}
}

func (s *Session) recoverAll(ctx context.Context) error {
	planned, err := catalog.PlannedOps(ctx, s.db)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	seen := map[string]bool{}
	for i := range planned {
		id := planned[i].Disk
		if seen[id] {
			continue
		}
		seen[id] = true
		if !s.writable(id) {
			// It waits for that disk, and stays planned, which the exit code says (specs.md §17.2).
			s.lost = true
			continue
		}
		handle, err := s.open(ctx, id)
		if err != nil {
			return err
		}
		if handle == nil || !s.writable(id) {
			s.lost = true
			continue
		}
		recovered, err := handle.Recover(ctx, s.db, planned, s.now, s.retention)
		s.changed = s.changed || recovered.Finished
		if !errors.Is(err, ops.ErrDiskLost) && !errors.Is(err, context.Canceled) {
			if err := catalog.SetNamesDisagree(ctx, s.db, id, recovered.Disagree); err != nil {
				return fmt.Errorf("catalog: %w", err)
			}
		}
		for _, r := range recovered.Restored {
			s.reprised[r.Path] = max(s.reprised[r.Path], r.Op)
		}
		for _, op := range recovered.Trashed {
			s.repriseTrashed[op] = true
		}
		switch {
		case errors.Is(err, ops.ErrDiskLost):
			if err := s.lose(ctx, id, err); err != nil {
				return err
			}
			continue
		case errors.Is(err, context.Canceled):
			return fmt.Errorf("%w", err)
		case err != nil:
			s.lost = true
		}
		// The reprise of a repair that could not read a chunk of its copy: the copy's fault while the disk confirms, which
		// is written to as before, and the repair resolved from what the other chunks hold; the disk's otherwise
		// (invariant 4, specs.md §16.1). A sector that cannot be read kept the repair planned for good (flaw 34).
		if len(recovered.Unreadable) > 0 {
			confirmed, cerr := s.Confirms(ctx, id, recovered.Unreadable[0].Err)
			if cerr != nil {
				return cerr
			}
			if !confirmed {
				s.lost = true
				continue
			}
			if err := s.resolveUnreadable(ctx, handle, recovered.Unreadable); err != nil {
				return err
			}
		}
		// What the reprise resolved keeps its parts no more: tmp/ is cleaned after it, as it was when the disk was
		// opened for what earlier runs had resolved (specs.md §14.2).
		if s.writable(id) {
			if err := s.cleanTmp(ctx, id, handle); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolveUnreadable resolves the repairs a reprise left planned for a chunk that cannot be read, once their disk confirmed:
// one that cannot be resolved still stays planned, which the session says.
func (s *Session) resolveUnreadable(ctx context.Context, handle *ops.Disk, list []ops.UnreadableRepair) error {
	for i := range list {
		finished, err := handle.ResolveRepairConfirmed(ctx, s.db, &list[i].Op, s.now, "", false)
		switch {
		case errors.Is(err, ops.ErrDiskLost):
			return s.lose(ctx, handle.ID, err)
		case err != nil:
			slog.Warn("an operation stays planned", "disk", handle.ID, "op", list[i].Op.ID, "error", err)
			s.lost = true
		default:
			s.changed = s.changed || finished
		}
	}
	return nil
}

// open gives a handle on a disk, and nil when it cannot be reached. Going to write, it confirms the
// disk, once: the handle first, so that what is confirmed is what the handle leads to, and an
// unmount in between cannot pass an empty mount point as the disk (specs.md §10).
func (s *Session) open(ctx context.Context, id string) (*ops.Disk, error) {
	sl := s.slots[id]
	if sl == nil {
		return nil, nil //nolint:nilnil // a disk nothing knows is one that cannot be reached
	}
	if sl.tried {
		return sl.handle, nil
	}
	sl.tried = true
	if sl.config == nil || !readable(sl.state) {
		return nil, nil //nolint:nilnil // likewise
	}
	handle, err := ops.Open(s.machine, sl.config, sl.precision)
	if err != nil {
		return nil, s.lose(ctx, id, err)
	}
	handle.LeaveWhatIsPutBy(func(path, fileKey string) bool {
		put, err := catalog.ViewPutAt(ctx, s.db, id, path, fileKey)
		if err != nil {
			slog.Warn("a file found at the new name of a rename stays there", "disk", id, "path", path, "error", err)
		}
		return put || err != nil
	})
	if s.apply {
		verdict := disks.Confirm(s.machine, sl.config)
		if verdict.State == disks.Missing {
			handle.Close()
			return nil, s.lose(ctx, id, fmt.Errorf("%s: %s", verdict.Reason, verdict.Message))
		}
		// A disk whose marker names another pool, disk or filesystem, or whose own marker seen before is gone, is
		// written to no more; its own marker is recorded seen, once the handle is held to the disk (specs.md §10).
		own := false
		text, found, err := handle.ReadMarker()
		switch marker := disks.MarkerSeenOf(text, found, err); marker.File {
		case disks.MarkerIOError, disks.MarkerUnreadable:
			// What the handle then says of the disk decides.
			slog.Warn("the marker of a disk could not be read", "disk", id, "error", err)
		case disks.MarkerAbsent, disks.MarkerFile, disks.MarkerNotAFile:
			before := verdict
			if verdict, own = disks.JudgeMarker(verdict, marker, sl.markerSeen, s.config.PoolID, sl.config); verdict.State != before.State {
				slog.Warn("a disk is written to no more", "disk", id, "state", verdict.State, "reason", verdict.Reason, "message", verdict.Message)
				s.setVerdict(id, verdict)
			}
		}
		// A disk whose own marker went is not that disk: nothing it holds counts, as for another identifier (§10).
		if verdict.State == disks.Missing {
			handle.Close()
			return nil, s.lose(ctx, id, fmt.Errorf("%s: %s", verdict.Reason, verdict.Message))
		}
		if err := handle.Verify(); err != nil {
			handle.Close()
			return nil, s.lose(ctx, id, err)
		}
		if own && !sl.markerSeen {
			if err := catalog.SetMarkerSeen(ctx, s.db, id, sl.config.UUID, s.now); err != nil {
				handle.Close()
				return nil, fmt.Errorf("catalog: %w", err)
			}
			sl.markerSeen = true
		}
		if state := heldState(sl.config, solver.DiskState(verdict.State)); state != sl.state {
			sl.state = state
			if err := catalog.SetDiskState(ctx, s.db, id, string(verdict.State)); err != nil {
				handle.Close()
				return nil, fmt.Errorf("catalog: %w", err)
			}
		}
		if s.writes && s.writable(id) {
			// Before anything is journaled there, and before tmp/ is read, whose names move the operations' counter: a
			// catalog older than what the disk holds writes nothing more (specs.md §9).
			if err := s.olderThan(ctx, id); err != nil {
				handle.Close()
				return nil, err
			}
			if !readable(sl.state) {
				handle.Close()
				return nil, nil //nolint:nilnil // a disk lost is one that cannot be reached
			}
			if err := s.cleanTmp(ctx, id, handle); err != nil {
				handle.Close()
				return nil, err
			}
			// A disk that failed there is lost, and whoever asked gets no handle on it, as for one that does not
			// confirm: the session writes to it no more (specs.md §17.1).
			if !readable(sl.state) {
				handle.Close()
				return nil, nil //nolint:nilnil // a disk lost is one that cannot be reached
			}
		}
	}
	sl.handle = handle
	return handle, nil
}

// olderThan refuses a disk that names an operation or a file past those the catalog ever gave, the files as the
// session opened: the catalog is older than what that disk holds, and the run writes nothing more (specs.md §9). A
// disk whose names cannot be read is lost: nothing says what it names. A catalog that cannot be read is the run's
// failure, never the disk's.
func (s *Session) olderThan(ctx context.Context, id string) error {
	err := watch.CatalogOlder(ctx, s.db, s.machine, s.slots[id].config, &s.began)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrNamesUnread):
		return s.lose(ctx, id, err)
	}
	return fmt.Errorf("%w", err)
}

// Began gives the highest ids the catalog had given as the session opened (specs.md §9).
func (s *Session) Began() *catalog.Given {
	return &s.began
}

// cleanTmp removes what copies done or undone left in the disk's tmp/, now that a command that writes has
// it open, so that no disk is woken for this alone (specs.md §14.2). A disk that fails there is lost; any
// other failure leaves the parts for the next time.
func (s *Session) cleanTmp(ctx context.Context, id string, handle *ops.Disk) error {
	// What tmp/ holds first, nearly always nothing: the journal is only read for that.
	names, err := handle.TmpNames()
	switch {
	case errors.Is(err, ops.ErrDiskLost):
		return s.lose(ctx, id, err)
	case err != nil:
		slog.Warn("parts stay in tmp/", "disk", id, "error", err)
		return nil
	case len(names) == 0:
		return nil
	}
	// A name an old catalog's operation left there, its disk missing when a new catalog was made, as the copy a swap
	// through tmp/ leaves while neither of its names is free: the operations start past it before any is journaled on
	// this disk, so that none meets it, nor takes it for a part of its own (the maintainer, 2026-12-01; specs.md §9).
	if highest := highestPart(names); highest > 0 {
		if err := catalog.StartOpsAfter(ctx, s.db, highest); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
	}
	named, err := catalog.PartStates(ctx, s.db, id, names)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	if len(named) == 0 {
		return nil
	}
	keep, err := catalog.PartsInUse(ctx, s.db, id)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	switch err := handle.CleanTmp(named, keep); {
	case errors.Is(err, ops.ErrDiskLost):
		return s.lose(ctx, id, err)
	case err != nil:
		slog.Warn("parts stay in tmp/", "disk", id, "error", err)
	}
	return nil
}

// highestPart gives the highest operation id the names of a tmp/ give, those past catalog.MaxNamedID left out, as a
// name moves no counter past it, and 0 when none gives one.
func highestPart(names []string) int64 {
	highest := int64(0)
	for _, name := range names {
		if id, _, _, ok := layout.PartOp(name); ok && id <= catalog.MaxNamedID {
			highest = max(highest, id)
		}
	}
	return highest
}

// heldState is the state of a disk whose mount check gave state: a disk the configuration marks draining stays
// draining while it can be read and written (specs.md §9, §18). One mounted read-only is readonly, and its
// evacuation waits.
func heldState(d *config.Disk, state solver.DiskState) solver.DiskState {
	if d.State == config.DiskDraining && (state == solver.DiskOnline || state == solver.DiskStandby) {
		return solver.DiskDraining
	}
	return state
}

// readable and writable take a draining disk in: its copies are the sources that evacuate it, and it stays in step
// with the others until it leaves (specs.md §18). The plan never makes a copy on it.
func readable(state solver.DiskState) bool {
	return state == solver.DiskOnline || state == solver.DiskStandby || state == solver.DiskReadOnly || state == solver.DiskDraining
}

func (s *Session) writable(id string) bool {
	sl := s.slots[id]
	return sl != nil && (sl.state == solver.DiskOnline || sl.state == solver.DiskStandby || sl.state == solver.DiskDraining)
}

// takesRestore says whether a disk takes what a restore puts back: online or in standby. A draining disk is written
// to, so that it stays in step until it leaves, and is a target for nothing all the same: its entries go to another
// disk, by --to, which reads its trash (specs.md §17.4, §18).
func (s *Session) takesRestore(id string) bool {
	sl := s.slots[id]
	return sl != nil && (sl.state == solver.DiskOnline || sl.state == solver.DiskStandby)
}

// lose records that a disk cannot be relied on any more, and what ran on it is over.
func (s *Session) lose(ctx context.Context, id string, why error) error {
	slog.Warn("a disk cannot be relied on", "disk", id, "error", why)
	sl := s.slots[id]
	sl.state = solver.DiskMissing
	sl.tried = true
	s.lost = true
	if sl.handle != nil {
		sl.handle.Close()
		sl.handle = nil
	}
	if !s.apply {
		return nil
	}
	if err := catalog.SetDiskState(ctx, s.db, id, string(disks.Missing)); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// Finish works out the original, policy and state of each file again, if anything moved.
func (s *Session) Finish(ctx context.Context) error {
	if err := s.RemoveEmptied(ctx); err != nil {
		return err
	}
	if !s.changed {
		return nil
	}
	if err := watch.Settle(ctx, s.db, s.config, s.now, s.LeavesWildcards); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// Summary says how a command went.
type Summary struct {
	Applied bool
	Bytes   int64
	// ClockHeld counts, for a purge, the entries that would have gone, and stay as the clock guard stands (specs.md
	// §15.6).
	ClockHeld int
	// ToDo counts what it would have done, had it been allowed to write.
	ToDo int
	// Stayed counts what stayed where it is.
	Stayed int
	// DiskLost says that a disk could not be relied on, or an operation stayed planned, in this run,
	// whatever else is listed.
	DiskLost bool
	// Full lists, for a purge, the disks whose trash still holds more than trash.max_size of their capacity, by id
	// in byte order.
	Full []string
}

// PruneItem is the outcome of one surplus copy.
type PruneItem struct {
	Path    string
	Disk    string
	Size    int64
	Outcome string
}

// Prune moves the surplus copies to the trash (specs.md §17.3), and gives each outcome to each, by
// path in byte order, then by position.
func (s *Session) Prune(ctx context.Context, each func(*PruneItem) error) (*Summary, error) {
	summary := &Summary{Applied: s.apply}
	position, err := s.positions(ctx)
	if err != nil {
		return nil, err
	}
	reader := catalog.NewFileReader(s.db)
	for {
		page, err := reader.Next(ctx)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			if err := s.RemoveEmptied(ctx); err != nil {
				return nil, err
			}
			summary.DiskLost = s.lost
			return summary, nil
		}
		for i := range page {
			if err := s.pruneFile(ctx, &page[i], position, summary, each); err != nil {
				return nil, err
			}
		}
	}
}

func (s *Session) positions(ctx context.Context) (map[string]int, error) {
	rows, err := catalog.Disks(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	out := make(map[string]int, len(rows))
	for i := range rows {
		out[rows[i].ID] = rows[i].Position
	}
	return out, nil
}

func hasSurplus(f *catalog.FileRow) bool {
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return c.State == string(solver.CopySurplus) })
}

// wantedReplicas is the larger of what the last scan recorded and what the configuration says now,
// so that a copy now wanted does not go on the strength of an old mark (specs.md §17.3).
func (s *Session) wantedReplicas(f *catalog.FileRow) int {
	size := f.Size
	policy := s.config.Policy(f.Path, &size)
	if policy.Action != rules.Ignore && policy.Replicas > f.ReplicasTarget {
		return policy.Replicas
	}
	return f.ReplicasTarget
}

// decidePrune says what becomes of each surplus copy of a file, by position, from a look at each of its copies now
// (specs.md §17.3). It puts the file's copies in the order of their disks.
func (s *Session) decidePrune(ctx context.Context, f *catalog.FileRow, position map[string]int) ([]solver.PruneResult, error) {
	slices.SortFunc(f.Copies, func(a, b catalog.CopyRow) int { return cmp.Compare(position[a.Disk], position[b.Disk]) })
	if err := s.refreshCtimes(ctx, f); err != nil {
		return nil, err
	}
	input := solver.PruneInput{State: solver.State(f.State), Replicas: s.wantedReplicas(f), HasHash: f.Hash != nil}
	for i := range f.Copies {
		c := &f.Copies[i]
		unchanged, err := s.unchanged(ctx, f.Path, c)
		if err != nil {
			return nil, err
		}
		state := solver.DiskMissing
		if sl := s.slots[c.Disk]; sl != nil {
			state = sl.state
		}
		input.Copies = append(input.Copies, solver.PruneCopy{
			Disk: c.Disk, Position: position[c.Disk], State: solver.CopyState(c.State), CreatedBy: c.CreatedBy,
			DiskState: state, Verified: c.VerifiedNS.Valid, Unchanged: unchanged,
		})
	}
	results, err := solver.DecidePrune(input)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", f.Path, err)
	}
	return results, nil
}

// Retire sends the surplus copy a file has on one disk to the trash, for a reason of the caller's, when atoll prune
// would send it and only then (specs.md §13.3, §17.3): the copies that stay, ok, unchanged and on a disk that can be
// read, reach the file's level without it, each verified, and the file is neither in conflict nor corrupt. A copy still
// to make is none of those, whatever the plan keeps it for. It says what became of the copy: trashed; to-trash in a
// run that may not write; why it stays; and nothing when the file has no surplus copy there.
func (s *Session) Retire(ctx context.Context, f *catalog.FileRow, disk, reason string) (string, error) {
	position, err := s.positions(ctx)
	if err != nil {
		return "", err
	}
	results, err := s.decidePrune(ctx, f, position)
	if err != nil {
		return "", err
	}
	for _, r := range results {
		if r.Disk != disk {
			continue
		}
		if r.Outcome == solver.PruneToTrash && s.apply {
			return s.Send(ctx, f, copyOn(f, disk), reason)
		}
		return string(r.Outcome), nil
	}
	return "", nil
}

func (s *Session) pruneFile(ctx context.Context, f *catalog.FileRow, position map[string]int, summary *Summary, each func(*PruneItem) error) error {
	if !hasSurplus(f) {
		return nil
	}
	results, err := s.decidePrune(ctx, f, position)
	if err != nil {
		return err
	}
	for _, r := range results {
		c := copyOn(f, r.Disk)
		outcome := string(r.Outcome)
		if r.Outcome == solver.PruneToTrash && s.apply {
			if outcome, err = s.Send(ctx, f, c, reasonSurplus); err != nil {
				return err
			}
		}
		switch outcome {
		case string(solver.PruneToTrash):
			summary.ToDo++
			summary.Bytes += c.Size.Int64
		case OutcomeTrashed:
			summary.Bytes += c.Size.Int64
		default:
			summary.Stayed++
		}
		if err := each(&PruneItem{Path: f.Path, Disk: c.Disk, Size: c.Size.Int64, Outcome: outcome}); err != nil {
			return fmt.Errorf("%w", err)
		}
	}
	return nil
}

// refreshCtimes reads again what the copies of a file record, once this run has moved anything: this
// page was read before that, and a move changes the change time of every name of a file (specs.md
// §17.1), which must not read as a change of the others.
func (s *Session) refreshCtimes(ctx context.Context, f *catalog.FileRow) error {
	if !s.changed {
		return nil
	}
	ctimes, err := catalog.CopyCtimes(ctx, s.db, f.ID)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	for i := range f.Copies {
		if ctime, ok := ctimes[f.Copies[i].Disk]; ok {
			f.Copies[i].CtimeNS = ctime
		}
	}
	return nil
}

func copyOn(f *catalog.FileRow, disk string) *catalog.CopyRow {
	at := slices.IndexFunc(f.Copies, func(c catalog.CopyRow) bool { return c.Disk == disk })
	return &f.Copies[at]
}

// unchanged looks at a copy, and says whether it is what its row says. A copy that cannot be looked
// at is not, as nothing can be said of it.
func (s *Session) unchanged(ctx context.Context, path string, c *catalog.CopyRow) (bool, error) {
	if c.OldPath != nil {
		// It has not followed a rename yet: it waits for that (specs.md §17.3).
		return false, nil
	}
	handle, err := s.open(ctx, c.Disk)
	if err != nil || handle == nil {
		return false, err
	}
	st, there, err := handle.StatRoot(path)
	if err != nil {
		if errors.Is(err, ops.ErrDiskLost) {
			return false, s.lose(ctx, c.Disk, err)
		}
		slog.Warn("a copy cannot be looked at", "disk", c.Disk, "error", err)
		return false, nil
	}
	if !there || st.Kind != fsx.KindFile {
		return false, nil
	}
	found, err := watch.FileFrom(path, &st)
	if err != nil {
		slog.Warn("a copy cannot be looked at", "disk", c.Disk, "error", err)
		return false, nil
	}
	return watch.Unchanged(&found, &catalog.KnownCopy{Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, FileKey: c.FileKey}), nil
}

// Send sends one copy to the trash, and says what became of it (specs.md §17.1).
func (s *Session) Send(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow, reason string) (string, error) {
	outcome, _, err := s.send(ctx, f, c, reason)
	return outcome, err
}

// Transfer removes a file's copy on a cache disk, once the data disks hold it (specs.md §19): it goes to that disk's
// trash as surplus, a move checked against its row, so that a file just written there is never the one sent, then is
// purged from there at once, which gives its space back. It says what became of the copy, as Send does: trashed once
// it left its place, purged or not. One the purge leaves stays in the trash, which its retention or trash.max_size
// empties.
func (s *Session) Transfer(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow) (string, error) {
	outcome, op, err := s.sendFor(ctx, f, c, reasonSurplus, true, false)
	if err != nil || outcome != OutcomeTrashed || op == nil {
		return outcome, err
	}
	e, found, err := catalog.TrashEntryOfOp(ctx, s.db, op.Path, op.ID)
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	if !found {
		return outcome, nil
	}
	// Right before the purge, the copies on the data disks the transfer leans on are looked at: the catalog's word that
	// they hold the file may be the whole pass old. One that is no longer what its row says, or that cannot be looked
	// at, undoes the transfer's purge: nothing is purged, the copy stays in the cache's trash, and the next pass decides
	// from what the data disks hold (specs.md §19; conformance/models/README.md, flaw 8, the maintainer's remedy).
	held, err := s.dataCopiesHold(ctx, f.ID, c.Disk)
	if err != nil {
		return "", err
	}
	if !held {
		slog.Warn("a copy the SSD cache sent stays in its trash: the copies on the data disks are no longer what the catalog says",
			"disk", e.Disk, "path", e.Path)
		return OutcomeChanged, nil
	}
	purged, err := s.purgeEntry(ctx, &e)
	if err != nil {
		return "", err
	}
	if purged != OutcomePurged {
		slog.Warn("a copy the SSD cache sent stays in its trash", "disk", e.Disk, "path", e.Path, "outcome", purged)
	}
	return outcome, nil
}

// dataCopiesHold says whether every copy of a file on a data disk the catalog calls ok is what its row says, as a look
// finds it now, and whether there is one that stands for the file: what a transfer leans on before its purge. A copy a
// disk added may have brought, a user copy first seen after its file and never verified, may hold an older version
// (adopted-pending, the maintainer's remedy of 2026-12-08 for flaw 65 of conformance/models/README.md; specs.md §7): it
// is looked at, and never holds the file alone. It is set aside while the copy on the cache holds the file, and the
// copy's row is gone by now, so that whether it is set aside can no longer tell. A disk that fails the look is lost
// (invariant 4), and says the copy does not hold.
func (s *Session) dataCopiesHold(ctx context.Context, fileID int64, cacheDisk string) (bool, error) {
	f, err := catalog.FileByID(ctx, s.db, fileID)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	if f == nil {
		return false, nil
	}
	held := 0
	for i := range f.Copies {
		c := &f.Copies[i]
		sl := s.slots[c.Disk]
		if c.Disk == cacheDisk || c.State != string(solver.CopyOK) || sl == nil || sl.config == nil || sl.config.Role == solver.RoleCache {
			continue
		}
		same, err := s.unchanged(ctx, f.Path, c)
		if err != nil || !same {
			return false, err
		}
		adopted := solver.AsideCopy{State: solver.CopyState(c.State), CreatedBy: c.CreatedBy, FirstSeenNS: c.FirstSeenNS, Verified: c.VerifiedNS.Valid}
		if !solver.Adopted(&adopted, f.FirstSeenNS) {
			held++
		}
	}
	return held > 0, nil
}

// OutcomeViewHolds says that an operation of the view no pass has taken in touches the path of a copy the transfer
// would move, as its journal's transaction read it: the transfer waits, as for one the pass read before it (specs.md
// §19, §21.2; conformance/models/README.md, flaw 10). No line says it.
const OutcomeViewHolds = "view-holds"

// send is Send, which also gives the operation that moved the copy, when one did.
func (s *Session) send(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow, reason string) (string, *ops.Op, error) {
	return s.sendFor(ctx, f, c, reason, false, false)
}

// sendFor is send, which with viewFree waits while an operation of the view no pass has taken in touches the copy's
// path, and with heldFree while the view holds a write open or runs an operation unfinished there, each read in the
// transaction that journals the move: OutcomeViewHolds, nothing journaled.
func (s *Session) sendFor(ctx context.Context, f *catalog.FileRow, c *catalog.CopyRow, reason string, viewFree, heldFree bool) (string, *ops.Op, error) {
	place := c.Place(f)
	// A disk that may only be read is never written to, whoever asks (specs.md §10): its trash is on it.
	if !s.writable(c.Disk) {
		return outcomeUnavailable, nil, nil
	}
	handle, err := s.open(ctx, c.Disk)
	if err != nil {
		return "", nil, err
	}
	if handle == nil {
		return outcomeUnavailable, nil, nil
	}
	// A name its disk leaves as it is, at a wildcard character on the type ntfs, never moves: refused before anything
	// is journaled or asked of the disk (specs.md §15.8).
	if handle.Leaves(place) {
		return OutcomeNameRefused, nil, nil
	}
	// A stale copy holds a version that came before the file's hash, whatever sends it, a deletion of its file included
	// (specs.md §15.4; flaw 61 of conformance/models/README.md, stale-goes), and a corrupt one holds none.
	hash := f.Hash
	if !c.VerifiedNS.Valid || reason == catalog.ReasonOverwritten || reason == catalog.ReasonQuarantined || reason == catalog.ReasonRepaired || c.State == string(solver.CopyStale) {
		hash = nil
	}
	op, err := catalog.BeginTrash(ctx, s.db, &catalog.TrashStart{
		Disk: c.Disk, Path: place, FileKey: c.FileKey.String, Size: c.Size, MtimeNS: c.MtimeNS, Hash: hash, Reason: reason,
		NowNS: s.now, ExpiresNS: ops.AddRetention(s.now, s.retention), ViewFree: viewFree, HeldFree: heldFree,
	})
	if errors.Is(err, catalog.ErrViewHolds) {
		return OutcomeViewHolds, nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("catalog: %w", err)
	}
	s.machine.Checkpoint("journaled")
	moved, moveErr := handle.ToTrash(op, &catalog.KnownCopy{Path: place, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, FileKey: c.FileKey})
	if moveErr == nil {
		if err := catalog.FinishTrash(ctx, s.db, op, nil, moved.Links()); err != nil {
			return "", nil, fmt.Errorf("catalog: %w", err)
		}
		s.changed = true
		s.Left(c.Disk, place)
		return OutcomeTrashed, op, nil
	}
	if fsx.IsNoRoom(moveErr) {
		s.full[c.Disk] = true
	}
	outcome, err := s.afterFailedMove(ctx, handle, op, moveErr)
	return outcome, op, err
}

// Full says that a disk had no room for a move to its trash in this run, as each takes a folder there: what else would
// go to its trash would be journaled and undone for nothing, at every pass until room comes back (specs.md §17.1).
func (s *Session) Full(id string) bool {
	return s.full[id]
}

// AfterFailedMove is afterFailedMove for what else moves things.
func (s *Session) AfterFailedMove(ctx context.Context, handle *ops.Disk, op *ops.Op, moveErr error) (string, error) {
	return s.afterFailedMove(ctx, handle, op, moveErr)
}

// afterFailedMove resolves an operation whose move failed by looking at what is there, as a reprise
// does, and says what to report (specs.md §17.1).
func (s *Session) afterFailedMove(ctx context.Context, handle *ops.Disk, op *ops.Op, moveErr error) (string, error) {
	slog.Warn("a move did not happen", "disk", op.Disk, "op", op.ID, "error", moveErr)
	switch {
	case errors.Is(moveErr, ops.ErrDiskLost):
		return OutcomeIOError, s.lose(ctx, op.Disk, moveErr)
	case errors.Is(moveErr, ops.ErrOtherMount):
		// Refused before anything moved, and no look can go through it.
		if err := handle.Undo(ctx, s.db, op, false, s.now); err != nil {
			return "", fmt.Errorf("%w", err)
		}
		return failedOutcome(op, moveErr), nil
	}
	finished, err := handle.ResolveNow(ctx, s.db, op, s.now, s.retention)
	if err != nil {
		if errors.Is(err, ops.ErrDiskLost) {
			return OutcomeIOError, s.lose(ctx, op.Disk, err)
		}
		slog.Warn("an operation stays planned", "disk", op.Disk, "op", op.ID, "error", err)
		s.lost = true
		return OutcomeIOError, nil
	}
	if finished {
		s.changed = true
		switch op.Kind {
		case catalog.OpRestore:
			return OutcomeRestored, nil
		case catalog.OpRename:
			return OutcomeRenamed, nil
		}
		return OutcomeTrashed, nil
	}
	return failedOutcome(op, moveErr), nil
}

// failedOutcome says what became of an operation that did not happen. A path taken is a restore's
// outcome: the place of a copy in the trash holds nothing of the user's that they could act on. A name that collides on
// an NTFS disk, found right before the move, is a restore's name-collision, as one the catalog knows (specs.md §15.7).
func failedOutcome(op *ops.Op, moveErr error) string {
	switch {
	case errors.Is(moveErr, ops.ErrNameCollides) && op.Kind == catalog.OpRestore:
		return OutcomeNameCollision
	case errors.Is(moveErr, ops.ErrNameRefused):
		return OutcomeNameRefused
	case errors.Is(moveErr, ops.ErrPathTaken) && (op.Kind == catalog.OpRestore || op.Kind == catalog.OpRename):
		return OutcomePathTaken
	case errors.Is(moveErr, ops.ErrGone):
		return OutcomeChanged
	default:
		return OutcomeIOError
	}
}

// EntryItem is the outcome of one entry of the trash.
type EntryItem struct {
	catalog.TrashEntry
	Outcome string
	// Why says why a purge reaches it: expired, older-than or max-size.
	Why string
}

// Restore puts back, for each path at or below under, its newest entry (specs.md §17.4): its last by operation of
// those a rebuild did not renumber, and the last of them all when it renumbered each (catalog.TrashEntry.Renumbered;
// the maintainer's remedy (c) of 2026-12-09). An entry from before a restore of its path that a reprise finished in
// this run is left alone: that restore was what this asks for.
func (s *Session) Restore(ctx context.Context, under string, each func(*EntryItem) error) (*Summary, error) {
	return s.restore(ctx, under, s.restoreEntry, each)
}

// ErrNoEntry says that no entry of the trash is the operation's that a restore names (specs.md §17.4).
var ErrNoEntry = errors.New("no entry of the trash is that operation's")

// RestoreOp puts back the entry of the trash that is the operation opID's, the one atoll trash restore --op names
// (specs.md §17.4; the maintainer's decision of 2026-12-09): to its own disk, or to the disk to when one is given, as
// Restore and RestoreTo do for the newest of a path, and whatever else the trash holds of its path. ErrNoEntry says
// that the trash holds none. A restore of its path that this run's reprise finished does not stand for it: the entry
// named meets the path that restore took.
func (s *Session) RestoreOp(ctx context.Context, opID int64, to string, each func(*EntryItem) error) (*Summary, error) {
	entries, err := catalog.TrashEntriesOfOp(ctx, s.db, opID)
	switch {
	case err != nil:
		return nil, fmt.Errorf("catalog: %w", err)
	case len(entries) == 0:
		return nil, fmt.Errorf("operation %d: %w", opID, ErrNoEntry)
	}
	summary := &Summary{Applied: s.restores()}
	for i := range entries {
		e := &entries[i]
		one := s.restoreEntry
		if to != "" && e.Disk != to {
			one = func(ctx context.Context, e *catalog.TrashEntry) (string, error) { return s.restoreTo(ctx, e, to) }
		}
		if err := s.settleRestore(ctx, summary, e, one, each); err != nil {
			return nil, err
		}
	}
	summary.DiskLost = s.lost
	return summary, nil
}

// restores says whether a restore of this session puts an entry back: not while the clock guard stands, as the copy put
// back would take a change time stamped by a clock behind, which its row would keep; it says what it would put back, as
// without --yes (flaw 93 of conformance/models/README.md, the maintainer's remedy "the copies wait", 2026-12-15;
// specs.md §15.6, §17.4).
func (s *Session) restores() bool {
	return s.apply && !s.behind
}

// settleRestore gives one entry to the function that puts it back, counts its outcome and reports it.
func (s *Session) settleRestore(ctx context.Context, summary *Summary, e *catalog.TrashEntry, one func(context.Context, *catalog.TrashEntry) (string, error), each func(*EntryItem) error) error {
	outcome, err := one(ctx, e)
	if err != nil {
		return err
	}
	switch outcome {
	case OutcomeToRestore:
		summary.ToDo++
	case OutcomeRestored:
	default:
		summary.Stayed++
	}
	if err := each(&EntryItem{TrashEntry: *e, Outcome: outcome}); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// restore gives one function each newest entry at or below under, as Restore says.
func (s *Session) restore(ctx context.Context, under string, one func(context.Context, *catalog.TrashEntry) (string, error), each func(*EntryItem) error) (*Summary, error) {
	summary := &Summary{Applied: s.restores()}
	settle := func(e *catalog.TrashEntry) error {
		if e.OpID < s.reprised[e.Path] {
			return nil
		}
		return s.settleRestore(ctx, summary, e, one, each)
	}
	// The entries of that path and below it, read through their index, and nothing of the rest of the trash. By
	// path, then by operation, so the last of a path is its newest, but for one a rebuild renumbered, which nothing
	// places among the others: each waits for the next to say so. held is the last of its path a rebuild did not
	// renumber, and renumbered the last it did, taken only when the path has no other.
	var held, renumbered *catalog.TrashEntry
	newest := func() *catalog.TrashEntry {
		if held != nil {
			return held
		}
		return renumbered
	}
	var failed error
	err := catalog.EachTrashEntryBelow(ctx, s.db, under, func(e *catalog.TrashEntry) error {
		if last := newest(); last != nil && last.Path != e.Path {
			if failed = settle(last); failed != nil {
				return failed
			}
			held, renumbered = nil, nil
		}
		entry := *e
		if entry.Renumbered() {
			renumbered = &entry
		} else {
			held = &entry
		}
		return nil
	})
	switch {
	case failed != nil:
		return nil, failed
	case err != nil:
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if last := newest(); last != nil {
		if err := settle(last); err != nil {
			return nil, err
		}
	}
	summary.DiskLost = s.lost
	return summary, nil
}

func (s *Session) restoreEntry(ctx context.Context, e *catalog.TrashEntry) (string, error) {
	// What a repair overwrote is the bytes a corrupt copy had: to look at, never to put back (specs.md §17).
	if layout.IsChunks(e.TrashPath) {
		return OutcomeNotACopy, nil
	}
	if !s.takesRestore(e.Disk) {
		return outcomeUnavailable, nil
	}
	handle, err := s.open(ctx, e.Disk)
	if err != nil {
		return "", err
	}
	if handle == nil || !s.takesRestore(e.Disk) {
		return outcomeUnavailable, nil
	}
	taken, missing, err := handle.LookAt(e.Path, "")
	switch {
	case errors.Is(err, ops.ErrDiskLost):
		return outcomeUnavailable, s.lose(ctx, e.Disk, err)
	case errors.Is(err, ops.ErrNameCollides):
		// A name of the same key on the way, which no walk recorded yet: as for one the catalog knows, below.
		return OutcomeNameCollision, nil
	case err != nil:
		slog.Warn("a path cannot be looked at", "disk", e.Disk, "error", err)
		return OutcomeIOError, nil
	case taken:
		return OutcomePathTaken, nil
	}
	behind, err := catalog.TakenByRename(ctx, s.db, e.Disk, e.Path)
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	if behind {
		return OutcomePathTaken, nil
	}
	collides, err := s.collides(ctx, e)
	if err != nil {
		return "", err
	}
	if collides {
		return OutcomeNameCollision, nil
	}
	if !s.restores() {
		return OutcomeToRestore, nil
	}
	op, err := catalog.BeginFromTrash(ctx, s.db, catalog.OpRestore, e, s.now)
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	s.machine.Checkpoint("journaled")
	for _, folder := range missing {
		if err := s.makeFolder(ctx, handle, e, folder); err != nil {
			if errors.As(err, new(catalogError)) {
				return "", err
			}
			return s.afterFailedMove(ctx, handle, op, err)
		}
	}
	moved, moveErr := handle.FromTrash(op)
	if moveErr != nil {
		return s.afterFailedMove(ctx, handle, op, moveErr)
	}
	found, err := watch.FileFrom(op.Path, &moved.Stat)
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	if err := catalog.FinishRestore(ctx, s.db, op, s.now, ops.NewCopyOf(&found), moved.Links()); err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	handle.CleanTrash(op.Path2)
	s.changed = true
	return OutcomeRestored, nil
}

// catalogError marks a failure of the catalog, which stops the whole command, among the failures of
// a disk, which stop only what ran on it.
type catalogError struct{ error }

// collides says whether an NTFS disk holds a name that collides with the path or a folder on the way
// to it: both names would be stored, and Windows would see one (specs.md §15.7).
func (s *Session) collides(ctx context.Context, e *catalog.TrashEntry) (bool, error) {
	if sl := s.slots[e.Disk]; sl == nil || sl.config == nil || sl.config.FS != names.NTFS {
		return false, nil
	}
	parts := strings.Split(e.Path, "/")
	for i := range parts {
		taken, err := catalog.KeyTaken(ctx, s.db, e.Disk, strings.Join(parts[:i+1], "/"))
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if taken {
			return true, nil
		}
	}
	return false, nil
}

// makeFolder makes one missing folder for a restore, as an operation of its own, with the mode and
// owner of the same folder in the trash. One made by someone else meanwhile is theirs, and fine.
func (s *Session) makeFolder(ctx context.Context, handle *ops.Disk, e *catalog.TrashEntry, folder string) error {
	trashFolder := strings.TrimSuffix(e.TrashPath, e.Path) + folder
	like, err := handle.TrashFolderInfo(trashFolder)
	if err != nil {
		// Nothing can be said of the mode it should have, and a private folder must not come back open.
		// Nothing is journaled, and nothing made, whatever the error says of the disk.
		return err
	}
	// The look first: the operation holds what the folder is to take, for its reprise.
	op, err := catalog.BeginMkdir(ctx, s.db, e.Disk, folder, ops.LikeOf(like), s.now)
	if err != nil {
		return catalogError{fmt.Errorf("catalog: %w", err)}
	}
	st, err := handle.MakeRootFolder(folder, like, func(key string) error { return catalog.SetCreateKey(ctx, s.db, op, key) })
	switch {
	case err == nil:
		if err := handle.FinishMkdir(ctx, s.db, op, &st); err != nil {
			return catalogError{err}
		}
		return nil
	case errors.Is(err, ops.ErrDiskLost):
		return err
	case errors.Is(err, ops.ErrPathTaken):
		if err := catalog.Undo(ctx, s.db, op, false, s.now); err != nil {
			return catalogError{fmt.Errorf("catalog: %w", err)}
		}
		return nil
	default:
		if undo := catalog.Undo(ctx, s.db, op, false, s.now); undo != nil {
			return catalogError{fmt.Errorf("catalog: %w", undo)}
		}
		return err
	}
}

// Purge deletes what has reached its time, then what goes for room on each disk whose trash holds more than
// trash.max_size of its capacity; with olderThan, only what was trashed at least that long ago (specs.md §17,
// §17.4). A surplus, rebalance or renamed entry whose file is still there goes, whatever for, only once a look finds a
// verified copy of that file on another disk, and waits while the catalog has none: it is listed in no outcome, and
// counts in its disk's trash. The summary's Full lists the disks whose trash still holds more once what was purged,
// or would be, is gone.
func (s *Session) Purge(ctx context.Context, olderThan *time.Duration, each func(*EntryItem) error) (*Summary, error) {
	if err := s.restartHeld(ctx); err != nil {
		return nil, err
	}
	entries, err := catalog.TrashEntries(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	in, err := PurgeInput(ctx, s.db, s.config, s.now, entries)
	if err != nil {
		return nil, err
	}
	// The clock guard as the session read it when it opened, one reading for a run (specs.md §15.6): an event another
	// process wrote since, as the view's writer journals one without the catalog's lock, is later than the session's
	// time and no clock behind.
	in.ClockBehind = s.behind
	if olderThan != nil {
		age := olderThan.Nanoseconds()
		in.OlderThanNS = &age
	}
	for i := range in.Entries {
		in.Entries[i].Held = s.repriseTrashed[in.Entries[i].OpID]
	}
	byOp := make(map[int64]*catalog.TrashEntry, len(entries))
	for i := range entries {
		byOp[entries[i].OpID] = &entries[i]
	}
	choice, asked, err := choosePurge(ctx, s.db, s.present, in, func(op int64) (*catalog.TrashEntry, error) { return byOp[op], nil })
	if err != nil {
		return nil, err
	}
	s.tellWaiting(asked)
	why := make(map[int64]solver.PurgeWhy, len(choice.Purge))
	for _, c := range choice.Purge {
		why[c.OpID] = c.Why
	}
	used := solver.TrashUsed(in.Entries)
	summary := &Summary{Applied: s.apply}
	if summary.ClockHeld, err = clockHeld(in, choice); err != nil {
		return nil, err
	}
	for i := range entries {
		e := &entries[i]
		if why[e.OpID] == "" {
			continue
		}
		outcome, err := s.purgeFor(ctx, e, asked[e.OpID])
		if err != nil {
			return nil, err
		}
		switch outcome {
		case OutcomeToPurge:
			summary.ToDo++
		case OutcomePurged:
		default:
			summary.Stayed++
		}
		if outcome == OutcomeToPurge || outcome == OutcomePurged {
			summary.Bytes += e.Size.Int64
			used[e.Disk] -= max(e.Size.Int64, 0)
		}
		if err := each(&EntryItem{TrashEntry: *e, Outcome: outcome, Why: string(why[e.OpID])}); err != nil {
			return nil, fmt.Errorf("%w", err)
		}
	}
	summary.Full = solver.FullTrashes(in.MaxSize, in.Disks, used)
	summary.DiskLost = s.lost
	return summary, nil
}

// backing is what the catalog says of the version an entry holds (specs.md §17): any file that holds it for a
// surplus, rebalance or renamed entry, the file at its path alone for another reason (flaw 105), and that file whatever
// the entry holds while it is a conflict (flaw 105's second form).
type backing struct {
	// files are the files that hold it, by id, each with a copy neither found gone nor still to make: the file at the
	// entry's path when that file holds it, and that file alone; with no such file there, every file that does, as a
	// copy left at the old name by a rename its disk refuses names its file's old path, and a file may have been renamed
	// since. None: the file was deleted or replaced since, and the entry is that version's last data.
	files []int64
	// vouched says that each of those files has a copy that vouches for the entry.
	vouched bool
}

// waits says that the entry goes for no reason: a file still holds its version, and no copy vouches for it.
func (b *backing) waits() bool {
	return len(b.files) > 0 && !b.vouched
}

// presentNow says whether a disk in that state holds copies that stay and can be read now, as prune asks of the
// copies that stay (specs.md §17.3): a draining disk's leave.
func presentNow(state solver.DiskState) bool {
	return state == solver.DiskOnline || state == solver.DiskStandby || state == solver.DiskReadOnly
}

// present says whether a disk is present in this session.
func (s *Session) present(id string) bool {
	sl := s.slots[id]
	return sl != nil && presentNow(sl.state)
}

// presentByCatalog gives which disks are present as the catalog last recorded them, for what asks before any disk is
// checked.
func presentByCatalog(ctx context.Context, db *sql.DB, c *config.Config) (func(id string) bool, error) {
	rows, err := catalog.Disks(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	present := make(map[string]bool, len(rows))
	for i := range rows {
		state := solver.DiskState(rows[i].State)
		if at := slices.IndexFunc(c.Disks, func(d config.Disk) bool { return d.ID == rows[i].ID }); at >= 0 {
			state = heldState(&c.Disks[at], state)
		}
		present[rows[i].ID] = presentNow(state)
	}
	return func(id string) bool { return present[id] }, nil
}

// lives says whether a file is still there, as the catalog has it: one of its copies is neither found gone nor still
// to make. A file all of whose copies went is deleted, whatever its row still says until that is decided.
func lives(f *catalog.FileRow) bool {
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return !c.GoneNS.Valid && c.State != string(solver.CopyPending) })
}

// vouches says whether a copy vouches for an entry of its file on another disk: ok, verified, at the file's path, not
// found gone, on a disk that is present. A copy set aside is never verified (specs.md §15.11).
func vouches(c *catalog.CopyRow, disk string, present func(id string) bool) bool {
	return c.Disk != disk && c.State == string(solver.CopyOK) && c.VerifiedNS.Valid && !c.GoneNS.Valid && c.OldPath == nil && present(c.Disk)
}

// vouchedFor says whether a file has a copy that vouches for an entry of the disk given, as prune asks of the copies
// that stay: the file is neither in conflict nor corrupt (specs.md §17.3).
func vouchedFor(f *catalog.FileRow, disk string, present func(id string) bool) bool {
	if f.State == string(solver.StateConflict) || f.State == string(solver.StateCorrupt) {
		return false
	}
	return slices.ContainsFunc(f.Copies, func(c catalog.CopyRow) bool { return vouches(&c, disk, present) })
}

// backings asks the catalog what backs each entry given, by its operation: the file at its path, through the index of
// the paths, when that file holds its version, and that file alone, which backs it only while it counts (lives); and
// with no such file at its path, for a surplus, rebalance or renamed entry, the files that hold it, read once for all
// the entries together, as no index holds the files by their hash. An entry of another reason has the file at its path
// alone, which has its version again, as atoll trash restore --to makes it (flaw 105 of conformance/models/README.md,
// the maintainer's remedy same-version-looked): what other files hold the same bytes says nothing of it. An entry with
// no hash holds a version nothing can be compared with, and no file backs it. But an entry, of whatever reason and hash,
// whose file at its path is a conflict that still counts is backed by that file, which vouches for nothing: a copy of
// the conflict may hold its version, which the catalog, with one hash for a file, cannot tell, and it waits while the
// conflict stands (flaw 105's second form, the maintainer's remedy conflict-waits).
func backings(ctx context.Context, db *sql.DB, present func(id string) bool, entries []*catalog.TrashEntry) (map[int64]*backing, error) {
	out := make(map[int64]*backing, len(entries))
	var elsewhere []*catalog.TrashEntry
	var hashes [][]byte
	for _, e := range entries {
		out[e.OpID] = &backing{}
		f, err := catalog.FileAt(ctx, db, e.Path)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		if f != nil && f.State == string(solver.StateConflict) && lives(f) {
			out[e.OpID].files = []int64{f.ID}
			continue
		}
		if len(e.Hash) == 0 {
			continue
		}
		if f != nil && bytes.Equal(f.Hash, e.Hash) {
			// The file at its path holds it: the entry is that file's, and of no other. Once that file counts no more, each
			// of its copies found gone or still to make, the user deleted it, and the entry is its last data, whatever
			// other file holds the same bytes, as an episode kept under two names.
			if lives(f) {
				out[e.OpID] = &backing{files: []int64{f.ID}, vouched: vouchedFor(f, e.Disk, present)}
			}
			continue
		}
		if !solver.LooksFirst(e.Reason) {
			continue
		}
		elsewhere = append(elsewhere, e)
		hashes = append(hashes, e.Hash)
	}
	if len(elsewhere) == 0 {
		return out, nil
	}
	files, err := catalog.FilesHolding(ctx, db, hashes)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	holding := make(map[string][]*catalog.FileRow, len(files))
	for i := range files {
		if lives(&files[i]) {
			holding[string(files[i].Hash)] = append(holding[string(files[i].Hash)], &files[i])
		}
	}
	for _, e := range elsewhere {
		b := out[e.OpID]
		b.vouched = len(holding[string(e.Hash)]) > 0
		for _, f := range holding[string(e.Hash)] {
			b.files = append(b.files, f.ID)
			b.vouched = b.vouched && vouchedFor(f, e.Disk, present)
		}
	}
	return out, nil
}

// choosePurge makes the choice of what a purge reaches, then asks the catalog what backs each entry it would take,
// whatever for: its time, an age or room. One whose file is still there with no copy that vouches for it waits, and a
// surplus, rebalance or renamed one whose file is gone never goes for room: the choice is made again without them, so
// that another may go for room in their place. An entry of another reason waits only while the file at its path has its
// version, and goes as before otherwise. Each entry is asked once, and only an entry about to go is asked (specs.md
// §17; conformance/models/README.md, flaw 28, the maintainer's remedy surplus-looked; the maintainer, 2026-12-09; flaw
// 105, his remedy same-version-looked). entryOf gives an entry by its operation. It gives what it asked, by operation.
func choosePurge(ctx context.Context, db *sql.DB, present func(id string) bool, in *solver.PurgeInput, entryOf func(op int64) (*catalog.TrashEntry, error)) (*solver.PurgeResult, map[int64]*backing, error) {
	at := make(map[int64]int, len(in.Entries))
	for i := range in.Entries {
		at[in.Entries[i].OpID] = i
	}
	asked := map[int64]*backing{}
	for {
		choice, err := solver.ChoosePurge(in)
		if err != nil {
			return nil, nil, fmt.Errorf("%w", err)
		}
		var ask []*catalog.TrashEntry
		again := false
		for _, c := range choice.Purge {
			i, ok := at[c.OpID]
			if asked[c.OpID] != nil || !ok {
				continue
			}
			e, err := entryOf(c.OpID)
			if err != nil {
				return nil, nil, err
			}
			if e == nil {
				// Gone since the list was read: nothing backs what is no longer there.
				asked[c.OpID] = &backing{}
				in.Entries[i].Unbacked, again = solver.LooksFirst(in.Entries[i].Reason), true
				continue
			}
			ask = append(ask, e)
		}
		got, err := backings(ctx, db, present, ask)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range ask {
			b, i := got[e.OpID], at[e.OpID]
			asked[e.OpID] = b
			in.Entries[i].Live = len(b.files) > 0
			in.Entries[i].Unbacked = !b.vouched && (in.Entries[i].Live || solver.LooksFirst(in.Entries[i].Reason))
			again = again || in.Entries[i].Unbacked
		}
		if !again {
			return choice, asked, nil
		}
	}
}

// tellWaiting logs how many of the entries asked wait: the catalog still has a file with their version, and no
// verified copy of it on another disk that is present (specs.md §17).
func (s *Session) tellWaiting(asked map[int64]*backing) {
	waiting := 0
	for _, b := range asked {
		if b.waits() {
			waiting++
		}
	}
	if waiting > 0 {
		slog.Warn("entries stay in the trash: the catalog has no verified copy of their file on another disk that can be read now", "entries", waiting)
	}
}

// purgeFor purges an entry a purge reached, with what the catalog said backs it. One whose file is still there, any
// file that holds its version for a surplus, rebalance or renamed entry, the file at its path for another reason (flaw
// 105), goes only once a look at the copies that vouch for it finds one that is what
// its row says, right before, for each file that holds its version: the catalog's word may be a whole pass old, as a
// user who deleted those copies directly since leaves it, and the entry is then the deleted file's last data, which
// keeps it to its retention. It stays, changed, as the purge of the SSD cache's transfer leaves its copy (specs.md §17,
// §19; conformance/models/README.md, flaw 28). The look wakes those disks, for an entry that goes by its age or
// --older-than as for one that goes for room (the maintainer, 2026-12-10). An entry whose file is gone, and one of
// another reason whose file at its path has another version, go with no look.
func (s *Session) purgeFor(ctx context.Context, e *catalog.TrashEntry, b *backing) (string, error) {
	if b != nil && len(b.files) > 0 && s.apply && s.writable(e.Disk) {
		held, err := s.heldElsewhere(ctx, e, b)
		if err != nil {
			return "", err
		}
		if !held {
			slog.Warn("an entry stays in the trash: no copy on another disk holds its version any more, as the catalog said",
				"disk", e.Disk, "path", e.Path, "reason", e.Reason)
			return OutcomeChanged, nil
		}
		s.machine.Checkpoint("looked")
	}
	return s.purgeEntry(ctx, e)
}

// heldElsewhere looks at the copies that vouch for an entry, as §15.10 compares a known copy, and says whether each
// file that holds its version, read again by its id, still holds it and has one that is what its row says. A disk
// that fails the look is lost (invariant 4).
func (s *Session) heldElsewhere(ctx context.Context, e *catalog.TrashEntry, b *backing) (bool, error) {
	for _, id := range b.files {
		f, err := catalog.FileByID(ctx, s.db, id)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if f == nil || !bytes.Equal(f.Hash, e.Hash) || !vouchedFor(f, e.Disk, s.present) {
			return false, nil
		}
		found := false
		for i := range f.Copies {
			c := &f.Copies[i]
			if !vouches(c, e.Disk, s.present) {
				continue
			}
			same, err := s.unchanged(ctx, f.Path, c)
			if err != nil {
				return false, err
			}
			if same {
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
	}
	return len(b.files) > 0, nil
}

// PurgeInput reads what the choice of what a purge reaches needs, besides the age and the entries a reprise held:
// trash.max_size, each disk's capacity as the catalog last recorded it, and the entries.
func PurgeInput(ctx context.Context, db *sql.DB, c *config.Config, nowNS int64, entries []catalog.TrashEntry) (*solver.PurgeInput, error) {
	weights := make([]catalog.TrashWeight, len(entries))
	for i := range entries {
		e := &entries[i]
		weights[i] = catalog.TrashWeight{Disk: e.Disk, OpID: e.OpID, Reason: e.Reason, Size: e.Size, DeletedNS: e.DeletedNS, ExpiresNS: e.ExpiresNS}
	}
	return purgeInput(ctx, db, c, nowNS, weights)
}

// purgeInput is PurgeInput from what the choice needs of each entry.
func purgeInput(ctx context.Context, db *sql.DB, c *config.Config, nowNS int64, entries []catalog.TrashWeight) (*solver.PurgeInput, error) {
	text, _ := c.Effective()["trash.max_size"].(string)
	maxSize, err := value.ParsePercent(text)
	if err != nil {
		return nil, fmt.Errorf("trash.max_size: %w", err)
	}
	rows, err := catalog.Disks(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	in := &solver.PurgeInput{NowNS: nowNS, MaxSize: maxSize, Disks: make([]solver.TrashDisk, 0, len(rows)), Entries: make([]solver.TrashEntry, 0, len(entries))}
	// While the clock is behind the newest time the catalog saw, nothing goes for its age (specs.md §15.6).
	if _, in.ClockBehind, err = catalog.ClockBehind(ctx, db, nowNS); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	listed := make(map[string]bool, len(rows))
	for i := range rows {
		d := &rows[i]
		in.Disks = append(in.Disks, solver.TrashDisk{ID: d.ID, Capacity: d.Capacity, HasCapacity: d.HasCapacity})
		listed[d.ID] = true
	}
	for i := range entries {
		e := &entries[i]
		// The catalog keeps every disk it knew, retired ones too; one it lost says nothing of its capacity.
		if !listed[e.Disk] {
			in.Disks = append(in.Disks, solver.TrashDisk{ID: e.Disk})
			listed[e.Disk] = true
		}
		in.Entries = append(in.Entries, solver.TrashEntry{
			Disk: e.Disk, OpID: e.OpID, Reason: e.Reason, Size: e.Size.Int64, HasSize: e.Size.Valid, DeletedNS: e.DeletedNS, ExpiresNS: e.ExpiresNS,
		})
	}
	return in, nil
}

// restartHeld gives the entries the clock guard held their retention from the session's time, once a purge that
// writes finds the clock no longer behind (specs.md §15.6; flaw 92 of conformance/models/README.md): while it stood,
// each was dated the newest time the catalog saw and kept at the largest time, as nothing tells how long after that
// time it went. A dry run changes nothing.
func (s *Session) restartHeld(ctx context.Context) error {
	if s.behind || !s.apply {
		return nil
	}
	if _, err := catalog.RestartHeld(ctx, s.db, s.now, s.retention); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// PurgeDue says whether a purge would reach anything now, reading the catalog only: the daemon looks before it checks
// a disk (specs.md §15.13). It is asked after each pass, whatever the trash holds, so it lists no entry it need not:
// it asks the index of the expiries whether one has reached its time, then each disk's sum, and looks at the entries
// of a disk only when its trash holds more than trash.max_size. An entry that has reached its time and waits for a
// verified copy of its file is not due: what has reached its time is read a page at a time until one is, so that the
// daemon checks no disk, after each pass, for entries that wait.
func PurgeDue(ctx context.Context, db *sql.DB, c *config.Config, nowNS int64) (bool, error) {
	// While the clock guard stands, nothing has reached its time: only what goes for room is due (specs.md §15.6).
	_, behind, err := catalog.ClockBehind(ctx, db, nowNS)
	if err != nil {
		return false, fmt.Errorf("catalog: %w", err)
	}
	due := false
	if !behind {
		// An entry the clock guard held waits for its retention, which a purge gives (specs.md §15.6).
		retention, err := retentionOf(c)
		if err != nil {
			return false, err
		}
		held, err := catalog.TrashHeldByClock(ctx, db, retention)
		if err != nil || held {
			return held, err
		}
		if due, err = catalog.TrashDue(ctx, db, nowNS); err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
	}
	present, err := presentByCatalog(ctx, db, c)
	if err != nil {
		return false, err
	}
	afterNS, afterRow := int64(math.MinInt64), int64(0)
	for due {
		page, err := catalog.TrashExpired(ctx, db, nowNS, afterNS, afterRow)
		if err != nil {
			return false, fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			break
		}
		asked, err := pageBackings(ctx, db, present, page)
		if err != nil {
			return false, err
		}
		for i := range page {
			if b := asked[page[i].OpID]; b == nil || !b.waits() {
				return true, nil
			}
		}
		afterNS, afterRow = page[len(page)-1].ExpiresNS, page[len(page)-1].RowID
	}
	room, err := forRoom(ctx, db, c, nowNS, nil, present)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(room, func(r diskRoom) bool { return len(r.rows) > 0 }), nil
}

// diskRoom is a disk whose trash holds more than trash.max_size of its capacity: the rows of the entries that go for
// room, in the order they go, and whether it still holds too much once those and what has reached its time are gone.
type diskRoom struct {
	id    string
	rows  []int64
	stays bool
	// asked is what the catalog said backs each of those entries, by row.
	asked map[int64]*backing
}

// pageBackings asks the catalog what backs each entry of a page, by operation.
func pageBackings(ctx context.Context, db *sql.DB, present func(id string) bool, page []catalog.TrashEntry) (map[int64]*backing, error) {
	ask := make([]*catalog.TrashEntry, len(page))
	for i := range page {
		ask[i] = &page[i]
	}
	return backings(ctx, db, present, ask)
}

// forRoom gives the disks whose trash holds more than trash.max_size, each with what a purge for room reaches there,
// chosen as ChoosePurge chooses among the entries of that disk alone: the choice for room on a disk reads no other
// disk's entries, so the whole trash is never listed (specs.md §17). held says which entries a reprise of this run
// sent to the trash: they count, and do not go. present says which disks are.
func forRoom(ctx context.Context, db *sql.DB, c *config.Config, nowNS int64, held map[int64]bool, present func(id string) bool) ([]diskRoom, error) {
	text, _ := c.Effective()["trash.max_size"].(string)
	maxSize, err := value.ParsePercent(text)
	if err != nil {
		return nil, fmt.Errorf("trash.max_size: %w", err)
	}
	rows, err := catalog.Disks(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	used, err := catalog.TrashUsed(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	var out []diskRoom
	for i := range rows {
		d := &rows[i]
		if !solver.TrashOver(maxSize, used[d.ID], &solver.TrashDisk{ID: d.ID, Capacity: d.Capacity, HasCapacity: d.HasCapacity}) {
			continue
		}
		weights, err := catalog.TrashWeightsOn(ctx, db, d.ID)
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		in, err := purgeInput(ctx, db, c, nowNS, weights)
		if err != nil {
			return nil, err
		}
		rowOf := make(map[int64]int64, len(weights))
		for j := range weights {
			rowOf[weights[j].OpID] = weights[j].RowID
			in.Entries[j].Held = held[weights[j].OpID]
		}
		choice, asked, err := choosePurge(ctx, db, present, in, func(op int64) (*catalog.TrashEntry, error) {
			e, found, err := catalog.TrashEntryByRow(ctx, db, rowOf[op])
			if err != nil {
				return nil, fmt.Errorf("catalog: %w", err)
			}
			if !found {
				return nil, nil //nolint:nilnil // an entry gone since is an answer
			}
			return &e, nil
		})
		if err != nil {
			return nil, err
		}
		room := diskRoom{id: d.ID, stays: slices.Contains(choice.Full, d.ID), asked: map[int64]*backing{}}
		for _, p := range choice.Purge {
			if p.Why == solver.PurgeMaxSize {
				room.rows = append(room.rows, rowOf[p.OpID])
				if b := asked[p.OpID]; b != nil {
					room.asked[rowOf[p.OpID]] = b
				}
			}
		}
		out = append(out, room)
	}
	return out, nil
}

// FullOncePurged gives the disks whose trash still holds more than trash.max_size of its capacity once everything a
// purge reaches now is gone, by id: what the alert of a full trash tells of while a purge by slices is not over
// (specs.md §23).
func FullOncePurged(ctx context.Context, db *sql.DB, c *config.Config, nowNS int64) (map[string]bool, error) {
	present, err := presentByCatalog(ctx, db, c)
	if err != nil {
		return nil, err
	}
	room, err := forRoom(ctx, db, c, nowNS, nil, present)
	if err != nil {
		return nil, err
	}
	full := map[string]bool{}
	for _, r := range room {
		if r.stays {
			full[r.id] = true
		}
	}
	return full, nil
}

// ClockBehind gives the newest time the catalog saw when the session opened, and whether the clock was earlier then:
// the clock guard stands (specs.md §15.6).
func (s *Session) ClockBehind() (newestNS int64, behind bool) {
	return s.newest, s.behind
}

// clockHeld counts the entries a purge leaves for the clock guard alone: those that would go with the clock not
// behind, and that this purge, which chose under the guard, does not take for room (specs.md §15.6). It reads the
// catalog only: an entry the look before a purge by age would have kept (§17) counts too, as no look is taken for an
// entry that does not go.
func clockHeld(in *solver.PurgeInput, chosen *solver.PurgeResult) (int, error) {
	if !in.ClockBehind {
		return 0, nil
	}
	free := *in
	free.ClockBehind = false
	choice, err := solver.ChoosePurge(&free)
	if err != nil {
		return 0, fmt.Errorf("%w", err)
	}
	goes := make(map[int64]bool, len(chosen.Purge))
	for _, c := range chosen.Purge {
		goes[c.OpID] = true
	}
	held := 0
	for _, c := range choice.Purge {
		if !goes[c.OpID] {
			held++
		}
	}
	return held, nil
}

// PurgeUntil purges as Purge does without an age, until the time until, and says whether it stopped there with entries
// left: the daemon purges by slices, so that no command waits for a large purge, as the day a mass deletion reaches
// its retention (specs.md §15.13, §17). It never lists the whole trash: what has reached its time is read through the
// index of the expiries, a page at a time, then what goes for room on each disk whose trash holds too much. Each entry
// is one operation, journaled before it runs, as in Purge. An entry that waits for a verified copy of its file is
// passed, and is none left.
func (s *Session) PurgeUntil(ctx context.Context, until int64, each func(*EntryItem) error) (*Summary, bool, error) {
	if err := s.restartHeld(ctx); err != nil {
		return nil, false, err
	}
	summary := &Summary{Applied: s.apply}
	settle := func(e *catalog.TrashEntry, why solver.PurgeWhy, b *backing) error {
		outcome, err := s.purgeFor(ctx, e, b)
		if err != nil {
			return err
		}
		switch outcome {
		case OutcomeToPurge:
			summary.ToDo++
		case OutcomePurged:
		default:
			summary.Stayed++
		}
		if outcome == OutcomeToPurge || outcome == OutcomePurged {
			summary.Bytes += e.Size.Int64
		}
		if err := each(&EntryItem{TrashEntry: *e, Outcome: outcome, Why: string(why)}); err != nil {
			return fmt.Errorf("%w", err)
		}
		return nil
	}
	afterNS, afterRow := int64(math.MinInt64), int64(0)
	// While the clock guard stands, nothing goes for its age (specs.md §15.6).
	for !s.behind {
		page, err := catalog.TrashExpired(ctx, s.db, s.now, afterNS, afterRow)
		if err != nil {
			return nil, false, fmt.Errorf("catalog: %w", err)
		}
		if len(page) == 0 {
			break
		}
		// What backs the entries of the page is asked of the catalog for all of them together; one that waits is
		// passed, and is no entry left.
		asked, err := pageBackings(ctx, s.db, s.present, page)
		if err != nil {
			return nil, false, err
		}
		s.tellWaiting(asked)
		for i := range page {
			e := &page[i]
			if b := asked[e.OpID]; s.repriseTrashed[e.OpID] || b != nil && b.waits() {
				afterNS, afterRow = e.ExpiresNS, e.RowID
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, false, fmt.Errorf("purge: %w", err)
			}
			if s.machine.Now() >= until {
				summary.DiskLost = s.lost
				return summary, true, nil
			}
			afterNS, afterRow = e.ExpiresNS, e.RowID
			if err := settle(e, solver.PurgeExpired, asked[e.OpID]); err != nil {
				return nil, false, err
			}
		}
	}
	room, err := forRoom(ctx, s.db, s.config, s.now, s.repriseTrashed, s.present)
	if err != nil {
		return nil, false, err
	}
	for _, r := range room {
		for _, row := range r.rows {
			if err := ctx.Err(); err != nil {
				return nil, false, fmt.Errorf("purge: %w", err)
			}
			if s.machine.Now() >= until {
				summary.DiskLost = s.lost
				return summary, true, nil
			}
			e, found, err := catalog.TrashEntryByRow(ctx, s.db, row)
			if err != nil {
				return nil, false, fmt.Errorf("catalog: %w", err)
			}
			if !found {
				continue
			}
			if err := settle(&e, solver.PurgeMaxSize, r.asked[row]); err != nil {
				return nil, false, err
			}
		}
		if r.stays {
			summary.Full = append(summary.Full, r.id)
		}
	}
	slices.Sort(summary.Full)
	summary.DiskLost = s.lost
	return summary, false, nil
}

// purgeChunks ends a purge of the chunks a repair left in the trash: Atoll's own files, removed with their folder
// (specs.md §17).
func (s *Session) purgeChunks(ctx context.Context, handle *ops.Disk, op *ops.Op) (string, error) {
	if err := handle.PurgeChunks(op); err != nil {
		slog.Warn("an entry stays in the trash", "disk", op.Disk, "op", op.ID, "error", err)
		if errors.Is(err, ops.ErrDiskLost) {
			return OutcomeIOError, s.lose(ctx, op.Disk, err)
		}
		if err := catalog.Undo(ctx, s.db, op, false, s.now); err != nil {
			return "", fmt.Errorf("catalog: %w", err)
		}
		return OutcomeIOError, nil
	}
	if err := catalog.FinishPurge(ctx, s.db, op, nil); err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	handle.CleanTrash(op.Path2)
	return OutcomePurged, nil
}

func (s *Session) purgeEntry(ctx context.Context, e *catalog.TrashEntry) (string, error) {
	if !s.writable(e.Disk) {
		return outcomeUnavailable, nil
	}
	if !s.apply {
		return OutcomeToPurge, nil
	}
	handle, err := s.open(ctx, e.Disk)
	if err != nil {
		return "", err
	}
	if handle == nil || !s.writable(e.Disk) {
		return outcomeUnavailable, nil
	}
	// An entry whose path holds a wildcard character, which another driver moved there, stays in the trash of a disk of
	// the type ntfs: removing it would set the volume read-only. Nothing is journaled or asked of the disk (specs.md
	// §15.8).
	if handle.Leaves(e.TrashPath) {
		slog.Warn("an entry stays in the trash: the type ntfs cannot remove its name without setting its volume read-only", "disk", e.Disk, "path", e.TrashPath)
		return OutcomeIOError, nil
	}
	if !layout.IsChunks(e.TrashPath) {
		known, err := s.dropLinksOf(ctx, handle, e)
		if err != nil {
			return "", err
		}
		if !known || !s.writable(e.Disk) {
			return OutcomeIOError, nil
		}
	}
	op, err := catalog.BeginFromTrash(ctx, s.db, catalog.OpUnlink, e, s.now)
	if err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	s.machine.Checkpoint("journaled")
	if layout.IsChunks(e.TrashPath) {
		return s.purgeChunks(ctx, handle, op)
	}
	purged, err := handle.PurgeEntry(op)
	if err != nil {
		slog.Warn("an entry stays in the trash", "disk", e.Disk, "op", op.ID, "error", err)
		if errors.Is(err, ops.ErrDiskLost) {
			return OutcomeIOError, s.lose(ctx, e.Disk, err)
		}
		gone := errors.Is(err, ops.ErrGone)
		if err := catalog.Undo(ctx, s.db, op, gone, s.now); err != nil {
			return "", fmt.Errorf("catalog: %w", err)
		}
		if gone {
			return OutcomeChanged, nil
		}
		return OutcomeIOError, nil
	}
	links, err := s.remainingLinks(ctx, handle, e, purged)
	if err != nil {
		if errors.Is(err, ops.ErrDiskLost) {
			return OutcomeIOError, s.lose(ctx, e.Disk, err)
		}
		return "", err
	}
	if err := catalog.FinishPurge(ctx, s.db, op, links); err != nil {
		return "", fmt.Errorf("catalog: %w", err)
	}
	handle.CleanTrash(op.Path2)
	return OutcomePurged, nil
}

// remainingLinks finds what the other names of a purged file must record, and spares the look when it
// had no other.
func (s *Session) remainingLinks(ctx context.Context, handle *ops.Disk, e *catalog.TrashEntry, purged ops.Purged) (*catalog.Links, error) {
	if purged.Nlink <= 1 {
		return nil, nil //nolint:nilnil // no other name is an answer
	}
	links, err := handle.LinksLeft(ctx, s.db, e.FileKey, purged.PriorNS)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return links, nil
}
