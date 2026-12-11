package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/watch"
)

// The changes atoll disk remove and atoll disk fail make (api/schemas/disk-change.schema.json).
const (
	changeDrain  = "drain"
	changeRemove = "remove"
	changeFail   = "fail"
)

// inService is how the output names a disk whose configuration sets no state.
const inService = "in-service"

// firstDepending is how many paths of the files that depend on a disk the output names.
const firstDepending = 10

// diskChangeOutput is the output of api/schemas/disk-change.schema.json.
type diskChangeOutput struct {
	Disk              string     `json:"disk"`
	Change            string     `json:"change"`
	StateWas          string     `json:"state_was"`
	Depending         int64      `json:"depending"`
	DependingFirst    []pathItem `json:"depending_first"`
	OnlyThere         int64      `json:"only_there"`
	PlannedOperations int64      `json:"planned_operations"`
	Done              bool       `json:"done"`
	Warnings          []string   `json:"warnings"`
}

// diskIDArgs is the arguments of a disk command that names one disk: its id, and flags each given once.
type diskIDArgs struct {
	id    string
	flags map[string]bool
}

// parseDiskID reads one disk id and the flags allowed, each once; --dry-run never goes with --yes (specs.md §25).
func parseDiskID(args []string, allowed ...string) (diskIDArgs, error) {
	out := diskIDArgs{flags: map[string]bool{}}
	flags := true
	for _, a := range args {
		switch {
		case flags && a == "--":
			flags = false
		case flags && strings.HasPrefix(a, "--"):
			if !slices.Contains(allowed, a) {
				return out, fmt.Errorf(T("unknown argument %q"), a)
			}
			if out.flags[a] {
				return out, fmt.Errorf(T("%s comes twice"), a)
			}
			out.flags[a] = true
		case out.id != "":
			return out, fmt.Errorf(T("one disk, not %q too"), a)
		case !layout.IsIdentifier(a):
			return out, fmt.Errorf(T("%q is no disk id"), a)
		default:
			out.id = a
		}
	}
	if out.id == "" {
		return out, errors.New(T("which disk?"))
	}
	if out.flags["--dry-run"] && out.flags["--yes"] {
		return out, errors.New(T("--dry-run and --yes do not go together"))
	}
	return out, nil
}

// diskOfConfig gives the disk of the configuration with that id.
func diskOfConfig(c *config.Config, id string) (*config.Disk, error) {
	for i := range c.Disks {
		if c.Disks[i].ID == id {
			return &c.Disks[i], nil
		}
	}
	return nil, fmt.Errorf(T("the configuration has no disk %q"), id)
}

func stateName(d *config.Disk) string {
	if d.State == "" {
		return inService
	}
	return d.State
}

// diskRemove runs atoll disk remove: with --evacuate it marks the disk draining, so that the daemon's passes make
// elsewhere the copies it holds; without, it takes out of the configuration a disk nothing depends on, or a
// failed one (specs.md §18).
func diskRemove(configPath string, args []string, stdout, stderr io.Writer) int {
	parsed, err := parseDiskID(args, "--evacuate", "--dry-run", "--yes", "--json")
	if err != nil {
		return usage(stderr, "disk remove: "+err.Error())
	}
	if parsed.flags["--evacuate"] {
		return diskStateChange(configPath, parsed, changeDrain, stdout, stderr)
	}
	return diskStateChange(configPath, parsed, changeRemove, stdout, stderr)
}

// diskFail runs atoll disk fail: the disk is never read or written again, and its copies count for nothing, so
// that the daemon makes their replicas elsewhere at once (specs.md §18).
func diskFail(configPath string, args []string, stdout, stderr io.Writer) int {
	parsed, err := parseDiskID(args, "--dry-run", "--yes", "--json")
	if err != nil {
		return usage(stderr, "disk fail: "+err.Error())
	}
	return diskStateChange(configPath, parsed, changeFail, stdout, stderr)
}

