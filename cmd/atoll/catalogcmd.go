package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/watch"
)

// catalogBackupOutput is the output of api/schemas/catalog-backup.schema.json.
type catalogBackupOutput struct {
	Backup  string              `json:"backup"`
	Removed []string            `json:"removed"`
	Disks   []catalogBackupDisk `json:"disks"`
}

type catalogBackupDisk struct {
	ID      string `json:"id"`
	Written bool   `json:"written"`
}

// catalogRebuildOutput is the output of api/schemas/catalog-rebuild.schema.json.
type catalogRebuildOutput struct {
	Catalog  string  `json:"catalog"`
	SetAside *string `json:"set_aside"`
	OpsAfter int64   `json:"ops_after"`
	// TrashListed counts the entries of the disks' trash listed again.
	TrashListed int        `json:"trash_listed"`
	Disks       []scanDisk `json:"disks"`
	Conflicts   []pathItem `json:"conflicts"`
	Done        bool       `json:"done"`
}

// catalogVerifyOutput is the output of api/schemas/catalog-verify.schema.json.
type catalogVerifyOutput struct {
	Problems []string   `json:"problems"`
	Disks    []scanDisk `json:"disks"`
}

// runCatalog runs atoll catalog backup, verify and rebuild (specs.md §9, §25).
func runCatalog(configPath string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return usage(stderr, T("catalog: want backup, verify or rebuild"))
	}
	sub := args[0]
	allowed := map[string][]string{"backup": {"--json"}, "verify": {"--json"}, "rebuild": {"--json", "--dry-run", "--yes", "--clock-was-ahead"}}
	if allowed[sub] == nil {
		return usage(stderr, fmt.Sprintf(T("catalog: unknown command %q"), sub))
	}
	flags := map[string]bool{}
	for _, a := range args[1:] {
		if !slices.Contains(allowed[sub], a) {
			return usage(stderr, fmt.Sprintf(T("catalog %s: unknown argument %q"), sub, a))
		}
		if flags[a] {
			return usage(stderr, fmt.Sprintf(T("catalog %s: %s comes twice"), sub, a))
		}
		flags[a] = true
	}
	if flags["--dry-run"] && flags["--yes"] {
		return usage(stderr, T("catalog rebuild: --dry-run and --yes do not go together"))
	}
	asJSON := flags["--json"]
	c, err := load(configPath)
	if err != nil {
		return failure(stderr, err)
	}
	ctx := context.Background()
	switch sub {
	case "verify":
		return catalogVerify(ctx, c, asJSON, stdout, stderr)
	case "rebuild":
		return catalogRebuild(ctx, c, flags, stdout, stderr)
	}
	release, err := lockCatalog(ctx, c, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	defer release()
	m, err := newMachine()
	if err != nil {
		return failure(stderr, err)
	}
	out, code, err := catalogBackup(ctx, c, m, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	if asJSON {
		err = writeJSON(stdout, out)
	} else {
		var b bytes.Buffer
		fmt.Fprintf(&b, T("backup %s\n"), out.Backup)
		for _, name := range out.Removed {
			fmt.Fprintf(&b, T("removed %s\n"), name)
		}
		for _, d := range out.Disks {
			if d.Written {
				fmt.Fprintf(&b, T("disk %s: copied\n"), d.ID)
			} else {
				fmt.Fprintf(&b, T("disk %s: not copied\n"), d.ID)
			}
		}
		err = writeText(stdout, b.String())
	}
	if err != nil {
		return failure(stderr, err)
	}
	return code
}

// catalogBackup backs the catalog up beside it, and with maintenance.catalog_on_disks copies the backup to each disk
// not failed; a disk it could not copy to is exit 4.
func catalogBackup(ctx context.Context, c *config.Config, m disks.Machine, stderr io.Writer) (out *catalogBackupOutput, code int, err error) {
	db, err := catalog.OpenPool(ctx, catalogPath(c), c.PoolID)
	if err != nil {
		return nil, 0, fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	done, err := jobs.BackupCatalog(ctx, db, c, m)
	if err != nil {
		return nil, 0, fmt.Errorf("%w", err)
	}
	out = &catalogBackupOutput{Backup: done.Path, Removed: append([]string{}, done.Removed...), Disks: []catalogBackupDisk{}}
	code = exitOK
	for _, d := range done.Disks {
		if d.Err != nil {
			report(stderr, fmt.Sprintf(T("warning: disk %s: the backup was not copied: %v"), d.ID, d.Err))
			code = exitPartial
		}
		out.Disks = append(out.Disks, catalogBackupDisk{ID: d.ID, Written: d.Err == nil})
	}
	return out, code, nil
}

// catalogVerify runs SQLite's integrity and foreign key checks on the catalog, then compares each disk with it, as
// a scan would, writing nothing (specs.md §9, §25): exit 4 with a problem, a difference, or a disk not walked.
func catalogVerify(ctx context.Context, c *config.Config, asJSON bool, stdout, stderr io.Writer) int {
	m, err := newMachine()
	if err != nil {
		return failure(stderr, err)
	}
	out, err := verifyCatalog(ctx, c, m)
	if err != nil {
		return failure(stderr, err)
	}
	if asJSON {
		err = writeJSON(stdout, out)
	} else {
		err = printVerify(stdout, out, path.Base(catalogPath(c)))
	}
	if err != nil {
		return failure(stderr, err)
	}
	if len(out.Problems) > 0 || differs(out.Disks) {
		return exitPartial
	}
	return exitOK
}

// printVerify writes catalog verify's human text: each problem SQLite found, escaped as an error is (names.Escaped,
// specs.md §25), as it may quote what a row holds; then what each disk holds, as a scan says it.
func printVerify(w io.Writer, out *catalogVerifyOutput, file string) error {
	var b bytes.Buffer
	for _, p := range out.Problems {
		fmt.Fprintf(&b, T("problem: %s\n"), names.Escaped(p))
	}
	if len(out.Problems) == 0 {
		fmt.Fprintf(&b, T("the catalog %s is in order\n"), file)
	}
	if err := printScan(&b, scanOutput{Disks: out.Disks, Conflicts: []pathItem{}}); err != nil {
		return err
	}
	return writeText(w, b.String())
}

// differs says whether a disk was not walked, or does not hold what the catalog says: a file it does not know, a
// copy changed, moved, absent or whose path another file took, a name that could not be read, or one past the limit
// of its mergerfs branch, which the walk did not read (specs.md §15.8).
func differs(list []scanDisk) bool {
	for i := range list {
		d := &list[i]
		if !d.Walked || d.New > 0 || len(d.Changed)+len(d.Moved)+len(d.Absent)+len(d.PathTaken)+len(d.Unreadable)+len(d.TooLong) > 0 {
			return true
		}
	}
	return false
}

func verifyCatalog(ctx context.Context, c *config.Config, m disks.Machine) (out *catalogVerifyOutput, err error) {
	db, err := catalog.OpenPoolAsItIs(ctx, catalogPath(c), c.PoolID)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	problems, err := catalog.Integrity(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	out = &catalogVerifyOutput{Problems: append([]string{}, problems...), Disks: []scanDisk{}}
	// A catalog SQLite finds damaged is not read further: what it says of the disks could be wrong.
	if len(problems) > 0 {
		return out, nil
	}
	compared, err := watch.Compare(ctx, db, c, m)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	out.Disks = scanOutputFrom(compared).Disks
	return out, nil
}

// catalogRebuild runs atoll catalog rebuild (specs.md §9): a new catalog from what the disks hold, every copy read
// whole, made beside the old one, which is then set aside as <catalog>.old-<UTC time>, never removed, as is what an
// earlier rebuild left, kept as <catalog>.rebuild-<UTC time>. Without --yes it says what it would do. It works when the
// old catalog cannot be opened: of a later version, damaged, or gone.
func catalogRebuild(ctx context.Context, c *config.Config, flags map[string]bool, stdout, stderr io.Writer) int {
	file := catalogPath(c)
	out := catalogRebuildOutput{Catalog: file, Disks: []scanDisk{}, Conflicts: []pathItem{}}
	code := exitOK
	if !flags["--yes"] {
		if !flags["--dry-run"] {
			code = exitConfirm
		}
		return writeRebuild(&out, flags["--json"], code, stdout, stderr)
	}
	m, err := newMachine()
	if err != nil {
		return failure(stderr, err)
	}
	// Atoll's own view and a rebuild exclude each other, from the rebuild's start to its end (specs.md §9, §21.2).
	releaseView, err := lockForRebuild(c)
	if err != nil {
		return failure(stderr, err)
	}
	defer releaseView()
	there, err := fsx.Exists(file)
	if err != nil {
		return failure(stderr, fmt.Errorf("catalog rebuild: %w", err))
	}
	if there {
		release, err := lockCatalog(ctx, c, stderr)
		if err != nil {
			return failure(stderr, err)
		}
		defer release()
		if err := catalog.Checkpoint(ctx, file); err != nil {
			report(stderr, fmt.Sprintf(T("warning: %v: its log is set aside with it"), err))
		}
	}
	fresh := file + ".rebuild"
	if err := keepLeftover(fresh, m.Now(), stderr); err != nil {
		return failure(stderr, err)
	}
	if _, err := catalog.Create(ctx, fresh, c.PoolID); err != nil {
		return failure(stderr, fmt.Errorf("catalog rebuild: %w", err))
	}
	// Locked before it takes the catalog's name, so that a command waiting for the lock waits for this one then.
	releaseFresh, err := fsx.LockFile(fresh)
	if err != nil {
		return failure(stderr, fmt.Errorf("catalog rebuild: %w", err))
	}
	defer releaseFresh()
	outcome, err := rebuildInto(ctx, c, m, file, fresh, flags["--clock-was-ahead"], &out, stderr)
	if err != nil {
		return failure(stderr, fmt.Errorf("catalog rebuild: %w", err))
	}
	old, err := catalog.SetAside(file, fresh, m.Now())
	if err != nil {
		return failure(stderr, notInPlace(fresh, err))
	}
	if old != "" {
		out.SetAside = &old
	}
	out.Done = true
	scanned := scanOutputFrom(outcome)
	out.Disks, out.Conflicts = scanned.Disks, scanned.Conflicts
	if outcome.Partial() {
		code = exitPartial
	}
	return writeRebuild(&out, flags["--json"], code, stdout, stderr)
}

// keepLeftover keeps what an earlier rebuild left at fresh, and its log, beside the catalog under a name that holds the
// time, never removed, and says where on standard error: the old catalog, when that rebuild's last rename failed past
// the swap or a crash came between the two, or a catalog it did not finish (specs.md §9, §25). A catalog another
// rebuild holds the lock of is that rebuild's, still making it: nothing is moved, and the command gives up.
func keepLeftover(fresh string, nowNS int64, stderr io.Writer) error {
	release, err := fsx.LockFile(fresh)
	switch {
	case errors.Is(err, fsx.ErrBusy):
		return fmt.Errorf(T("catalog rebuild: another rebuild is making %s: nothing is changed"), fresh)
	case err == nil:
		defer release()
	case !fsx.IsAbsent(err):
		return fmt.Errorf("catalog rebuild: %w", err)
	}
	moved, err := catalog.KeepLeftover(fresh, nowNS)
	if err != nil {
		return fmt.Errorf("catalog rebuild: %w", err)
	}
	if len(moved) > 0 {
		report(stderr, keptMessage(moved))
	}
	return nil
}

// keptMessage says where what an earlier rebuild left went, the catalog first.
func keptMessage(moved []catalog.Moved) string {
	to := make([]string, 0, len(moved))
	for _, m := range moved {
		to = append(to, m.To)
	}
	return fmt.Sprintf(T("warning: what an earlier rebuild left at %s is kept beside it, never removed, at %s: the old catalog, when that rebuild could not set it aside, or a catalog it did not finish"),
		moved[0].From, strings.Join(to, ", "))
}

// notInPlace says what a set-aside that failed left: the new catalog not yet in place, the old one where it was; or,
// once the swap went through, the new one in place, where the old one stays, where its log went, and the rename that
// puts them together; a rebuild run again keeps the old one beside the catalog under a name of its own (specs.md §9,
// §25).
func notInPlace(fresh string, err error) error {
	var half *catalog.OldNotSetAside
	switch {
	case !errors.As(err, &half):
		return fmt.Errorf(T("catalog rebuild: the new catalog is %s, not yet in place: %w"), fresh, err)
	case len(half.Log) == 0:
		return fmt.Errorf(T("catalog rebuild: the new catalog is in place at %s; the old one could not be renamed to %s, and stays at %s, which a rebuild run again keeps beside it under a name of its own: rename it to %s yourself: %w"),
			half.File, half.Want, half.At, half.Want, half.Err)
	default:
		return fmt.Errorf(T("catalog rebuild: the new catalog is in place at %s; the old one could not be renamed to %s, and stays at %s, which a rebuild run again keeps beside it under a name of its own, while its log went to %s: rename it to %s yourself, which puts them together: %w"),
			half.File, half.Want, half.At, strings.Join(half.Log, ", "), half.Want, half.Err)
	}
}

// rebuildInto fills the new catalog: its operations past the highest id the disks' trash and tmp/ name, and its files
// past the highest id their links folders name, both past those the old catalog gave, or 2^32 past the disks' when it
// cannot be read, then a full scan, which reads every copy whole. out.OpsAfter stays the disks' alone, as --json says.
func rebuildInto(ctx context.Context, c *config.Config, m disks.Machine, old, fresh string, clockWasAhead bool, out *catalogRebuildOutput, stderr io.Writer) (outcome *watch.Outcome, err error) {
	db, err := catalog.OpenPool(ctx, fresh, c.PoolID)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	filesAfter := int64(0)
	for i := range c.Disks {
		d := &c.Disks[i]
		if d.State == config.DiskFailed {
			continue
		}
		highest, files, err := highestOpID(m, d)
		if err != nil {
			report(stderr, fmt.Sprintf(T("warning: disk %s: the operations its trash and tmp/ name are not known (%v): a new one may meet an old one there, which costs it one io-error"), d.ID, err))
			continue
		}
		out.OpsAfter = max(out.OpsAfter, highest)
		filesAfter = max(filesAfter, files)
	}
	// A backup of the old catalog, put back after this rebuild, must name nothing the new one makes (specs.md §9; flaw
	// 91 of conformance/models/README.md).
	given, readErr := catalog.OldIDsGiven(ctx, old)
	if err := readErr; err != nil {
		report(stderr, fmt.Sprintf(T("warning: the catalog this rebuild replaces cannot be read (%v): the new one's ids start 2^32 past those the disks name, so that a backup of the old one, put back, names none of them"), err))
	}
	start := catalog.StartPast(catalog.Given{Op: out.OpsAfter, File: filesAfter}, given, readErr == nil)
	if err := catalog.StartOpsAfter(ctx, db, start.Op); err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	if err := catalog.StartFilesAfter(ctx, db, start.File); err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	// The newest time the old catalog saw stays the new one's, before any walk: the clock guard stands after the
	// rebuild as it did before, and the walks' looks take that time (specs.md §9, §15.6; flaw 95 of
	// conformance/models/README.md). --clock-was-ahead is the user's word that it came from a clock that was ahead.
	var oldNewest sql.NullInt64
	if readErr == nil && !clockWasAhead {
		oldNewest = given.Newest
	}
	now := m.Now()
	behind, err := catalog.RecordRebuild(ctx, db, now, oldNewest)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	if behind {
		report(stderr, fmt.Sprintf(T("warning: the clock (%s) is behind the newest time the catalog this rebuild replaces saw (%s), which the new one keeps: the clock guard stands after the rebuild as it did before. Give --clock-was-ahead if that time came from a clock that was ahead"),
			time.Unix(0, now).UTC().Format(time.RFC3339), time.Unix(0, oldNewest.Int64).UTC().Format(time.RFC3339)))
	}
	// Before the scan: a copy it finds gone is looked for in the journal, which knows the trash from here on.
	if out.TrashListed, err = listTrashAgain(ctx, c, m, db, stderr); err != nil {
		return nil, err
	}
	outcome, err = watch.Scan(ctx, db, c, m, watch.Options{Full: true})
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	if err := markersSeen(ctx, c, m, db, outcome, stderr); err != nil {
		return nil, err
	}
	return outcome, nil
}

// markersSeen records in the new catalog each disk's own marker seen, as a confirmation would, once the scan found the
// disk there: from then on, a confirmation that finds none makes it readonly, no-marker (specs.md §9, §10). A marker
// that cannot be read records nothing, with a warning.
func markersSeen(ctx context.Context, c *config.Config, m disks.Machine, db *sql.DB, outcome *watch.Outcome, stderr io.Writer) error {
	for i := range outcome.Disks {
		r := &outcome.Disks[i]
		d, err := diskOfConfig(c, r.ID)
		if err != nil || r.Verdict.State == disks.Missing {
			continue
		}
		text, found, err := ops.ReadMarkerAt(d.Mount, d.Workdir)
		if err != nil {
			report(stderr, fmt.Sprintf(T("warning: disk %s: its marker could not be read (%v): a confirmation records it once it can"), d.ID, err))
			continue
		}
		if _, own := disks.MarkerVerdict(r.Verdict, text, found, false, c.PoolID, d); own {
			if err := catalog.SetMarkerSeen(ctx, db, d.ID, d.UUID, m.Now()); err != nil {
				return fmt.Errorf("%w", err)
			}
		}
	}
	return nil
}

// listTrashAgain lists again the entries of each disk's trash, which a catalog made from the disks knew none of, so that
// none could be restored or purged (specs.md §9, §17). Nothing on a disk says why an entry went to the trash, nor
// exactly when: its time is the end of its folder's date, or now when that is later, so that it reads as no older
// than it is, and it expires the retention after it, never sooner than it would have. What the walk leaves out stays as
// it is, with a warning. An entry whose folder gives an id past those a name moves the counter to, or one an entry
// listed before it has already, is listed after the others under an id the catalog gives, renumbered, with a note.
func listTrashAgain(ctx context.Context, c *config.Config, m disks.Machine, db *sql.DB, stderr io.Writer) (int, error) {
	text, _ := c.Effective()["trash.retention"].(string)
	retention, err := value.ParseDuration(text)
	if err != nil {
		return 0, fmt.Errorf("trash.retention: %w", err)
	}
	now, listed := m.Now(), 0
	// The entries listed under ids the catalog gives, of every disk, last and together: those whose folders give ids
	// past those a name moves the counter to, and those whose folders give an id an entry listed before has already.
	var renumbered []catalog.RenumberedTrash
	for i := range c.Disks {
		d := &c.Disks[i]
		if d.State == config.DiskFailed {
			continue
		}
		if v := disks.Check(m, d); v.State == disks.Missing {
			report(stderr, fmt.Sprintf(T("warning: disk %s: its trash is not listed again, as it is missing (%s): run atoll catalog rebuild again once it is back"), d.ID, v.Reason))
			continue
		}
		found, err := foundTrash(m, d, func(place, why string) {
			report(stderr, fmt.Sprintf(T("warning: disk %s: %s in its trash is no entry (%s), and stays as it is"), d.ID, place, why))
		}, watch.LimitsOf(c, d).Own())
		if err != nil {
			report(stderr, fmt.Sprintf(T("warning: disk %s: its trash could not be listed again (%v)"), d.ID, err))
			continue
		}
		list := make([]catalog.FoundTrash, 0, len(found))
		for j := range found {
			e := &found[j]
			deleted := min(e.Day.AddDate(0, 0, 1).UnixNano(), now)
			entry := catalog.FoundTrash{OpID: e.OpID, Chunks: e.Chunks, Path: e.Path, TrashPath: e.TrashPath, Size: e.Size,
				FileKey: e.FileKey, MtimeNS: e.MtimeNS, DeletedNS: deleted, ExpiresNS: ops.AddRetention(deleted, retention)}
			if e.OpID > catalog.MaxNamedID {
				renumbered = append(renumbered, catalog.RenumberedTrash{Disk: d.ID, FoundTrash: entry})
				continue
			}
			list = append(list, entry)
		}
		left, err := catalog.ListTrashAgain(ctx, db, d.ID, list)
		if err != nil {
			return listed, fmt.Errorf("%w", err)
		}
		for j := range left {
			renumbered = append(renumbered, catalog.RenumberedTrash{Disk: d.ID, FoundTrash: left[j]})
		}
		listed += len(list) - len(left)
	}
	given, err := catalog.ListTrashRenumbered(ctx, db, renumbered)
	if err != nil {
		return listed, fmt.Errorf("%w", err)
	}
	for j := range given {
		note := T("note: disk %s: %s in its trash is listed again as operation %d, as the id its folder gives another entry has already")
		if given[j].OpID > catalog.MaxNamedID {
			note = T("note: disk %s: %s in its trash is listed again as operation %d, as the id its folder gives is past those a name moves the counter to")
		}
		report(stderr, fmt.Sprintf(note, given[j].Disk, given[j].TrashPath, given[j].Given))
	}
	return listed + len(given), nil
}

// foundTrash lists a disk's trash through a handle on its top, as far as limits let a walk of its own folders go.
func foundTrash(m disks.Machine, d *config.Disk, left func(place, why string), limits watch.Limits) ([]ops.FoundEntry, error) {
	handle, err := ops.Open(m, d, 0)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	defer handle.Close()
	found, err := handle.FoundTrash(left, limits)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return found, nil
}

// highestOpID reads the highest operation id a disk's work folder names, and the highest file id its links folder
// names, through a handle on its top.
func highestOpID(m disks.Machine, d *config.Disk) (op, file int64, err error) {
	if v := disks.Check(m, d); v.State == disks.Missing {
		return 0, 0, fmt.Errorf(T("it is missing (%s)"), v.Reason)
	}
	handle, err := ops.Open(m, d, 0)
	if err != nil {
		return 0, 0, fmt.Errorf("%w", err)
	}
	defer handle.Close()
	if op, err = handle.HighestOpID(); err != nil {
		return 0, 0, fmt.Errorf("%w", err)
	}
	if file, err = handle.HighestLinkID(); err != nil {
		return 0, 0, fmt.Errorf("%w", err)
	}
	return op, file, nil
}

func writeRebuild(out *catalogRebuildOutput, asJSON bool, code int, stdout, stderr io.Writer) int {
	var err error
	if asJSON {
		err = writeJSON(stdout, out)
	} else {
		var b bytes.Buffer
		switch {
		case !out.Done:
			fmt.Fprintf(&b, T("would set %s aside, and make a new catalog from what the disks hold, reading every copy whole: --yes to do it\n"), out.Catalog)
		case out.SetAside != nil:
			fmt.Fprintf(&b, T("a new catalog at %s; the old one is at %s\n"), out.Catalog, *out.SetAside)
		default:
			fmt.Fprintf(&b, T("a new catalog at %s\n"), out.Catalog)
		}
		if out.Done {
			err = printScan(&b, scanOutput{Disks: out.Disks, Conflicts: out.Conflicts})
		}
		if err == nil {
			err = writeText(stdout, b.String())
		}
	}
	if err != nil {
		return failure(stderr, err)
	}
	return code
}
