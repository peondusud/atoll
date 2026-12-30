package daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/peondusud/atoll/internal/alerts"
	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/metrics"
	"github.com/peondusud/atoll/internal/notify"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/ups"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/watch"
)

// checkEvery is how often the daemon checks every disk's mount: a missing disk is found within 30 s (specs.md
// §18).
const checkEvery = 30 * time.Second

// retryAfter is how long a pass that failed waits before the next, so that a catalog that cannot be used is not
// asked again and again.
const retryAfter = time.Minute

// remountTimeout is how long umount, then mount or the job of the mount unit systemd starts, may each take at a
// remount, which is what systemd gives a mount: a disk that died halfway can hold one for good, and the loop does
// nothing else meanwhile. remountLinger is how long one that was killed is then waited for: a helper it started may
// keep its output open.
const (
	remountTimeout = 90 * time.Second
	remountLinger  = time.Second
)

// hashSlice is how long the daemon reads new files' hashes under the catalog's lock at a time, so that a command
// never waits long for it, and events and checks come in between.
const hashSlice = 30 * time.Second

// Options is what Run needs.
type Options struct {
	Config  *config.Config
	Machine disks.Machine
	// Apply is false in shadow mode (--dry-run): passes write nothing, and no branch or mount is touched.
	Apply bool
	Log   *slog.Logger
	// CheckEvery, Fstab and Inotify are for tests: the mount check every 30 s, /etc/fstab, fanotify.
	CheckEvery time.Duration
	Fstab      string
	Inotify    bool
	// OnPass is told of each pass, for tests.
	OnPass func(because []string, outcome *jobs.Outcome)
	// Reload says to read the configuration again, through Load: SIGHUP (specs.md §15.13).
	Reload <-chan struct{}
	Load   func() (*config.Config, error)
	// UPSEvery, UPSDead and FlushWait are for tests: the UPS read every 5 s, unheard for 15 s at most, and the disks
	// written out within a minute as the battery runs low (specs.md §20).
	UPSEvery, UPSDead, FlushWait time.Duration
	// Metrics holds what /metrics gives, which the loop records as it goes (specs.md §23.1); nil records nothing.
	Metrics *metrics.Recorder
	// Catalog takes what the local API hands the loop through Hand: its answers to a guard, which the loop runs on the
	// catalog between two steps (specs.md §25.1). Nil takes none.
	Catalog <-chan *CatalogWork
}

// ErrStartup says that the daemon could not start: its configuration or its catalog cannot be used.
var ErrStartup = errors.New("the daemon cannot start")

// settings is what the loop reads of the configuration.
type settings struct {
	catalog   string
	viewMount string
	// ownView says that view.engine is "atoll": atoll mount serves the view, and no mergerfs runs (specs.md §21.2).
	ownView     bool
	debounce    time.Duration
	rescanEvery time.Duration
	window      value.Window
	location    *time.Location
	remount     bool
	minFree     value.MinFree
	disksByID   map[string]*config.Disk
	checkEvery  time.Duration
	fstab       string
	// remountWait is for tests: remountTimeout.
	remountWait time.Duration
	// systemd is how the remount reaches systemd: the machine's, or for tests one of their own (specs.md §15.13).
	systemd      systemdWay
	resetReasons []disks.Reason
	channels     []alerts.Channel
	servers      []notify.Server
	// scrubWindow is integrity.window, maintenance.window when left out, and scrubBudget integrity.scrub_budget.
	scrubWindow value.Window
	scrubBudget time.Duration
	// scrubEvery is integrity.scrub_every: what the metrics count as due for the scrub (specs.md §16, §23.1).
	scrubEvery time.Duration
	// balanceSchedule is balance.schedule: never, immediate, or a window, which balanceWindow holds; balanceBudget is
	// balance.budget, and balanceRatio and balanceMore balance.trigger (specs.md §13.3).
	balanceSchedule string
	balanceWindow   value.Window
	balanceBudget   time.Duration
	balanceRatio    value.Percent
	balanceMore     int64
}

func readSettings(c *config.Config, opt *Options) (*settings, error) {
	e := c.Effective()
	s := &settings{disksByID: map[string]*config.Disk{}, checkEvery: opt.CheckEvery, fstab: opt.Fstab,
		resetReasons: []disks.Reason{disks.DeviceGone, disks.DeviceUnread, disks.IOError}}
	s.catalog, _ = e["catalog"].(string)
	s.viewMount, _ = e["view.mount"].(string)
	engine, _ := e["view.engine"].(string)
	s.ownView = engine == "atoll"
	s.remount, _ = e["health.remount_after_reset"].(bool)
	if s.checkEvery <= 0 {
		s.checkEvery = checkEvery
	}
	if s.fstab == "" {
		s.fstab = machineSystemd.fstab
	}
	s.systemd = machineSystemd
	var err error
	text := func(key string) string { v, _ := e[key].(string); return v }
	if s.debounce, err = value.ParseDuration(text("deletes.debounce")); err != nil {
		return nil, fmt.Errorf("deletes.debounce: %w", err)
	}
	if s.rescanEvery, err = value.ParseDuration(text("maintenance.rescan_every")); err != nil {
		return nil, fmt.Errorf("maintenance.rescan_every: %w", err)
	}
	if s.window, err = value.ParseWindow(text("maintenance.window")); err != nil {
		return nil, fmt.Errorf("maintenance.window: %w", err)
	}
	if s.scrubWindow, err = value.ParseWindow(text("integrity.window")); err != nil {
		return nil, fmt.Errorf("integrity.window: %w", err)
	}
	if s.scrubBudget, err = value.ParseDuration(text("integrity.scrub_budget")); err != nil {
		return nil, fmt.Errorf("integrity.scrub_budget: %w", err)
	}
	if s.scrubEvery, err = value.ParseDuration(text("integrity.scrub_every")); err != nil {
		return nil, fmt.Errorf("integrity.scrub_every: %w", err)
	}
	s.balanceSchedule = text("balance.schedule")
	if s.balanceSchedule != scheduleNever && s.balanceSchedule != scheduleImmediate {
		if s.balanceWindow, err = value.ParseWindow(s.balanceSchedule); err != nil {
			return nil, fmt.Errorf("balance.schedule: %w", err)
		}
	}
	if s.balanceBudget, err = value.ParseDuration(text("balance.budget")); err != nil {
		return nil, fmt.Errorf("balance.budget: %w", err)
	}
	if s.balanceRatio, err = value.ParsePercent(text("balance.trigger.ratio_below")); err != nil {
		return nil, fmt.Errorf("balance.trigger.ratio_below: %w", err)
	}
	if s.balanceMore, err = value.ParseSize(text("balance.trigger.or_more_than")); err != nil {
		return nil, fmt.Errorf("balance.trigger.or_more_than: %w", err)
	}
	if zone := text("timezone"); zone == "local" || zone == "" {
		s.location = time.Local
	} else if s.location, err = time.LoadLocation(zone); err != nil {
		return nil, fmt.Errorf("timezone: %w", err)
	}
	if s.minFree, err = c.MinFree(); err != nil {
		return nil, err
	}
	for i := range c.Disks {
		s.disksByID[c.Disks[i].ID] = &c.Disks[i]
	}
	s.channels = alerts.Channels(c)
	s.servers = notify.Servers(c)
	return s, nil
}

// diskState is what the loop keeps of a disk between checks.
type diskState struct {
	state disks.State
	// walked says that a pass walked it since it was last found again: its watch and its branch may come back.
	walked  bool
	watched bool
	// unheard says that its watch may have missed a change since its last walk: it was not watched all along, as from
	// the start of the daemon, or its watch overflowed. The next pass tells the media servers of the folders where its
	// walk finds new copies, which nothing else told them of (specs.md §21.5).
	unheard bool
	// reset says that it went missing for a reason a USB reset gives, so each check tries the remount.
	reset bool
	// source is the device the last check that found it mounted says it was mounted from, and device what that name
	// led to then, for what tells whether the device left once it is no longer mounted (specs.md §15.13).
	source string
	device fsx.DeviceNode
	// probed says that the NTFS volume of a missing disk was read once since it went missing, and dirty that it was
	// marked dirty then (specs.md §22).
	probed, dirty bool
	// standby says that the last check found it online and asleep, and spinWritten that the catalog holds what it
	// found; counts are its whole disks' completed I/O at that check (specs.md §10).
	standby, spinWritten bool
	counts               map[string]int64
	// withheld says that the last pass kept its branch out of mergerfs's, though it was found again and walked, as it
	// holds a copy of a file whose change through another copy meanwhile is not decided yet (branch-settled).
	withheld bool
	// unneeded says that the last pass kept a failed disk's branch out of mergerfs's, as no file it holds needed it
	// (failed-branch-alone).
	unneeded bool
}