// diskStateChange works out, then with --yes, or for a drain, makes a change of a disk's place in the pool.
func diskStateChange(configPath string, parsed diskIDArgs, change string, stdout, stderr io.Writer) int {
	text, c, err := readConfig(configPath)
	if err != nil {
		return failure(stderr, err)
	}
	// Before any wait: a disk the configuration does not have is said at once.
	d, err := diskOfConfig(c, parsed.id)
	if err != nil {
		return failure(stderr, fmt.Errorf("disk %s: %w", change, err))
	}
	m, err := newMachine()
	if err != nil {
		return failure(stderr, err)
	}
	ctx := context.Background()
	dryRun := parsed.flags["--dry-run"]
	if !dryRun {
		var release func()
		if text, c, release, err = lockedConfig(ctx, configPath, c, stderr); err != nil {
			return failure(stderr, err)
		}
		defer release()
		// The disk as the configuration has it now.
		if d, err = diskOfConfig(c, parsed.id); err != nil {
			return failure(stderr, fmt.Errorf("disk %s: %w", change, err))
		}
	}
	out := diskChangeOutput{Disk: d.ID, Change: change, StateWas: stateName(d), DependingFirst: []pathItem{}, Warnings: []string{}}
	warn := func(kind, message string) {
		out.Warnings = append(out.Warnings, kind)
		report(stderr, "warning: "+message)
	}
	var held []string
	switch {
	case change == changeRemove:
		var refusal error
		if held, refusal, err = lookBeforeRemoval(ctx, c, m, d, !dryRun && parsed.flags["--yes"]); err != nil {
			return failure(stderr, fmt.Errorf("disk remove: %w", err))
		}
		if refusal != nil {
			return failure(stderr, fmt.Errorf("disk remove: %w", refusal))
		}
	case change == changeFail && d.State != config.DiskFailed:
		var refusal error
		if held, refusal, err = lookBeforeFail(ctx, c, m, d); err != nil {
			return failure(stderr, fmt.Errorf("disk fail: %w", err))
		}
		if refusal != nil {
			return failure(stderr, fmt.Errorf("disk fail: %w", refusal))
		}
	}
	if err := readHolds(ctx, c, d.ID, held, &out); err != nil {
		return failure(stderr, err)
	}
	newText, refusal := changedText(text, d, change, &out)
	if refusal != nil {
		return failure(stderr, fmt.Errorf("disk %s: %w", verbOf(change), refusal))
	}
	code := exitOK
	switch {
	case newText == nil:
		report(stderr, fmt.Sprintf(T("disk %s is %s already: nothing to do"), d.ID, stateName(d)))
	case dryRun:
	case change != changeDrain && !parsed.flags["--yes"]:
		code = exitConfirm
	default:
		edited, err := config.Parse(newText)
		if err != nil {
			return failure(stderr, fmt.Errorf(T("disk %s: the configuration would not load: %w"), verbOf(change), err))
		}
		if change == changeRemove && d.State == config.DiskFailed && out.PlannedOperations > 0 {
			// failed-remove-drops, the maintainer's remedy of flaw 30 (2026-11-26): what is planned on a failed disk,
			// which nothing ends, is dropped by its explicit removal, before the configuration is edited, so that a stop
			// in between leaves a failed disk with nothing planned, which the next removal takes out.
			if err := dropPlanned(ctx, c, d.ID, m.Now()); err != nil {
				return failure(stderr, fmt.Errorf("disk remove: %w", err))
			}
			m.Checkpoint("remove-dropped")
		}
		partial, err := configInPlace(fsx.ReplaceFile(configPath, text, newText), warn)
		if err != nil {
			return failure(stderr, fmt.Errorf(T("disk %s: the configuration is unchanged: %w"), verbOf(change), err))
		}
		out.Done = true
		if code = recordAndTell(ctx, configPath, edited, m, warn, stderr, "the next scan or pass takes it in"); partial {
			code = exitPartial
		}
	}
	if parsed.flags["--json"] {
		err = writeJSON(stdout, out)
	} else {
		err = writeText(stdout, diskChangeText(&out))
	}
	if err != nil {
		return failure(stderr, err)
	}
	return code
}

func verbOf(change string) string {
	if change == changeFail {
		return "fail"
	}
	return "remove"
}