type loop struct {
	opt      *Options
	set      *settings
	log      *slog.Logger
	watcher  *watch.Watcher
	grouping *watch.Grouping
	disks    map[string]*diskState
	// seen is which disks' own marker the catalog recorded seen, as its check read it last (specs.md §10).
	seen disks.Seen
	// locks is the catalog's lock, by the catalog's path, each on a descriptor kept open (lockOf).
	locks map[string]*fsx.KeptLock

	first, reloaded, gone, back bool
	// afterPass says that the last step the loop took was a pass, a check aside: another step due then runs before a
	// pass for events or next_due alone (specs.md §15.13).
	afterPass bool
	// hashPending says that files may be waiting for their hash: set by each pass, cleared once none is left.
	hashPending bool
	// hashKeeper keeps the read of a file a slice of the hashes left at its end, for the next slice to go on with
	// (specs.md §15.13). It is let go whenever no slice is due, and before whatever takes its disk or its configuration.
	hashKeeper watch.HashKeeper
	// toRead holds the files the last pass left to read before they are decided, and readDecided says that a slice of
	// those reads left something for a pass since: copies made stale, a guard tripped, a disk lost (specs.md §15.13).
	toRead      []jobs.PendingRead
	readDecided bool
	// purgePending says that the purge of the trash stopped at its slice with entries left (specs.md §17).
	purgePending bool
	// versions counts, by disk, the versions a modification replaced that the trash purged for room before their
	// retention ended, for the alert of that (specs.md §17, §23).
	versions map[string]*purgedVersions
	// unsent holds what the last pass left to send that did not go, alertDue when it is tried again, alone, and
	// alertTries how many tries in a row left some unsent (specs.md §23).
	unsent     *alerts.Due
	alertDue   *int64
	alertTries int
	// unopened holds, by disk, the files a read could not open for a reason that says nothing of their disk, in byte
	// order, until one opens: the alerts after a pass count those that still refuse (specs.md §15.10, §23).
	unopened map[string][]string
	// scrubSpent is what the scrub spent in the stretch of its window that began at scrubOpened, and scrubIdle the
	// stretch in which it found no copy left to read: copies come due again with the next one (specs.md §16).
	scrubSpent  time.Duration
	scrubOpened int64
	scrubIdle   int64
	// scrubTaken holds the corrupt copies left in the root that the scrub took again in that stretch: each is taken
	// once a stretch, so that one that cannot go, as one whose name its trash refuses, costs a read of its healthy copy
	// a night and not one a slice. A restart takes them again (specs.md §15.13, §16).
	scrubTaken map[catalog.CorruptCopy]bool
	// backupOpened is the stretch of maintenance.window whose catalog backup was made, or tried (specs.md §9).
	backupOpened int64
	checkDue     int64
	passDue      *int64
	// closed holds what ripe groups said was closed after a write, until a pass takes it (specs.md §14.1).
	closed jobs.Closed
	// origins holds who the ripe groups say made their changes, until a pass takes them: a group is out of the grouping
	// once ripe, so a turn of the loop that does something else first, as a check, must not lose what it asks for
	// (specs.md §15.13).
	origins []string
	// heard holds what the ripe groups someone other than Atoll made ask a pass to look at, by disk, until a pass takes
	// it: their names, or the whole disk; again the names the last pass's looks limited to names left to see again; and
	// waitDisks the disks where the last pass's look found what the catalog does not hold yet, or concluded nothing of a
	// copy it no longer found. A pass for events or next_due alone looks at these, walks the disks whose watch may have
	// missed a change, and spares the others (specs.md §15.13).
	heard     map[string]watch.Heard
	again     map[string][]watch.Named
	waitDisks []string
	// older holds the disks that told a catalog older than them at a pass that failed, until a pass walks them: each
	// pass looks at them, so that it fails as that one did, and the alert of it stands (specs.md §9, §15.13, §23).
	older map[string]bool
	// olderFails counts the passes that failed in a row as the catalog is older than what a disk holds, and passHeld is
	// when the next may start for events, due or the rescan: 5 min after the first, twice as long after each, up to
	// 1 h, as an alert that did not go is tried again (specs.md §9; the maintainer, 2026-12-12). nil when the last pass
	// did not fail so.
	olderFails int
	passHeld   *int64
	// lines holds, by disk, what the last pass that walked it said of it, for the alerts after a pass that spared it.
	lines   map[string]jobs.DiskLine
	lastEnd *int64
	// lastFullEnd is when the last pass that walked every disk ended: rescan_every counts from it (specs.md §15.13).
	lastFullEnd *int64
	// smartDue is when the disks' SMART is next read: nil when it is not (specs.md §23).
	smartDue *int64
	// queues holds what each media server is to be told, by its name, and changed the folders ripe groups named,
	// until a pass takes them (specs.md §21.5).
	queues  map[string]*notify.Queue
	changed map[string]bool
	// balanceStretch is the stretch of balance.schedule whose trigger was checked last, balanceNext when "immediate"
	// checks it next, balanceWork that it held and copies are left to move, and balanceSpent what moving them spent
	// since that check (specs.md §13.3).
	balanceStretch int64
	balanceNext    int64
	balanceWork    bool
	balanceSpent   time.Duration
	// noAnswer holds the whole disks that gave no answer to CHECK POWER MODE: asked no more until the configuration is
	// read again, they count as spinning (specs.md §10).
	noAnswer map[string]bool
	// power reads the UPS, and lastPower is what the loop last made of it (specs.md §20).
	power     *power
	lastPower ups.Reading
	// mountWhys holds why a remount mounted a disk itself rather than through systemd, each said once (specs.md §15.13).
	mountWhys map[string]bool
	// mergerfs reads and writes mergerfs's runtime branches: nil for the view's own control file, or for tests one of
	// their own (specs.md §21.1).
	mergerfs branchIO
}

// branchIO reads and writes the runtime branches of the mergerfs mounted at a mount point (specs.md §21.1).
type branchIO interface {
	ReadBranches(mount string) (string, error)
	WriteBranches(mount, branches string) error
}

// viewBranches is mergerfs's own control file, through the view.
type viewBranches struct{}

func (viewBranches) ReadBranches(mount string) (string, error) {
	return view.ReadBranches(mount) //nolint:wrapcheck // the view's own error, which the caller logs
}

func (viewBranches) WriteBranches(mount, branches string) error {
	return view.WriteBranches(mount, branches) //nolint:wrapcheck // the view's own error, which the caller logs
}

// Run runs the daemon until ctx is done (specs.md §15.13). It returns ErrStartup, wrapped, when it cannot start,
// and nil once stopped.
func Run(ctx context.Context, opt Options) error {
	if opt.Log == nil {
		opt.Log = slog.Default()
	}
	set, err := readSettings(opt.Config, &opt)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStartup, err)
	}
	// The catalog must be there, and this pool's, before anything else. It is looked at as it is, no lock being held:
	// one a release before this one left is brought up to date below, under the lock, once the service manager was
	// told, since a command may hold the lock for long (specs.md §9, §25).
	behind, err := catalogBehind(ctx, set.catalog, opt.Config.PoolID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStartup, err)
	}
	grouping, err := watch.NewGrouping(set.debounce.Nanoseconds())
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStartup, err)
	}
	l := &loop{
		opt: &opt, set: set, log: opt.Log, grouping: grouping, disks: map[string]*diskState{}, first: true, closed: jobs.Closed{},
		watcher: watch.NewWatcher(watch.WatcherOptions{ViewMount: set.viewMount, Accounts: ops.TrustedOwners(set.catalog), Now: opt.Machine.Now,
			Inotify: opt.Inotify}),
		smartDue: smartFirst(opt.Machine),
		queues:   newQueues(set.servers, nil), changed: map[string]bool{}, heard: map[string]watch.Heard{}, lines: map[string]jobs.DiskLine{},
	}
	defer l.watcher.Close()
	// The read of a file a slice of the hashes left is let go with the daemon: nothing of it is persisted.
	defer l.hashKeeper.Drop()
	// The UPS is read before the first pass, so that a daemon that starts on battery starts no copy.
	l.power = newPower(opt.Log, opt.Machine.Now, opt.UPSEvery, opt.UPSDead)
	l.power.metrics = opt.Metrics
	l.recordConfig()
	l.power.configure(opt.Config)
	l.power.poll(ctx)
	l.lastPower = ups.Reading{Power: ups.Online}
	reading, stopReading := context.WithCancel(ctx)
	defer stopReading()
	go l.power.run(reading)
	l.notify("READY=1")
	if behind {
		// Nothing looks at the catalog before: what takes no lock would be refused it.
		if _, err := l.locked(ctx, func(*sql.DB) (*jobs.Outcome, error) { return nil, nil }); err != nil {
			return fmt.Errorf("%w: %w", ErrStartup, err)
		}
		l.log.Info("the catalog of a release before this one is brought up to date")
	}
	l.check(ctx)
	l.lookAtDevices(ctx)
	for id, st := range l.disks {
		if st.state != disks.Missing {
			l.watch(ctx, id)
		}
	}
	l.gone, l.back = false, false
	err = l.run(ctx)
	l.notify("STOPPING=1")
	return err
}

func (l *loop) notify(state string) {
	if err := sdNotify(state); err != nil {
		l.log.Warn("cannot tell the service manager", "state", state, "error", err)
	}
}

// takeRipe takes the groups ripe now out of the grouping, and keeps what they say until a pass takes it: the files closed
// after a write, the folders that changed, and who made the changes. It gives when the next group is due, and whether
// one waits.
func (l *loop) takeRipe(now int64) (groupNext int64, waiting bool) {
	ripe, _, groupNext, waiting := l.grouping.Ripe(now)
	for _, path := range ClosedPaths(ripe) {
		l.closed[path] = true
	}
	if len(l.queues) > 0 {
		for _, folder := range ChangedFolders(ripe) {
			l.changed[folder] = true
		}
	}
	for _, g := range ripe {
		// An overflow, or a watch that ended and began again: nothing says what it lost.
		if slices.Contains(g.Kinds, watch.KindOverflow) {
			if st := l.disks[g.Disk]; st != nil {
				st.unheard = true
			}
		}
		for _, o := range g.Origins {
			if !slices.Contains(l.origins, o) {
				l.origins = append(l.origins, o)
			}
		}
	}
	// What Atoll did itself is in its journal and its catalog: no look needs to find it.
	if l.heard == nil {
		l.heard = map[string]watch.Heard{}
	}
	watch.AddHeard(l.heard, watch.HeardNames(ripe, watch.MaxNames), watch.MaxNames)
	return groupNext, waiting
}

// run is the loop of §15.13: what Wake says is due, then a sleep until it says to look again. A battery running low
// parks it until line power is back (specs.md §20).
func (l *loop) run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			// Asked to stop: what an operation left is the reprise's at the next start.
			return nil
		default:
		}
		l.listen()
		l.powerChanged()
		if l.power.get().Power == ups.Low {
			if l.park(ctx) {
				return nil
			}
			continue
		}
		turn, done := l.power.turn(ctx)
		stop, err := l.step(ctx, turn)
		done()
		if stop || err != nil {
			return err
		}
	}
}

// step takes one turn of the loop: the step due, run under turn, which the battery running low ends as SIGTERM would,
// or a sleep until something calls for a look. It says whether the daemon was asked to stop.
func (l *loop) step(ctx, turn context.Context) (bool, error) {
	// What the local API handed comes first: it waited for the step before, as a command waits for a pass (specs.md
	// §25.1).
	if l.takeWork(turn) {
		return false, nil
	}
	now := l.opt.Machine.Now()
	groupNext, waiting := l.takeRipe(now)
	// A stretch of integrity.window in which the scrub found nothing left waits for the next one.
	nowLocal := time.Unix(0, now).In(l.set.location)
	opened := l.set.scrubWindow.Opened(nowLocal)
	idle := !opened.IsZero() && l.scrubIdle == opened.UnixNano()
	// One catalog backup a stretch of maintenance.window.
	window := l.set.window.Opened(nowLocal)
	backedUp := !window.IsZero() && l.backupOpened == window.UnixNano()
	in := WakeInput{NowNS: now, CheckDueNS: l.checkDue, First: l.first, Reloaded: l.reloaded, Gone: l.gone, Back: l.back, AfterPass: l.afterPass, PassDueNS: l.passDue, PassHeldNS: l.passHeld,
		RipeOrigins: l.origins, LastPassEndNS: l.lastFullEnd, RescanEveryNS: l.set.rescanEvery.Nanoseconds(), Window: l.set.window, Location: l.set.location,
		HashPending: l.hashPending && l.opt.Apply, HashKept: l.hashKeeper.Kept(), ChangedPending: len(l.toRead) > 0, PurgePending: l.purgePending, AlertRetryDueNS: l.alertDue,
		// A daemon in shadow mode scrubs nothing, as it would read the same copies again and again.
		ScrubPending: l.opt.Apply && l.lastEnd != nil && !idle,
		ScrubWindow:  l.set.scrubWindow, ScrubBudgetNS: l.set.scrubBudget.Nanoseconds(), ScrubSpentNS: l.scrubSpent.Nanoseconds(),
		ScrubSpentOpenedNS: l.scrubOpened, BackupPending: l.opt.Apply && l.lastEnd != nil && !backedUp, SmartDueNS: l.smartDue,
		NotifyDueNS: l.notifyDue(), BalanceDueNS: l.balanceDue(now),
		// On battery, nothing that reads or moves data in bulk starts (specs.md §20).
		OnBattery: l.power.get().Power == ups.Battery}
	if waiting {
		in.GroupDueNS = &groupNext
	}
	out, err := Wake(&in)
	if err != nil {
		return false, fmt.Errorf("daemon: %w", err)
	}
	if !out.Hash {
		// No slice of the hashes is due, as on battery: the read the last one left is let go, its copy closed, and its
		// file is read from its start once one is (specs.md §15.13, §20).
		l.hashKeeper.Drop()
	}
	if out.Check {
		l.check(turn)
		return false, nil
	}
	if len(out.Because) > 0 {
		l.pass(turn, out.Because)
		l.afterPass = true
		return false, nil
	}
	if out.Read || out.Purge || out.Alerts || out.Notify || out.Smart || out.Balance || out.Hash || out.Backup || out.Scrub {
		// The turn another step has after a pass.
		l.afterPass = false
	}
	if out.Read {
		l.readChanged(turn)
		return false, nil
	}
	if out.Purge {
		l.purgeMore(turn)
		return false, nil
	}
	if out.Alerts {
		l.resendAlerts(turn)
		return false, nil
	}
	if out.Notify {
		l.tell(turn)
		return false, nil
	}
	if out.Smart {
		l.readSmart(turn)
		return false, nil
	}
	if out.Balance {
		l.balance(turn)
		return false, nil
	}
	if out.Hash {
		l.hash(turn, out.HashKeptOnly)
		return false, nil
	}
	if out.Backup {
		l.backup(turn, window.UnixNano())
		return false, nil
	}
	if out.Scrub {
		l.scrub(turn, out.ScrubOpenedNS)
		return false, nil
	}
	timer := time.NewTimer(time.Duration(out.WakeNS - now))
	select {
	case <-ctx.Done():
		timer.Stop()
		return true, nil
	case e := <-l.watcher.Events():
		timer.Stop()
		l.add(e)
	case <-l.opt.Reload:
		timer.Stop()
		l.reload()
	case w := <-l.opt.Catalog:
		timer.Stop()
		l.runWork(turn, w)
	case <-l.power.signal():
		timer.Stop()
	case <-timer.C:
	}
	return false, nil
}

// reload reads the configuration again (specs.md §15.13). One that does not load is left aside, and the one read
// before stays; one that does takes effect at once, with a check, then a pass.
func (l *loop) reload() {
	if l.opt.Load == nil {
		return
	}
	c, err := l.opt.Load()
	if err != nil {
		l.log.Warn("the configuration did not load: the one read before stays", "error", err)
		return
	}
	set, err := readSettings(c, l.opt)
	if err != nil {
		l.log.Warn("the configuration did not load: the one read before stays", "error", err)
		return
	}
	l.opt.Config, l.set = c, set
	// The read of a file a slice of the hashes left belongs to the configuration read before: its file is read from
	// its start.
	l.hashKeeper.Drop()
	l.queues = newQueues(set.servers, l.queues)
	// What was made from the configuration read before takes the new one too: the groups that wait are ripe by the
	// new debounce, and the view's process is told by the new mount (specs.md §15.1).
	if err := l.grouping.SetDebounce(set.debounce.Nanoseconds()); err != nil {
		l.log.Warn("the debounce read before stays", "error", err)
	}
	l.watcher.SetViewMount(set.viewMount)
	for id := range l.disks {
		if set.disksByID[id] == nil {
			l.unwatch(id)
			delete(l.disks, id)
		}
	}
	l.reloaded = true
	l.recordConfig()
	l.power.configure(c)
	// A disk that gave no answer to CHECK POWER MODE is asked again, as one a configuration read again may name.
	clear(l.noAnswer)
	l.checkDue = l.opt.Machine.Now()
	if l.smartDue == nil {
		l.smartDue = smartFirst(l.opt.Machine)
	}
	l.log.Info("the configuration was read again", "disks", len(c.Disks))
}

// listen takes, without waiting, what the watcher and SIGHUP said since the last turn. The sleep is not the only time
// they are heard: a step due turn after turn, as the hashes of a large pool's new files are slice after slice, would
// keep every change and every reload waiting until it is over, the watcher's queue filling meanwhile (specs.md
// §15.13).
func (l *loop) listen() {
	for {
		select {
		case e := <-l.watcher.Events():
			l.add(e)
		case <-l.opt.Reload:
			l.reload()
		default:
			return
		}
	}
}

// add puts an event, and every other already waiting, in its group.
func (l *loop) add(e watch.Event) {
	for {
		if err := l.grouping.Add(e); err != nil {
			l.log.Warn("an event the grouping refused", "disk", e.Disk, "error", err)
		}
		select {
		case e = <-l.watcher.Events():
		default:
			return
		}
	}
}

// check runs the mount check of every disk, follows what changed, and tries the remount of a disk a USB reset
// took (specs.md §15.13).
func (l *loop) check(ctx context.Context) {
	// From its end: a check that took longer than the time between two, as one that waited for a remount, would
	// otherwise be due again at once, and it comes before every pass.
	defer func() { l.checkDue = l.opt.Machine.Now() + l.set.checkEvery.Nanoseconds() }()
	verdicts, err := disks.CheckAllKnown(ctx, l.opt.Machine, l.opt.Config.Disks, l.opt.Config.PoolID, l.markersSeen(ctx), l.held())
	if err != nil {
		l.log.Warn("the mount check stopped", "error", err)
		return
	}
	for i := range l.opt.Config.Disks {
		d, v := &l.opt.Config.Disks[i], verdicts[i]
		st := l.disks[d.ID]
		if st == nil {
			st = newDiskState(v.State)
			l.disks[d.ID] = st
			if v.State == disks.Missing {
				l.log.Warn("a disk is missing", "disk", d.ID, "reason", v.Reason, "message", v.Message)
			}
		}
		switch {
		case d.State == config.DiskFailed:
			// Nothing reads or writes it: going and coming back calls for no pass.
		case st.state != disks.Missing && v.State == disks.Missing:
			l.gone = true
			st.walked, st.reset = false, l.resetFor(d.ID, st, v.Reason)
			l.unwatch(d.ID)
			l.log.Warn("a disk went missing", "disk", d.ID, "reason", v.Reason, "message", v.Message)
		case st.state == disks.Missing && v.State != disks.Missing:
			l.back = true
			st.walked, st.reset = false, false
			l.log.Info("a disk is back", "disk", d.ID, "state", v.State)
		case st.state != v.State:
			l.log.Info("a disk changed state", "disk", d.ID, "from", st.state, "to", v.State, "reason", v.Reason)
		}
		st.state = v.State
		if v.State != disks.Missing {
			l.noteDevice(st, v.Source)
		}
		l.spin(d, st)
		l.probeDirty(d, st)
		if remountWanted(d, st) {
			l.remount(ctx, d)
		}
		if st.watched && st.state != disks.Missing && d.State != config.DiskFailed && !l.watcher.Alive(d.ID) {
			l.rearm(ctx, d.ID)
		}
	}
	l.recordSpin(ctx)
	l.recordDisks(true)
}