// lookBeforeRemoval is the look of atoll disk remove, remove-looks, the maintainer's remedy of flaw 29 (2026-11-26;
// specs.md §18, §25; conformance/models/README.md): every disk checked first, and recorded with record, so that what
// depends on the disk is counted from what the disks hold now, which it gives as held, the other disks that hold a
// copy; then the disk taken out, but a failed one, which nothing reads again, looked at as a scan would, confirmed past
// the cache, writing nothing. A disk missing, one that cannot be looked at, and one that holds what the catalog does
// not hold, stay: refusal says why. That check is a confirmation of each disk, one read of its head past the cache,
// remove-confirms, the maintainer's remedy of flaw 70 (2026-12-09): a mount answers the mount check from the cache
// while its device fails every read, and the copy of a disk that reads nothing counted, with no pass since to find it
// missing.
func lookBeforeRemoval(ctx context.Context, c *config.Config, m disks.Machine, d *config.Disk, record bool) (held []string, refusal, err error) {
	db, err := catalog.OpenPoolAsItIs(ctx, catalogPath(c), c.PoolID)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var verdicts []disks.Verdict
	if record {
		verdicts, err = watch.ConfirmDisks(ctx, db, c, m, m.Now())
	} else {
		verdicts, err = watch.ConfirmOnly(ctx, db, c, m)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	m.Checkpoint("remove-checked")
	held, mine := heldElsewhere(c, verdicts, d.ID)
	if d.State == config.DiskFailed {
		return held, nil, nil
	}
	if mine.State == disks.Missing {
		return nil, fmt.Errorf(T("it is missing (%s): atoll disk fail %s first, which gives up what only it holds, then remove it"), mine.Reason, d.ID), nil
	}
	report, err := watch.CompareDisk(ctx, db, c, m, d, mine)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	if !report.Walked {
		// An I/O error says the disk is unknown, never what it holds (invariant 4).
		return nil, fmt.Errorf(T("it could not be looked at (%s, %s): what it holds cannot be told, so it stays"), report.Verdict.Reason, report.Verdict.Message), nil
	}
	if other := len(report.Changed) + len(report.Moved) + len(report.Absent) + len(report.PathTaken) + len(report.Unreadable) +
		len(report.TooLong); report.New > 0 || other > 0 {
		return nil, fmt.Errorf(T("it holds what the catalog does not hold, %d files new to it and %d copies changed, moved, absent or unread: a pass takes it in first, atoll daemon --until-idle or atoll scan, then remove it"),
			report.New, other), nil
	}
	m.Checkpoint("remove-looked")
	return held, nil, nil
}

// heldElsewhere gives, from the verdicts of a check of every disk, the disks other than one that count as holding
// their copies, and that one's own verdict. As the catalog records them: a failed disk counts for nothing, nor a
// draining one online, and one mounted read-only counts.
func heldElsewhere(c *config.Config, verdicts []disks.Verdict, id string) (held []string, mine disks.Verdict) {
	held = []string{}
	for i := range c.Disks {
		e, v := &c.Disks[i], verdicts[i]
		switch {
		case e.ID == id:
			mine = v
		case e.State == config.DiskFailed:
		case v.State == disks.Readonly, v.State == disks.Online && e.State != config.DiskDraining:
			held = append(held, e.ID)
		}
	}
	return held, mine
}

// lookBeforeFail is the look of atoll disk fail, fail-settled, the maintainer's remedy of flaw 66 (2026-12-08; specs.md
// §18, §25; conformance/models/README.md): every disk's mount checked, writing nothing, then the disk marked failed
// looked at as disk remove looks at the disk it takes out, confirmed past the cache, writing nothing. One that holds
// what waits for a decision, a file new to the catalog or a copy changed, moved, absent or unread, as a user's change,
// deletion or rename made there directly or through mergerfs that no pass took in yet, or a copy whose clock runs,
// stays in service, so that the daemon decides it there, and so does one that cannot be looked at, as an I/O error says
// nothing of what waits there (invariant 4): refusal says why. A disk missing gives up what waits there (§18).
//
// It gives as held the other disks that hold their copies, from a confirmation of every disk, as disk remove counts
// (remove-confirms), recording nothing: what the command prints depends on the disk is what the user reads before
// --yes, and the states the last pass left in the catalog counted a disk unplugged since, or one whose device fails
// every read (the maintainer, 2026-12-09; specs.md §25). The disk it marks keeps the verdict of its own check: one
// whose confirmation fails while the catalog holds it online is one whose look fails, and stays in service.
func lookBeforeFail(ctx context.Context, c *config.Config, m disks.Machine, d *config.Disk) (held []string, refusal, err error) {
	db, err := catalog.OpenPoolAsItIs(ctx, catalogPath(c), c.PoolID)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	verdicts, err := watch.CheckOnly(ctx, db, c, m)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	_, mine := heldElsewhere(c, verdicts, d.ID)
	confirmed, err := watch.ConfirmOnly(ctx, db, c, m)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	held, _ = heldElsewhere(c, confirmed, d.ID)
	if mine.State == disks.Missing {
		return held, nil, nil
	}
	report, err := watch.CompareDisk(ctx, db, c, m, d, mine)
	if err != nil {
		return nil, nil, fmt.Errorf("%w", err)
	}
	if !report.Walked {
		return nil, fmt.Errorf(T("it could not be looked at (%s, %s): what waits there cannot be told, so it stays in service"),
			report.Verdict.Reason, report.Verdict.Message), nil
	}
	clocked, err := catalog.ClockedCopies(ctx, db, d.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("catalog: %w", err)
	}
	if other := len(report.Changed) + len(report.Moved) + len(report.Absent) + len(report.PathTaken) + len(report.Unreadable) +
		len(report.TooLong); report.New > 0 || other > 0 || len(clocked) > 0 {
		return nil, fmt.Errorf(T("what was changed there waits for a decision, %d files new to the catalog, %d copies changed, moved, absent or unread, and %d copies whose clock runs: the daemon decides it with the disk in service, atoll daemon --until-idle, then mark it failed"),
			report.New, other, len(clocked)), nil
	}
	return held, nil, nil
}

// dropPlanned undoes in the catalog what is planned on a failed disk that disk remove takes out, and gives up what Atoll's
// own view left planned that needs it (specs.md §25).
func dropPlanned(ctx context.Context, c *config.Config, id string, nowNS int64) (err error) {
	db, err := catalog.OpenPool(ctx, catalogPath(c), c.PoolID)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	_, err = catalog.DropPlannedOn(ctx, db, id, nowNS)
	return err //nolint:wrapcheck // the catalog names the disk
}

// readHolds reads what the catalog knows the disk holds: what depends on it counted on the disks of held, or on those
// the catalog last recorded holding a copy when held is nil.
func readHolds(ctx context.Context, c *config.Config, id string, held []string, out *diskChangeOutput) (err error) {
	db, err := catalog.OpenPoolAsItIs(ctx, catalogPath(c), c.PoolID)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var holds *catalog.DiskHolds
	if held == nil {
		holds, err = catalog.ReadDiskHolds(ctx, db, id, firstDepending)
	} else {
		holds, err = catalog.ReadDiskHoldsAmong(ctx, db, id, firstDepending, held)
	}
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	out.Depending, out.OnlyThere, out.PlannedOperations = holds.Depending, holds.OnlyThere, holds.Planned
	if holds.First != nil {
		out.DependingFirst = pathItems(holds.First)
	}
	return nil
}

// changedText gives the configuration after the change, nil when there is nothing to change, or why the change is
// refused.
func changedText(text []byte, d *config.Disk, change string, out *diskChangeOutput) ([]byte, error) {
	switch change {
	case changeDrain:
		switch d.State {
		case config.DiskFailed:
			return nil, errors.New(T("a failed disk is never read again, so nothing can be evacuated from it: atoll disk remove takes it out"))
		case config.DiskDraining:
			return nil, nil
		}
		return config.SetDiskState(text, d.ID, config.DiskDraining) //nolint:wrapcheck // config says what it refused
	case changeFail:
		if d.State == config.DiskFailed {
			return nil, nil
		}
		return config.SetDiskState(text, d.ID, config.DiskFailed) //nolint:wrapcheck // likewise
	default:
		switch {
		case out.PlannedOperations > 0 && d.State != config.DiskFailed:
			return nil, fmt.Errorf(T("%d operations wait on it: mount it, and let the daemon or atoll daemon --until-idle end them, and atoll mount those of Atoll's own view"), out.PlannedOperations)
		case d.State == config.DiskDraining && out.Depending > 0:
			return nil, fmt.Errorf(T("it is draining, and %d files still depend on it, among them %s: remove it once none does (atoll disk show %s)"),
				out.Depending, shownPaths(out.DependingFirst), d.ID)
		case d.State != config.DiskFailed && out.Depending > 0:
			return nil, fmt.Errorf(T("%d files depend on it, among them %s: atoll disk remove %s --evacuate first, then remove it once none does"),
				out.Depending, shownPaths(out.DependingFirst), d.ID)
		}
		return config.RemoveDisk(text, d.ID) //nolint:wrapcheck // likewise
	}
}

func diskChangeText(out *diskChangeOutput) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, T("disk %s, %s: %d files depend on it, %d have no copy elsewhere, %d operations wait on it\n"),
		out.Disk, out.StateWas, out.Depending, out.OnlyThere, out.PlannedOperations)
	for _, p := range out.DependingFirst {
		fmt.Fprintf(&b, "  %s\n", pathText(p))
	}
	switch {
	case out.Done && out.Change == changeDrain:
		b.WriteString(T("marked draining: the daemon makes elsewhere what it holds\n"))
	case out.Done && out.Change == changeFail:
		b.WriteString(T("marked failed: the daemon makes the replicas of its files elsewhere\n"))
	case out.Done:
		b.WriteString(T("taken out of the configuration: what it holds stays on it\n"))
	default:
		b.WriteString(T("nothing written\n"))
	}
	return b.String()
}