// markersSeen reads which disks' own marker the catalog records seen, which the check asks of each disk (specs.md §10):
// what it read last when the catalog cannot be read now, so that a disk whose marker went stays missing.
func (l *loop) markersSeen(ctx context.Context) disks.Seen {
	db, err := catalog.OpenPoolAsItIs(ctx, l.set.catalog, l.opt.Config.PoolID)
	if err == nil {
		var seen map[string]string
		seen, err = catalog.MarkersSeen(ctx, db)
		_ = db.Close()
		if err == nil {
			l.seen = disks.Seen(seen)
		}
	}
	if err != nil {
		l.log.Warn("which disks' own marker was seen is not read now: the check takes what it read last", "error", err)
	}
	return l.seen
}

// rearm watches again a disk whose watch ended while the disk stayed there: its reader stopped on an error, or the
// disk was unmounted and mounted again between two checks, which found it mounted both times, while the kernel's
// marks went with the filesystem that was unmounted (specs.md §15.1). What changed meanwhile was heard by nobody: the
// disk is looked at whole, as after an overflow, once it is watched again.
func (l *loop) rearm(ctx context.Context, id string) {
	said := []any{"disk", id}
	if why := l.watcher.Ended(id); why != nil {
		// What its source said, as a folder it could not watch: a watch that went deaf said nothing.
		said = append(said, "error", why)
	}
	l.log.Warn("the watch of a disk ended: it is watched again, and the disk looked at whole", said...)
	l.unwatch(id)
	l.watch(ctx, id)
	l.add(watch.Event{Disk: id, Kind: watch.KindOverflow, Origin: watch.OriginUnknown, AtNS: l.opt.Machine.Now()})
}

// resetFor says whether a disk that went missing for reason was taken by a USB reset, so that each check tries the
// remount (specs.md §15.13): a reason a USB reset gives, or not-mounted when the device it was mounted from left, as
// when systemd itself unmounts an idle /etc/fstab mount whose device went. An administrator's umount leaves the
// device where it was, and nothing tells of a disk the daemon never found mounted.
func (l *loop) resetFor(id string, st *diskState, reason disks.Reason) bool {
	if slices.Contains(l.set.resetReasons, reason) {
		return true
	}
	ident, ok := l.opt.Machine.(disks.DeviceIdentifier)
	if reason != disks.NotMounted || st.source == "" || !ok {
		return false
	}
	now, err := ident.DeviceNode(st.source)
	switch {
	case err != nil:
		l.log.Warn("a disk is no longer mounted, and whether its device left cannot be told: it is not mounted again",
			"disk", id, "device", st.source, "error", err)
		return false
	case !disks.DeviceLeft(st.device, now):
		return false
	}
	l.log.Warn("a disk is no longer mounted and its device left, as after a USB reset", "disk", id, "device", st.source)
	return true
}

// noteDevice keeps what the device a disk is mounted from leads to, for what tells, once the disk is no longer
// mounted, whether that device left (specs.md §15.13). It reads a name under /dev and a file of /sys: no disk wakes.
func (l *loop) noteDevice(st *diskState, source string) {
	st.source, st.device = "", fsx.DeviceNode{}
	ident, ok := l.opt.Machine.(disks.DeviceIdentifier)
	if !ok || !strings.HasPrefix(source, "/") {
		return
	}
	if node, err := ident.DeviceNode(source); err == nil {
		st.source, st.device = source, node
	}
}

// held gives the disks the loop holds missing. Its check finds one again only by a confirmation that passes, read at
// once: a mount answers the check from the cache while its device fails every read, and a disk taken back on that
// answer would have no remount tried, and a pass called for it at each check, which loses it again (specs.md §10,
// §15.13; the maintainer, 2026-12-09).
func (l *loop) held() disks.Held {
	held := disks.Held{}
	for id, st := range l.disks {
		if st.state == disks.Missing {
			held[id] = true
		}
	}
	return held
}

// remountWanted says whether to try the remount of a disk: missing for a reason a USB reset gives, not failed, and
// not with a volume marked dirty, which Linux mounts only by force (specs.md §10, §22).
func remountWanted(d *config.Disk, st *diskState) bool {
	return st.state == disks.Missing && st.reset && d.State != config.DiskFailed && !st.dirty
}

// remount mounts again a disk a USB reset took, through its fstab entry (specs.md §15.13): umount -l, then systemd
// starts the disk's mount unit, so that what the mount starts, as ntfs-3g's FUSE process, belongs to that unit and not
// to the daemon's service. Where systemd cannot or will not, the daemon runs mount itself, as before.
func (l *loop) remount(ctx context.Context, d *config.Disk) {
	if !l.set.remount || !l.opt.Apply {
		return
	}
	table, err := fsx.ReadFile(l.set.fstab)
	if err != nil || !fstabHas(table, d.Mount) {
		return
	}
	unit, why, detail := l.mountUnitOf(ctx, d)
	// A copy a slice of the hashes left open would hold the filesystem that is unmounted.
	l.hashKeeper.Drop()
	if out, err := l.command(ctx, "umount", "-l", d.Mount); err != nil {
		l.log.Info("umount before the remount", "disk", d.ID, "error", err, "output", string(out))
	}
	if unit != "" {
		if why, detail = l.startUnit(ctx, d, unit); why == "" {
			return
		}
	}
	l.mountsItself(ctx, d, why, detail)
	args := []string{d.Mount}
	if l.set.fstab != machineSystemd.fstab {
		args = []string{"-T", l.set.fstab, d.Mount}
	}
	if out, err := l.command(ctx, "mount", args...); err != nil {
		l.log.Warn("the remount failed", "disk", d.ID, "error", err, "output", string(out))
		return
	}
	l.log.Info("remounted after a reset", "disk", d.ID, "mount", d.Mount)
}

// remountWait is how long each command of the remount may take: remountTimeout, or a test's own.
func (l *loop) remountWait() time.Duration {
	if l.set.remountWait > 0 {
		return l.set.remountWait
	}
	return remountTimeout
}

// command runs a command of the remount and gives what it wrote. Past remountWait it is killed, with what it
// started, and is waited for no longer than remountLinger: the next check tries again (specs.md §15.13).
func (l *loop) command(ctx context.Context, name string, args ...string) ([]byte, error) {
	return l.runCommand(ctx, true, name, args...)
}

// output runs a command as command does, and gives what it wrote to its standard output alone; its error holds what
// it wrote to its standard error.
func (l *loop) output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return l.runCommand(ctx, false, name, args...)
}

func (l *loop) runCommand(ctx context.Context, combined bool, name string, args ...string) ([]byte, error) {
	wait := l.remountWait()
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	// A group of its own, so that the kill reaches the helpers mount starts, as mount.ntfs-3g.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = remountLinger
	var out []byte
	var err error
	if combined {
		out, err = cmd.CombinedOutput()
	} else {
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err = cmd.Output()
		if err != nil && stderr.Len() > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
	}
	if err != nil && ctx.Err() != nil {
		return out, fmt.Errorf("no answer within %v: %w", wait, err)
	}
	return out, err //nolint:wrapcheck // the command's own error, which the caller logs
}

func (l *loop) watch(ctx context.Context, id string) {
	st, d := l.disks[id], l.set.disksByID[id]
	if st == nil || d == nil || st.watched || d.State == config.DiskFailed {
		return
	}
	how, err := l.watcher.Watch(ctx, d, watch.LimitsOf(l.opt.Config, d))
	if err != nil {
		l.log.Warn("cannot watch a disk: only passes will see it", "disk", id, "error", err)
		return
	}
	st.watched = true
	l.log.Info("watching a disk", "disk", id, "how", how)
}

func (l *loop) unwatch(id string) {
	l.watcher.Stop(id)
	if st := l.disks[id]; st != nil {
		st.watched, st.unheard = false, true
	}
}

// newDiskState is what the loop first keeps of a disk: nothing heard what changed on it while the daemon was stopped.
func newDiskState(state disks.State) *diskState {
	return &diskState{state: state, unheard: true}
}

// walked records that a pass walked a disk: what changes on it from then on, its watch hears, if it has one. One that
// begins after the pass hears nothing of what changed in between. A disk walked names nothing past the catalog: it
// tells a catalog older than it no more (specs.md §9).
func (l *loop) walked(id string) {
	if st := l.disks[id]; st != nil {
		st.walked, st.unheard = true, !st.watched
	}
	delete(l.older, id)
}

// scope gives the disks a pass walks, nil for every disk (specs.md §15.13). A pass whose every reason is events or due
// walks the disks of the ripe groups, those where the last pass found what the catalog does not hold yet, and those
// whose watch may have missed a change: not watched all along since their last walk, or not walked since they were
// found, and those that told a catalog older than them at a pass that failed since their last walk. It spares the others, watched all along and heard of nothing, whose copies are as the catalog says. Any other
// reason walks every disk, and so does a daemon in shadow mode, which records nothing a later pass could start from.
func (l *loop) scope(because []string) jobs.Scope {
	if !l.opt.Apply || len(because) == 0 || slices.ContainsFunc(because, func(r string) bool { return r != BecauseEvents && r != BecauseDue }) {
		return nil
	}
	scope := jobs.Scope{}
	for id, h := range l.heard {
		if h.Whole {
			scope[id] = jobs.Whole
		} else {
			scope.Add(id, h.Names)
		}
	}
	scope.AddAgain(l.again, l.grouping)
	for _, id := range l.waitDisks {
		scope[id] = jobs.Whole
	}
	for i := range l.opt.Config.Disks {
		id := l.opt.Config.Disks[i].ID
		if st := l.disks[id]; st == nil || st.unheard || !st.watched || !st.walked || l.older[id] {
			scope[id] = jobs.Whole
		}
	}
	// So many names cost more than a walk of the disk.
	for id, looking := range scope {
		if len(looking.Names) > watch.MaxNames {
			scope[id] = jobs.Whole
		}
	}
	return scope
}

// pass runs one pass of §15.12 under the catalog's lock, then puts the runtime branches right.
func (l *loop) pass(ctx context.Context, because []string) {
	start := l.opt.Machine.Now()
	l.first, l.reloaded, l.gone, l.back = false, false, false, false
	// The pass walks every disk a ripe group told of, which takes in every change those groups said.
	l.origins = nil
	scope := l.scope(because)
	if scope == nil {
		l.log.Info("a pass begins", "because", because)
	} else {
		l.log.Info("a pass begins", "because", because, "walks", slices.Sorted(maps.Keys(scope)))
	}
	// The sink counts what the pass did instead of keeping each line: a pass over a whole pool would not fit in the
	// memory of specs.md §26.
	unheard := map[string]bool{}
	for id, st := range l.disks {
		if st.unheard {
			unheard[id] = true
		}
	}
	sink := &passSink{folders: map[string]bool{}, unheard: unheard}
	var due *alerts.Due
	var count *passCount
	outcome, err := l.locked(ctx, func(db *sql.DB) (*jobs.Outcome, error) {
		// A pass reads no file whole: what must be read to be decided is read after it, by slices (specs.md §15.13).
		outcome, err := jobs.RunLaterOn(ctx, db, l.opt.Config, l.opt.Machine, l.opt.Apply, sink, l.closed, scope, l.power.onBattery, slices.Sorted(maps.Keys(l.older)))
		if err != nil {
			return nil, err
		}
		for _, line := range outcome.Disks {
			st := l.disks[line.ID]
			switch {
			case st == nil, line.Spared, line.Partial:
			case line.Walked:
				l.walked(line.ID)
			case line.Verdict.State == disks.Missing && st.state != disks.Missing:
				// A device that fails still answers the mount check from the cache: only the pass's confirmation
				// finds it, and the pass has recorded it already.
				st.state, st.walked, st.reset = disks.Missing, false, l.resetFor(line.ID, st, line.Verdict.Reason)
				l.unwatch(line.ID)
				l.log.Warn("a disk went missing", "disk", line.ID, "reason", line.Verdict.Reason, "message", line.Verdict.Message)
			}
		}
		if outcome.ClockBehindNS != 0 {
			// The clock guard stands (specs.md §15.6): the alert says it once, the log at each pass.
			l.log.Warn("the clock is behind the newest time the catalog saw: no changed copy is judged, nothing leaves the trash for its age",
				"newest", time.Unix(0, outcome.ClockBehindNS).UTC().Format(time.RFC3339))
		}
		l.branches(ctx, db, outcome.Unsettled)
		l.purge(ctx, db)
		due = l.prepareAlerts(ctx, db, l.withLastLines(outcome), &sink.refused)
		count = l.countForMetrics(ctx, db)
		return outcome, nil
	})
	end := l.opt.Machine.Now()
	l.lastEnd = &end
	if err != nil {
		if ctx.Err() == nil {
			l.passFailed(ctx, end, err)
		}
		return
	}
	l.olderFails, l.passHeld = 0, nil
	// What the ripe groups told of, the pass looked at; what its looks left, the next one looks at again.
	clear(l.heard)
	l.again = jobs.StillWaiting(outcome.Again, l.again, l.grouping)
	// A look limited to names that concluded nothing of a copy it no longer found leaves its disk to a walk of the
	// whole disk, as what its look found waits for one (specs.md §15.13).
	l.waitDisks = append(slices.Clip(outcome.WaitDisks), outcome.Whole...)
	if !slices.ContainsFunc(outcome.Disks, func(line jobs.DiskLine) bool { return line.Spared || line.Partial }) {
		l.lastFullEnd = &end
	}
	// What the watcher saw closed served this pass, and what changed goes to the media servers.
	l.closed = jobs.Closed{}
	l.queueFolders(sink.folders)
	l.passDue = nil
	l.hashPending = true
	// What this pass left to read is all there is to read: what an earlier one left and is still changed, it found again.
	l.toRead, l.readDecided = outcome.ToRead, false
	if outcome.NextDue.Valid {
		next := outcome.NextDue.Int64
		l.passDue = &next
	}
	for id, st := range l.disks {
		if st.walked && st.state != disks.Missing {
			l.watch(ctx, id)
		}
	}
	l.log.Info("a pass ended", "because", because, "seconds", float64(end-start)/1e9, "decisions", sink.decisions,
		"operations", sink.operations, "waiting", outcome.Waiting, "partial", outcome.Partial, "held", outcome.Held)
	// A disk the pass found missing is missing in the metrics too, before the next check.
	l.recordDisks(false)
	l.recordPass(start, end, outcome, sink, count)
	l.sendAlerts(ctx, due)
	l.remindAt(due)
	if l.opt.OnPass != nil {
		l.opt.OnPass(because, outcome)
	}
}

// passFailed takes in a pass that failed as it ended: the next is tried again a minute later. One that failed as the
// catalog is older than what a disk holds fails so until a rebuild: a daemon that records nothing more must reach its
// user (specs.md §9, §23; the maintainer, 2026-12-10), and the next waits longer each time, 5 min after the first,
// twice as long after each, up to 1 h, as each would read the disks again to fail the same way: events, due and the
// rescan start none before then (the maintainer, 2026-12-12).
func (l *loop) passFailed(ctx context.Context, end int64, err error) {
	l.opt.Metrics.Update(func(s *metrics.Snapshot) { s.PassFailures++ })
	retry := end + retryAfter.Nanoseconds()
	l.passDue, l.passHeld = &retry, nil
	l.log.Error("the pass failed", "error", err)
	var older *watch.OlderError
	if errors.As(err, &older) {
		l.olderFails++
		held := end + alerts.RetryAfter(l.olderFails).Nanoseconds()
		l.passDue, l.passHeld = &held, &held
		l.alertOlder(ctx, older)
	}
}

// withLastLines gives the outcome the alerts are worked out from (specs.md §23): a disk the pass spared says what the
// last pass that walked it said, the names its walk could not reach among them, with the verdict of its mount check now,
// so that an alert holds until a walk says otherwise. It keeps what each walk said of a disk for later.
func (l *loop) withLastLines(outcome *jobs.Outcome) *jobs.Outcome {
	if l.lines == nil {
		l.lines = map[string]jobs.DiskLine{}
	}
	spared := false
	for _, line := range outcome.Disks {
		if line.Spared || line.Partial {
			spared = true
			continue
		}
		l.lines[line.ID] = jobs.DiskLine{ID: line.ID, Verdict: line.Verdict, Walked: line.Walked, Refused: line.Refused, RefusedFirst: line.RefusedFirst,
			TooLong: line.TooLong, TooLongFirst: line.TooLongFirst}
	}
	if !spared {
		return outcome
	}
	merged := *outcome
	merged.Disks = make([]jobs.DiskLine, len(outcome.Disks))
	for i, line := range outcome.Disks {
		merged.Disks[i] = line
		if last, ok := l.lines[line.ID]; ok && (line.Spared || line.Partial) {
			last.Verdict = line.Verdict
			merged.Disks[i] = last
		}
	}
	return &merged
}

// passSink counts what a pass decided and did, and keeps the names a driver refused and the folders its operations
// changed.
type passSink struct {
	decisions, operations int64
	// ops counts the operations by kind and outcome, for the metrics (specs.md §23.1).
	ops     map[[2]string]int64
	refused alerts.Refused
	folders map[string]bool
	// unheard holds the disks whose watch may have missed a change since their last walk.
	unheard map[string]bool
}

// Disks keeps the folders where the pass's walks found new copies on a disk whose watch may have missed them: a file
// written straight to a disk while the daemon was stopped, which no rename or deletion tells the media servers of. On
// a disk watched all along, the watcher heard it, and its group told of it, or not, by who made it (specs.md §21.5).
func (s *passSink) Disks(lines []jobs.DiskLine) error {
	for i := range lines {
		if !s.unheard[lines[i].ID] {
			continue
		}
		for _, folder := range lines[i].NewFolders {
			if s.folders != nil {
				s.folders[folder] = true
			}
		}
	}
	return nil
}

func (s *passSink) Decision(*jobs.Decision) error {
	s.decisions++
	return nil
}

func (s *passSink) Operation(op *jobs.Operation) error {
	s.operations++
	if s.ops == nil {
		s.ops = map[[2]string]int64{}
	}
	s.ops[[2]string{op.Kind, op.Outcome}]++
	for _, f := range OperationFolders(op) {
		if s.folders != nil {
			s.folders[f] = true
		}
	}
	if op.Outcome == trash.OutcomeNameRefused {
		// A rename was refused its new name, a copy its own.
		name := op.Path
		if op.To != "" {
			name = op.To
		}
		s.refused.Add(name)
	}
	return nil
}