// diskShowOutput is the output of api/schemas/disk-show.schema.json.
type diskShowOutput struct {
	ID              string           `json:"id"`
	UUID            string           `json:"uuid"`
	FS              string           `json:"fs"`
	Mount           string           `json:"mount"`
	Root            string           `json:"root"`
	Workdir         string           `json:"workdir"`
	Role            string           `json:"role"`
	Domain          *string          `json:"domain"`
	Tags            []string         `json:"tags"`
	Configured      string           `json:"configured"`
	State           string           `json:"state"`
	Reason          *string          `json:"reason"`
	CapacityBytes   *int64           `json:"capacity_bytes"`
	FreeBytes       *int64           `json:"free_bytes"`
	TimePrecisionNS *int64           `json:"time_precision_ns"`
	Copies          map[string]int64 `json:"copies"`
	Depending       int64            `json:"depending"`
	DependingFirst  []pathItem       `json:"depending_first"`
	OnlyThere       int64            `json:"only_there"`
	Planned         int64            `json:"planned_operations"`
	Marker          *diskShowMarker  `json:"marker"`
}

type diskShowMarker struct {
	PoolID string `json:"pool_id"`
	DiskID string `json:"disk_id"`
	FSUUID string `json:"fs_uuid"`
}

// diskShow runs atoll disk show: a disk's configuration, its mount check, what the catalog knows of it, and its
// marker. It writes nothing, and takes no lock.
func diskShow(configPath string, args []string, stdout, stderr io.Writer) int {
	parsed, err := parseDiskID(args, "--json")
	if err != nil {
		return usage(stderr, "disk show: "+err.Error())
	}
	c, err := load(configPath)
	if err != nil {
		return failure(stderr, err)
	}
	d, err := diskOfConfig(c, parsed.id)
	if err != nil {
		return failure(stderr, fmt.Errorf("disk show: %w", err))
	}
	m, err := newMachine()
	if err != nil {
		return failure(stderr, err)
	}
	out, err := showDisk(context.Background(), c, m, d)
	if err != nil {
		return failure(stderr, err)
	}
	if parsed.flags["--json"] {
		err = writeJSON(stdout, out)
	} else {
		err = writeText(stdout, diskShowText(out))
	}
	if err != nil {
		return failure(stderr, err)
	}
	return exitOK
}