// prepareAlerts works out, under the catalog's lock, the alerts a pass leaves to send (specs.md §23). With no
// channel set, the table alerts stays as it is, so that a channel set later hears of what holds then.
func (l *loop) prepareAlerts(ctx context.Context, db *sql.DB, outcome *jobs.Outcome, refused *alerts.Refused) *alerts.Due {
	// The metrics give what holds whether or not a channel is set (specs.md §23.1).
	if len(l.set.channels) == 0 && l.opt.Metrics == nil {
		return nil
	}
	now := l.opt.Machine.Now()
	facts, err := alerts.Gather(ctx, db, l.opt.Config, now, outcome, refused)
	if err == nil {
		facts.Dirty = l.dirtyDisks()
		facts.Foreign = l.foreignWorkdirs(outcome)
		facts.Unopened = l.stillUnopened()
		facts.Versions = l.versionsPurged(now)
		if l.power.get().Unreachable {
			facts.UPSUnreachable, _ = l.opt.Config.Effective()["ups.nut"].(string)
		}
		// A trash that a purge still under way will bring back under its limit is not full: only one that stays over
		// once everything due is gone is told of (specs.md §23).
		if l.purgePending && len(facts.TrashFull) > 0 {
			var full map[string]bool
			if full, err = trash.FullOncePurged(ctx, db, l.opt.Config, now); err == nil {
				facts.TrashFull = slices.DeleteFunc(facts.TrashFull, func(t alerts.TrashFull) bool { return !full[t.ID] })
			}
		}
	}
	if err == nil {
		l.recordAlerts(alerts.Holdings(facts))
		if len(l.set.channels) == 0 {
			return nil
		}
		var due *alerts.Due
		if due, err = alerts.Prepare(ctx, db, facts, now, l.opt.Apply); err == nil {
			if l.opt.Apply {
				return due
			}
			for _, m := range due.Messages {
				l.log.Info("an alert is due; a dry run sends none", "key", m.Key, "title", m.Title)
			}
			return nil
		}
	}
	if ctx.Err() == nil {
		l.log.Warn("the alerts could not be worked out: the next pass tries again", "error", err)
	}
	return nil
}

// alertOlder takes in that a pass failed as the catalog is older than what a disk holds: each pass looks at that disk
// from then on, until one walks it, and the alert of it is raised, the one condition such a pass tells of (specs.md
// §9, §15.13, §23). The others stay as the last pass worked them out, in the table and in the metrics. It is sent
// once, then every 24 h while passes fail so; one that does not go is tried again alone, with what waited, as any
// alert is, not by each pass that fails. A daemon in shadow mode sends nothing.
func (l *loop) alertOlder(ctx context.Context, older *watch.OlderError) {
	if l.older == nil {
		l.older = map[string]bool{}
	}
	l.older[older.Disk] = true
	l.opt.Metrics.Update(func(s *metrics.Snapshot) {
		if !slices.ContainsFunc(s.Alerts, func(a metrics.Alert) bool { return a.Key == alerts.KeyCatalogOlder }) {
			s.Alerts = append(s.Alerts, metrics.Alert{Key: alerts.KeyCatalogOlder, Count: 1})
		}
	})
	if len(l.set.channels) == 0 || !l.opt.Apply {
		return
	}
	var due *alerts.Due
	if _, err := l.locked(ctx, func(db *sql.DB) (*jobs.Outcome, error) {
		var err error
		due, err = alerts.PrepareOlder(ctx, db, older.Names, l.opt.Machine.Now())
		return nil, err
	}); err != nil {
		if ctx.Err() == nil {
			l.log.Warn("the alert of a catalog older than a disk could not be worked out: the next pass tries again", "error", err)
		}
		return
	}
	if len(due.Messages) == 0 || l.unsent.Holds(alerts.KeyCatalogOlder) {
		return
	}
	due = l.unsent.With(due)
	l.unsent, l.alertDue = nil, nil
	l.trySend(ctx, due)
}

// sendAlerts sends what a pass left to send, outside the catalog's lock, then records what went under it. What an
// earlier pass left unsent is this pass's to say again, or not: its conditions were worked out again.
func (l *loop) sendAlerts(ctx context.Context, due *alerts.Due) {
	l.unsent, l.alertDue = nil, nil
	if due == nil || len(due.Messages) == 0 {
		l.alertTries = 0
		return
	}
	l.trySend(ctx, due)
}

// resendAlerts tries again, alone, the alerts that did not go (specs.md §23): no pass, which would walk every disk
// for a server that is down, and their text is the last pass's.
func (l *loop) resendAlerts(ctx context.Context) {
	due := l.unsent
	l.unsent, l.alertDue = nil, nil
	if due != nil && len(due.Messages) > 0 {
		l.trySend(ctx, due)
	}
}

// trySend sends alerts, records those that went, and keeps the others for another try: 5 minutes later, then twice as
// long after each try that leaves some unsent, up to an hour, so that a server down for days is not asked 288 times
// a day.
func (l *loop) trySend(ctx context.Context, due *alerts.Due) {
	sent := alerts.SendAll(ctx, l.set.channels, due.Messages, func(m *alerts.Message, c alerts.Channel, err error) {
		if ctx.Err() == nil {
			l.log.Warn("an alert could not be sent: it is tried again alone", "key", m.Key, "channel", c.Name(), "error", err)
		}
	})
	for _, key := range sent {
		l.log.Info("an alert was sent", "key", key)
	}
	if len(sent) > 0 {
		if _, err := l.locked(ctx, func(db *sql.DB) (*jobs.Outcome, error) { return nil, alerts.Record(ctx, db, due, sent) }); err != nil && ctx.Err() == nil {
			l.log.Warn("the alerts sent could not be recorded: they may be sent again", "error", err)
		}
	}
	if len(sent) == len(due.Messages) {
		l.alertTries = 0
		return
	}
	l.alertTries++
	l.unsent = due.Unsent(sent)
	again := l.opt.Machine.Now() + alerts.RetryAfter(l.alertTries).Nanoseconds()
	l.alertDue = &again
}

// remindAt brings a pass when the next reminder of an alert is due, 24 h after it was last sent (specs.md §23): on a
// pool where nothing changes, nothing else brings one before the next rescan, and a disk away was told of once.
func (l *loop) remindAt(due *alerts.Due) {
	if due == nil || due.RemindNS == 0 {
		return
	}
	if l.passDue == nil || *l.passDue > due.RemindNS {
		at := due.RemindNS
		l.passDue = &at
	}
}

// readChanged reads, for a slice of time and under the catalog's lock, the changed copies the last pass left, and
// decides their files as a pass would have (specs.md §15.4, §15.13). A slice runs no job: once nothing is left to read,
// a pass follows when a slice left it something, the copies a modification made stale, a guard that tripped, a disk
// lost or a copy found corrupt, and its alerts with it. What a slice could not decide is the next pass's to find again.
func (l *loop) readChanged(ctx context.Context) {
	sink := &passSink{folders: map[string]bool{}}
	var left []jobs.PendingRead
	outcome, err := l.locked(ctx, func(db *sql.DB) (*jobs.Outcome, error) {
		outcome, rest, err := jobs.ReadChanged(ctx, db, l.opt.Config, l.opt.Machine, sink, l.toRead, l.opt.Machine.Now()+hashSlice.Nanoseconds())
		left = rest
		return outcome, err
	})
	now := l.opt.Machine.Now()
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		// The pass finds again what is still changed.
		l.toRead = nil
		retry := now + retryAfter.Nanoseconds()
		if l.passDue == nil || *l.passDue > retry {
			l.passDue = &retry
		}
		l.log.Warn("reading the changed copies failed: a pass tries again", "error", err)
		return
	}
	l.queueFolders(sink.folders)
	l.opt.Metrics.Update(func(s *metrics.Snapshot) {
		s.AddOperations(sink.ops)
		s.CopiedBytes += outcome.Copied
	})
	l.toRead = left
	l.readDecided = l.readDecided || sink.decisions > 0 || outcome.Held || outcome.Partial || outcome.FoundCorrupt
	if sink.decisions > 0 || sink.operations > 0 || outcome.Held {
		l.log.Info("changed copies were read", "decisions", sink.decisions, "operations", sink.operations, "left", len(left), "waiting", outcome.Waiting,
			"partial", outcome.Partial, "held", outcome.Held)
	}
	if outcome.NextDue.Valid && (l.passDue == nil || *l.passDue > outcome.NextDue.Int64) {
		next := outcome.NextDue.Int64
		l.passDue = &next
	}
	if len(left) == 0 && l.readDecided {
		l.readDecided = false
		l.passDue = &now
	}
}

// hash reads new files' hashes for a slice of time, under the catalog's lock (specs.md §15.13). The slice may end
// inside a file, whose read is kept for the next one, so that no command waits for the read of a whole file; with
// keptOnly it goes on with that read and starts no file.
func (l *loop) hash(ctx context.Context, keptOnly bool) {
	var out *watch.HashSlice
	_, err := l.locked(ctx, func(db *sql.DB) (*jobs.Outcome, error) {
		var err error
		out, err = l.hashKeeper.HashNew(ctx, db, l.opt.Config, l.opt.Machine, l.opt.Machine.Now()+hashSlice.Nanoseconds(), !keptOnly)
		return nil, err
	})
	if err != nil {
		l.hashKeeper.Drop()
		if ctx.Err() == nil {
			l.log.Warn("reading new files' hashes failed: the next pass tries again", "error", err)
		}
		l.hashPending = false
		return
	}
	l.hashPending = out.Left
	l.keepUnopened(out.Refused)
	if out.Found {
		// A copy found corrupt, as one that cannot be read on a disk that confirms: a pass is due, whose alerts tell of
		// it, and whose plan no longer counts on that copy (specs.md §16, §23). The slices after it read nothing of it.
		now := l.opt.Machine.Now()
		l.passDue = &now
	}
}

// unopenedKept is how many files a read could not open the daemon keeps for a disk. Past it, the alert tells of that
// many: a whole disk that refuses would otherwise be kept name by name.
const unopenedKept = 1000

// keepUnopened keeps the files a read could not open, by disk, and brings a pass when one is new, whose alerts tell
// of them (specs.md §15.13, §23): nothing else tells of a file that is never hashed, or of a copy that is never
// verified. The slices that follow that pass try the same files again, find nothing new, and bring none.
func (l *loop) keepUnopened(refused map[string][]string) {
	found := false
	for id, names := range refused {
		for _, name := range names {
			kept := l.unopened[id]
			at, has := slices.BinarySearch(kept, name)
			if has || len(kept) >= unopenedKept {
				continue
			}
			if l.unopened == nil {
				l.unopened = map[string][]string{}
			}
			l.unopened[id] = slices.Insert(kept, at, name)
			found = true
		}
	}
	if found {
		now := l.opt.Machine.Now()
		l.passDue = &now
	}
}