func showDisk(ctx context.Context, c *config.Config, m disks.Machine, d *config.Disk) (out *diskShowOutput, err error) {
	out = &diskShowOutput{ID: d.ID, UUID: d.UUID, FS: string(d.FS), Mount: d.Mount, Root: d.Root, Workdir: d.Workdir, Role: d.Role,
		Tags: append([]string{}, d.Tags...), Configured: stateName(d), DependingFirst: []pathItem{}}
	if d.Domain != "" {
		out.Domain = &d.Domain
	}
	db, err := catalog.OpenPoolAsItIs(ctx, catalogPath(c), c.PoolID)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	// The check asks the marker as a pass does: a disk whose own marker went is missing, no-marker; and one the catalog
	// holds missing is found again only by a confirmation that passes (specs.md §10).
	seen, err := catalog.MarkersSeen(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	held, err := catalog.HeldMissing(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	check := disks.CheckKnown
	if held[d.ID] {
		check = disks.CheckHeld
	}
	verdict := check(m, d, c.PoolID, disks.Seen(seen).Of(d))
	out.State = string(verdict.State)
	switch {
	case d.State == config.DiskFailed:
		out.State = config.DiskFailed
	case d.State == config.DiskDraining && verdict.State == disks.Online:
		out.State = config.DiskDraining
	}
	if verdict.Reason != "" {
		reason := string(verdict.Reason)
		out.Reason = &reason
	}
	rows, err := catalog.Disks(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	for i := range rows {
		if r := &rows[i]; r.ID == d.ID {
			if r.HasCapacity {
				out.CapacityBytes, out.FreeBytes = &r.Capacity, &r.Free
			}
			if r.TimePrecisionNS > 0 {
				out.TimePrecisionNS = &r.TimePrecisionNS
			}
		}
	}
	holds, err := catalog.ReadDiskHolds(ctx, db, d.ID, firstDepending)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	out.Copies, out.Depending, out.OnlyThere, out.Planned = holds.Copies, holds.Depending, holds.OnlyThere, holds.Planned
	if holds.First != nil {
		out.DependingFirst = pathItems(holds.First)
	}
	// The marker is read only from a disk its check finds there: a missing disk's folder may be its mount point.
	if verdict.State != disks.Missing && d.State != config.DiskFailed {
		if data, found, err := ops.ReadMarkerAt(d.Mount, d.Workdir); err == nil && found {
			if mark, err := layout.ParseMarker(data); err == nil {
				out.Marker = &diskShowMarker{PoolID: mark.PoolID, DiskID: mark.DiskID, FSUUID: mark.FSUUID}
			}
		}
	}
	return out, nil
}

func diskShowText(out *diskShowOutput) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, T("disk %s: %s %s, mounted at %s, %s"), out.ID, out.FS, out.UUID, out.Mount, out.State)
	if out.Reason != nil {
		fmt.Fprintf(&b, " (%s)", *out.Reason)
	}
	fmt.Fprintf(&b, T("\n  configured: %s, role %s"), out.Configured, out.Role)
	if out.Domain != nil {
		fmt.Fprintf(&b, T(", domain %s"), *out.Domain)
	}
	if len(out.Tags) > 0 {
		fmt.Fprintf(&b, T(", tags %s"), strings.Join(out.Tags, ", "))
	}
	if out.CapacityBytes != nil {
		fmt.Fprintf(&b, T("\n  %d bytes, %d free"), *out.CapacityBytes, *out.FreeBytes)
	}
	states := make([]string, 0, len(out.Copies))
	for state, n := range out.Copies {
		states = append(states, fmt.Sprintf("%s %d", state, n))
	}
	slices.Sort(states)
	fmt.Fprintf(&b, T("\n  copies: %s\n  %d files depend on it, %d have no copy elsewhere, %d operations wait on it\n"),
		strings.Join(states, ", "), out.Depending, out.OnlyThere, out.Planned)
	for _, p := range out.DependingFirst {
		fmt.Fprintf(&b, "    %s\n", pathText(p))
	}
	return b.String()
}

// diskReplaceOutput is the output of api/schemas/disk-replace.schema.json: that of disk add, and the disk replaced.
type diskReplaceOutput struct {
	diskAddOutput
	Replaces diskReplaced `json:"replaces"`
}

type diskReplaced struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// diskReplace runs atoll disk replace <id> --with <mount>: the new disk comes in as disk add brings one, with the
// domain and tags of the old one, which is marked draining, unless it is failed, so that the copies it holds are
// made again; disk remove takes it out once nothing depends on it (specs.md §18).
func diskReplace(configPath string, args []string, stdout, stderr io.Writer) int {
	old, rest, err := splitReplace(args)
	if err != nil {
		return usage(stderr, "disk replace: "+err.Error())
	}
	parsed, err := parseDiskAdd(rest)
	if err != nil {
		return usage(stderr, "disk replace: "+err.Error())
	}
	if parsed.domain != "" || parsed.tags != nil {
		return usage(stderr, T("disk replace: the new disk takes the domain and tags of the old one"))
	}
	text, c, err := readConfig(configPath)
	if err != nil {
		return failure(stderr, err)
	}
	// Before any wait: a disk the configuration does not have is said at once.
	d, err := diskOfConfig(c, old)
	if err != nil {
		return failure(stderr, fmt.Errorf("disk replace: %w", err))
	}
	m, err := newMachine()
	if err != nil {
		return failure(stderr, err)
	}
	ctx := context.Background()
	if !parsed.dryRun {
		var release func()
		if text, c, release, err = lockedConfig(ctx, configPath, c, stderr); err != nil {
			return failure(stderr, err)
		}
		defer release()
		// The disk as the configuration has it now.
		if d, err = diskOfConfig(c, old); err != nil {
			return failure(stderr, fmt.Errorf("disk replace: %w", err))
		}
	}
	parsed.domain, parsed.tags = d.Domain, d.Tags
	a, err := checkDiskAdd(ctx, c, m, text, &parsed, stderr)
	if err != nil {
		return failure(stderr, fmt.Errorf("disk replace: %w", err))
	}
	out := diskReplaceOutput{Replaces: diskReplaced{ID: d.ID, State: config.DiskFailed}}
	if d.State != config.DiskFailed {
		out.Replaces.State = config.DiskDraining
		if a.text, err = config.SetDiskState(a.text, d.ID, config.DiskDraining); err != nil {
			return failure(stderr, fmt.Errorf("disk replace: %w", err))
		}
		if a.config, err = config.Parse(a.text); err != nil {
			return failure(stderr, fmt.Errorf(T("disk replace: the configuration would not load: %w"), err))
		}
	}
	code := exitOK
	if !parsed.dryRun {
		partial, err := configInPlace(fsx.ReplaceFile(configPath, text, a.text), a.warn)
		if err != nil {
			return failure(stderr, fmt.Errorf(T("disk replace: the configuration is unchanged: %w"), err))
		}
		if code = a.finish(ctx, configPath); partial {
			code = exitPartial
		}
	}
	out.diskAddOutput = a.out
	if parsed.asJSON {
		err = writeJSON(stdout, out)
	} else {
		err = writeText(stdout, diskAddText(&a.out, configPath)+fmt.Sprintf(T("disk %s: %s\n"), d.ID, out.Replaces.State))
	}
	if err != nil {
		return failure(stderr, err)
	}
	return code
}

// splitReplace takes the old disk's id and --with out of the arguments of disk replace, and gives the rest as disk
// add reads them, the mount point first.
func splitReplace(args []string) (old string, rest []string, err error) {
	with := ""
	flags := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case flags && a == "--":
			flags = false
		case flags && (a == "--with" || strings.HasPrefix(a, "--with=")):
			if with != "" {
				return "", nil, errors.New(T("--with comes twice"))
			}
			value, inline := strings.CutPrefix(a, "--with=")
			if !inline {
				if i+1 == len(args) {
					return "", nil, errors.New(T("--with needs a mount point"))
				}
				i++
				value = args[i]
			}
			if value == "" {
				return "", nil, errors.New(T("--with needs a mount point"))
			}
			with = value
		case flags && strings.HasPrefix(a, "--"):
			rest = append(rest, a)
			if (a == "--id" || a == "--domain" || a == "--tags") && i+1 < len(args) {
				i++
				rest = append(rest, args[i])
			}
		case old != "":
			return "", nil, fmt.Errorf(T("one disk to replace, not %q too"), a)
		case !layout.IsIdentifier(a):
			return "", nil, fmt.Errorf(T("%q is no disk id"), a)
		default:
			old = a
		}
	}
	if old == "" || with == "" {
		return "", nil, errors.New(T("want <id> --with <mount point>"))
	}
	return old, append(rest, "--", with), nil
}

// shownPaths gives paths as a line of human output shows them, one after the other.
func shownPaths(list []pathItem) string {
	shown := make([]string, 0, len(list))
	for _, p := range list {
		shown = append(shown, pathText(p))
	}
	return strings.Join(shown, ", ")
}