// stillUnopened asks again of each file kept as one a read could not open, and gives those that still refuse, by
// disk, for the alerts. One that opens, or whose name is gone, is told of no more, nor is a disk the configuration no
// longer lists. A disk that is missing says nothing now, and what is known of it is kept.
func (l *loop) stillUnopened() map[string][]string {
	told := map[string][]string{}
	for id, names := range l.unopened {
		d := l.set.disksByID[id]
		if d == nil {
			delete(l.unopened, id)
			continue
		}
		if st := l.disks[id]; st == nil || st.state == disks.Missing {
			continue
		}
		root, err := l.opt.Machine.OpenRoot(d.Mount, d.Root)
		if err != nil {
			continue
		}
		still := names[:0]
		for _, name := range names {
			f, err := fsx.OpenFileAt(root, name)
			switch {
			case err == nil:
				// A file only opened, whose close failing changes nothing.
				_ = f.Close()
			case fsx.IsUnreadableName(err):
			default:
				still = append(still, name)
			}
		}
		_ = root.Close()
		if len(still) == 0 {
			delete(l.unopened, id)
			continue
		}
		l.unopened[id] = still
		told[id] = still
	}
	return told
}

// scrub reads the copies due for a slice of time, under the catalog's lock, within what is left of the budget of the
// stretch of integrity.window that began at opened, and moves a corrupt copy to the trash when another is healthy:
// starting the daemon is the consent (specs.md §15.13, §16). The corrupt copies an earlier scrub left in the root come
// first, each once a stretch. A corrupt copy found, repaired or moved brings a pass, which sends its alert, and makes
// the copy moved again.
func (l *loop) scrub(ctx context.Context, opened int64) {
	if l.scrubOpened != opened {
		l.scrubOpened, l.scrubSpent, l.scrubTaken = opened, 0, nil
	}
	slice := min(hashSlice, l.set.scrubBudget-l.scrubSpent)
	start := l.opt.Machine.Now()
	var out *jobs.ScrubOutcome
	_, err := l.locked(ctx, func(db *sql.DB) (*jobs.Outcome, error) {
		var err error
		out, err = jobs.Scrub(ctx, db, l.opt.Config, l.opt.Machine, jobs.ScrubOptions{Budget: slice, Apply: true, Quarantine: true, Taken: l.scrubTaken})
		return nil, err
	})
	l.scrubSpent += time.Duration(l.opt.Machine.Now() - start)
	if err != nil {
		if ctx.Err() == nil {
			l.log.Warn("the scrub failed: it goes on later", "error", err)
			// Within the budget still, but not at once: a slice of the budget is spent.
			l.scrubSpent += hashSlice
		}
		return
	}
	l.recordScrub(out)
	for _, cc := range out.Taken {
		if l.scrubTaken == nil {
			l.scrubTaken = map[catalog.CorruptCopy]bool{}
		}
		l.scrubTaken[cc] = true
	}
	left, corrupt := false, 0
	refused := map[string][]string{}
	for i := range out.Disks {
		d := &out.Disks[i]
		left = left || d.Left
		// Repaired and moved are of the copies found corrupt, or taken again.
		corrupt += len(d.Corrupt) + len(d.Repaired) + len(d.Quarantined)
		if len(d.Refused) > 0 {
			refused[d.ID] = d.Refused
		}
		if d.Read > 0 || len(d.Corrupt) > 0 || len(d.Again) > 0 || len(d.Changed) > 0 {
			l.log.Info("scrubbed", "disk", d.ID, "copies", d.Read, "bytes", d.Bytes, "corrupt", len(d.Corrupt), "again", len(d.Again), "repaired", len(d.Repaired),
				"quarantined", len(d.Quarantined), "kept", len(d.Kept), "changed", len(d.Changed))
		}
	}
	if !left {
		l.scrubIdle = opened
	}
	if corrupt > 0 {
		now := l.opt.Machine.Now()
		l.passDue = &now
	}
	l.keepUnopened(refused)
}

// backup backs the catalog up, under its lock, once for the stretch of maintenance.window that began at opened, and
// with maintenance.catalog_on_disks copies it to the disks (specs.md §9, §15.13). One that fails is not tried again
// before the next stretch: a line of the log says so.
func (l *loop) backup(ctx context.Context, opened int64) {
	l.backupOpened = opened
	var out *jobs.BackupOutcome
	_, err := l.locked(ctx, func(db *sql.DB) (*jobs.Outcome, error) {
		var err error
		out, err = jobs.BackupCatalog(ctx, db, l.opt.Config, l.opt.Machine)
		return nil, err
	})
	if err != nil {
		if ctx.Err() == nil {
			l.log.Error("the catalog backup failed: the next stretch of the maintenance window tries again", "error", err)
		}
		return
	}
	l.log.Info("the catalog was backed up", "path", out.Path, "removed", len(out.Removed))
	for _, d := range out.Disks {
		if d.Err != nil {
			l.log.Warn("the catalog backup did not reach a disk", "disk", d.ID, "error", d.Err)
		}
	}
}

// purge purges the trash after a pass, under the same lock, as atoll trash purge --yes does: what has reached its
// time, then what goes for room (specs.md §15.13, §17). It reads the catalog first, and checks no disk when nothing is
// due. It stops at its slice, and what is left goes by slices of its own, the lock let go between two: the day a mass
// deletion reaches its retention, no command waits for the whole of it. A dry run purges nothing.
func (l *loop) purge(ctx context.Context, db *sql.DB) {
	l.purgePending = l.opt.Apply && l.purgeSlice(ctx, db)
}

// purgeMore goes on with a purge that stopped at its slice, under the catalog's lock.
func (l *loop) purgeMore(ctx context.Context) {
	left := false
	_, err := l.locked(ctx, func(db *sql.DB) (*jobs.Outcome, error) {
		left = l.purgeSlice(ctx, db)
		return nil, nil
	})
	if err != nil && ctx.Err() == nil {
		l.log.Warn("purging the trash failed: the next pass tries again", "error", err)
	}
	l.purgePending = left && err == nil
}

// purgeSlice purges the trash for a slice of time, and says whether it stopped there with entries left.
func (l *loop) purgeSlice(ctx context.Context, db *sql.DB) bool {
	due, err := trash.PurgeDue(ctx, db, l.opt.Config, l.opt.Machine.Now())
	if err != nil || !due {
		if err != nil && ctx.Err() == nil {
			l.log.Warn("the trash could not be read: the next pass tries again", "error", err)
		}
		return false
	}
	s, err := trash.Open(ctx, db, l.opt.Config, l.opt.Machine, true)
	if err != nil {
		if ctx.Err() == nil {
			l.log.Warn("purging the trash failed: the next pass tries again", "error", err)
		}
		return false
	}
	defer s.Close()
	var purged, stayed int
	summary, left, err := s.PurgeUntil(ctx, l.opt.Machine.Now()+hashSlice.Nanoseconds(), func(e *trash.EntryItem) error {
		if e.Outcome == trash.OutcomePurged {
			purged++
		} else {
			stayed++
		}
		l.notePurged(e, l.opt.Machine.Now())
		return nil
	})
	if err == nil {
		err = s.Finish(ctx)
	}
	if err != nil {
		if ctx.Err() == nil {
			l.log.Warn("purging the trash failed: the next pass tries again", "error", err)
		}
		return false
	}
	l.log.Info("the trash was purged", "entries", purged, "bytes", summary.Bytes, "stayed", stayed, "full", summary.Full, "left", left)
	return left
}

// purgedVersions counts, on a disk, the versions a modification replaced that the trash purged for room before their
// retention ended, since the alert of that began, with when the last of them went (specs.md §17, §23).
type purgedVersions struct {
	paths  alerts.Refused
	lastNS int64
}

// versionsHeld is how long the alert of versions purged early holds after the last of them: as long as a reminder
// waits, so that an alert a channel could not take is tried again while it holds, and a loss that goes on is told of
// again as its count grows (specs.md §23).
const versionsHeld = alerts.Remind

// notePurged counts an entry a purge removed when it was a version a modification replaced, purged for room before
// its retention ended: that version is lost, as a library rewritten slowly would lose them all (specs.md §17).
func (l *loop) notePurged(e *trash.EntryItem, nowNS int64) {
	if e.Outcome != trash.OutcomePurged || e.Why != string(solver.PurgeMaxSize) || e.Reason != catalog.ReasonOverwritten {
		return
	}
	if l.versions == nil {
		l.versions = map[string]*purgedVersions{}
	}
	p := l.versions[e.Disk]
	if p == nil {
		p = &purgedVersions{}
		l.versions[e.Disk] = p
	}
	p.paths.Add(e.Path)
	p.lastNS = nowNS
}

// versionsPurged gives, by disk id, the disks whose trash purged versions early within versionsHeld of now, for the
// alerts, and forgets the others: their alert ends, and one that comes later begins again.
func (l *loop) versionsPurged(nowNS int64) []alerts.VersionsPurged {
	var out []alerts.VersionsPurged
	for _, id := range slices.Sorted(maps.Keys(l.versions)) {
		p := l.versions[id]
		if nowNS-p.lastNS >= versionsHeld.Nanoseconds() {
			delete(l.versions, id)
			continue
		}
		out = append(out, alerts.VersionsPurged{ID: id, Paths: p.paths})
	}
	return out
}

// catalogBehind looks at the catalog as it is, and says whether it is one that only the lock brings up to date:
// whatever else refuses it stops the daemon as it starts.
func catalogBehind(ctx context.Context, file, poolID string) (bool, error) {
	db, err := catalog.OpenPoolAsItIs(ctx, file, poolID)
	switch {
	case errors.Is(err, catalog.ErrBehind):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("%w", err)
	}
	if err := db.Close(); err != nil {
		return false, fmt.Errorf("%w", err)
	}
	return false, nil
}

// locked runs fn on the catalog, under its lock, which it takes after the others' and lets go of last. The lock is
// the one a command takes, on a descriptor this process keeps open and never closes (specs.md §25): the daemon has
// the catalog open for other uses meanwhile, as its API's answers, and closing a descriptor of the catalog's file,
// which a try that fails and a lock let go of did, drops the locks SQLite holds there for the whole process.
func (l *loop) locked(ctx context.Context, fn func(db *sql.DB) (*jobs.Outcome, error)) (outcome *jobs.Outcome, err error) {
	release, err := l.lockOf(l.set.catalog).Wait(ctx, func() { l.log.Info("waiting for the catalog: a command holds it") })
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	defer release()
	db, err := catalog.OpenPool(ctx, l.set.catalog, l.opt.Config.PoolID)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return fn(db)
}

// lockOf is the lock of the catalog at a path, kept for as long as the daemon runs: one for each path the
// configuration named, as a reload may name another.
func (l *loop) lockOf(path string) *fsx.KeptLock {
	if l.locks == nil {
		l.locks = map[string]*fsx.KeptLock{}
	}
	if l.locks[path] == nil {
		l.locks[path] = fsx.NewKeptLock(path)
	}
	return l.locks[path]
}

// branches writes mergerfs's runtime branches when they should change: every branch of the configuration but
// those of the disks missing, not walked since they came back, or found again while what changed meanwhile through
// another copy waits (withhold), and a failed disk's that no file needs (keepNeededFailed; specs.md §15.13).
func (l *loop) branches(ctx context.Context, db *sql.DB, unsettled []string) {
	if !l.opt.Apply || l.set.viewMount == "" || l.set.ownView {
		return
	}
	var control branchIO = viewBranches{}
	if l.mergerfs != nil {
		control = l.mergerfs
	}
	current, err := control.ReadBranches(l.set.viewMount)
	if err != nil {
		if !errors.Is(err, view.ErrNoMergerfs) {
			l.log.Warn("cannot read mergerfs's branches", "error", err)
		}
		return
	}
	list, err := catalog.Disks(ctx, db)
	if err != nil {
		l.log.Warn("cannot read the disks' capacities", "error", err)
		return
	}
	capacities := map[string]int64{}
	for _, d := range list {
		if d.HasCapacity {
			capacities[d.ID] = d.Capacity
		}
	}
	m, err := view.NewMergerfs(l.opt.Config, l.set.minFree, capacities)
	if err != nil {
		l.log.Warn("no mergerfs configuration", "error", err)
		return
	}
	present, ok := l.present(ctx)
	if !ok {
		return
	}
	l.withhold(present, current, m, unsettled)
	if !l.keepNeededFailed(ctx, db, present) {
		return
	}
	want := m.Runtime(func(disk string) bool { return present[disk] })
	if want == "" || want == current {
		return
	}
	if err := control.WriteBranches(l.set.viewMount, want); err != nil {
		l.log.Warn("cannot write mergerfs's branches", "error", err)
		return
	}
	l.log.Info("mergerfs's branches changed", "from", current, "to", want)
}

// withhold keeps out of the runtime branches a disk found again, its branch not among those mergerfs holds, while it
// holds a copy of a file whose change or deletion through another copy meanwhile is not decided yet, unsettled as the
// pass says: mergerfs would present that copy, the version the user replaced or the file the user deleted, first, and
// a write through mergerfs would go into it (branch-settled, the maintainer's remedy of 2026-12-08 for flaw 62 of
// conformance/models/README.md; specs.md §18, §21.1). The pass that finds nothing of the kind, the change decided and
// taken in, gives it its branch back. A disk whose branch mergerfs holds keeps it, as its copies are those mergerfs
// presented all along; a failed disk, never walked, is keepNeededFailed's.
func (l *loop) withhold(present map[string]bool, current string, m *view.Mergerfs, unsettled []string) {
	held := view.BranchPaths(current)
	for _, b := range m.Branches {
		d := l.set.disksByID[b.Disk]
		out := present[b.Disk] && !held[b.Path] && slices.Contains(unsettled, b.Disk) && d != nil && d.State != config.DiskFailed
		if out {
			present[b.Disk] = false
		}
		st := l.disks[b.Disk]
		if st == nil || st.withheld == out {
			continue
		}
		st.withheld = out
		if out {
			l.log.Info("a disk found again stays out of mergerfs's branches until what changed meanwhile through another copy is decided",
				"disk", b.Disk)
		}
	}
}

// keepNeededFailed keeps a failed disk's branch, present, in the runtime branches only while a file there needs it: a
// copy there, at its name and not pending, of a file with no other copy to read on a disk whose branch they hold, none
// that a look found moved, gone or uncertain, and no deletion decided (catalog.FailedNeeded). mergerfs's deletion
// passes its RO branch over, so that the branch would present a file the user deleted through mergerfs, for good, as
// Atoll never writes a failed disk (failed-branch-alone, the maintainer's remedy of 2026-12-08 for flaw 63 of
// conformance/models/README.md; specs.md §15.13, §18, §21.1). The branch is the disk's: kept for one file, it presents
// every file there, one deleted through mergerfs included, the limit the remedy leaves. ok is false when the catalog
// cannot say: the branches then stay as they are.
func (l *loop) keepNeededFailed(ctx context.Context, db *sql.DB, present map[string]bool) (ok bool) {
	var readable []string
	for id, in := range present {
		if d := l.set.disksByID[id]; in && d != nil && d.State != config.DiskFailed {
			readable = append(readable, id)
		}
	}
	slices.Sort(readable)
	for _, id := range slices.Sorted(maps.Keys(present)) {
		d := l.set.disksByID[id]
		if !present[id] || d == nil || d.State != config.DiskFailed {
			continue
		}
		needed, err := catalog.FailedNeeded(ctx, db, id, readable)
		if err != nil {
			l.log.Warn("cannot tell whether a file needs a failed disk's branch: mergerfs's branches stay as they are", "disk", id, "error", err)
			return false
		}
		present[id] = needed
		st := l.disks[id]
		if st == nil || st.unneeded == !needed {
			continue
		}
		st.unneeded = !needed
		if needed {
			l.log.Info("a failed disk's branch comes back into mergerfs's branches: a file it holds has no other copy to read", "disk", id)
		} else {
			l.log.Info("a failed disk's branch leaves mergerfs's branches: every file it holds has another copy to read, or was deleted meanwhile",
				"disk", id)
		}
	}
	return true
}

// present gives the disks whose branch the runtime branches hold after a pass: those not missing that a pass walked
// since they were found (specs.md §15.13). A disk the last check found missing that this pass walked came back after
// that check, as when the check's remount brought it back after a USB reset: right before its branch would go, its
// mount is checked again, and it keeps its branch when it passes, so that its files stay in the merged view until the
// next check finds it back (the maintainer, 2026-11-27). One that does not pass is lost again, and no longer taken for
// walked. ok is false when the daemon stops meanwhile: nothing is decided then, and the branches stay as they are.
func (l *loop) present(ctx context.Context) (present map[string]bool, ok bool) {
	present = map[string]bool{}
	for id, st := range l.disks {
		d := l.set.disksByID[id]
		switch {
		case st == nil:
		case st.state != disks.Missing:
			// A failed disk is read-only and never walked: present is enough, its branch then kept while a file needs it
			// (keepNeededFailed).
			present[id] = st.walked || d != nil && d.State == config.DiskFailed
		case st.walked && d != nil && d.State != config.DiskFailed:
			if ctx.Err() != nil {
				return nil, false
			}
			v := disks.CheckKnown(l.opt.Machine, d, l.opt.Config.PoolID, l.seen.Of(d))
			if ctx.Err() != nil {
				return nil, false
			}
			if v.State == disks.Missing {
				st.walked = false
				continue
			}
			present[id] = true
			l.log.Info("a disk the last check found missing is mounted again and the pass walked it: it keeps its branch",
				"disk", id, "state", v.State)
		}
	}
	return present, true
}

// ClosedPaths gives the paths of the ripe groups that say a file was closed after a write by someone other than
// Atoll, in the order of the groups: Atoll's own copies close files too, and a folder is no file (specs.md §14.1).
func ClosedPaths(ripe []watch.Group) []string {
	var out []string
	for i := range ripe {
		g := &ripe[i]
		if g.Folder || !slices.Contains(g.Kinds, watch.KindWritten) || !slices.ContainsFunc(g.Origins, func(o string) bool { return o != watch.OriginAtoll }) {
			continue
		}
		out = append(out, g.Path)
	}
	return out
}

// lookAtDevices records, at each start, the physical disks each disk the check found mounted lives on (specs.md §10,
// R-06). A dry run records nothing.
func (l *loop) lookAtDevices(ctx context.Context) {
	if !l.opt.Apply {
		return
	}
	db, err := catalog.OpenPoolAsItIs(ctx, l.set.catalog, l.opt.Config.PoolID)
	if err != nil {
		l.log.Warn("the physical disks of the pool are not looked at", "error", err)
		return
	}
	defer func() { _ = db.Close() }()
	jobs.RecordDevices(ctx, db, l.opt.Config, l.opt.Machine, func(i int) bool {
		st := l.disks[l.opt.Config.Disks[i].ID]
		return st != nil && st.state != disks.Missing
	})
}
