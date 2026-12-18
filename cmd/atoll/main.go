// Command atoll is the Atoll CLI and daemon, in one binary (specs.md §25).
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/telemetry"
	"github.com/peondusud/atoll/internal/watch"
)

// The exit codes of specs.md §29.3.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
	// exitConfirm says that a command was not allowed to do what it would have done (specs.md §29.3).
	exitConfirm = 3
	// exitPartial says that part of what was asked could not be done (specs.md §29.3).
	exitPartial = 4
)

// defaultConfig is where the configuration lives (specs.md §25).
const defaultConfig = "/etc/atoll/atoll.toml"

func main() {
	limitMemory()
	french = wantsFrench(os.Getenv)
	processLogs = telemetry.NewLogs(os.Stderr, logResource()...)
	slog.SetDefault(slog.New(processLogs))
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// newMachine gives what a command asks of the machine about its disks and the time: the machine itself, or in a
// conformance build its control file (disks.NewMachine). Only a unit test of a command changes it, for disks as
// folders.
var newMachine = disks.NewMachine

// processLogs is the handler of every log of the process, on standard error: JSON lines by default, in the format the
// configuration gives once it loads (specs.md §23.2). Only main sets it: a test that runs a command in its own process
// leaves the default logger as it is.
var processLogs *telemetry.Logs

// logResource is what each record of the log says of the process: OpenTelemetry's service and host (specs.md §23.2).
func logResource() []slog.Attr {
	attrs := []slog.Attr{slog.String("service.name", "atoll"), slog.String("service.version", atollVersion())}
	if host, err := os.Hostname(); err == nil && host != "" {
		attrs = append(attrs, slog.String("host.name", host))
	}
	return attrs
}

// logsFor gives the handler a process that runs for good logs through: the process's own, or, for a test that runs
// it in its own process, one on the writer the test gives.
func logsFor(stderr io.Writer) *telemetry.Logs {
	if processLogs != nil {
		return processLogs
	}
	return telemetry.NewLogs(stderr, logResource()...)
}

// softMemoryLimit keeps the process under the 200 MB of specs.md §26 at 200,000 files a disk, with what is outside
// the Go heap: SQLite's own allocator, about 10 MiB, and the binary's pages, 23.5 MiB on 2026-12-04 with the gRPC and
// protobuf the OTLP exporters brought in, where they were 15 when the limit was 155 MiB. OpenTelemetry v1.48.0 took
// gRPC out again on 2026-12-09, 6.5 MB less on disk, its pages not measured since. It costs no time there, measured,
// as the collector only works harder near the limit. A larger pool goes past it and is slowed down, not stopped:
// GOMEMLIMIT raises it.
const softMemoryLimit = 148 << 20

// limitMemory sets the soft limit, and turns transparent huge pages off for the process and what it starts: the
// kernel kept in them memory the runtime had given back, up to 43 MiB past the limit at that size, and the peaks moved
// by some 30 MiB from one run to the next (specs.md §26). A kernel that does not know the flag leaves them as they are.
func limitMemory() {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(softMemoryLimit)
	}
	_ = unix.Prctl(unix.PR_SET_THP_DISABLE, 1, 0, 0, 0)
}

func run(args []string, stdout, stderr io.Writer) int {
	configPath := defaultConfig
	if len(args) > 0 {
		value, isConfig := strings.CutPrefix(args[0], "--config=")
		switch {
		case isConfig:
			configPath, args = value, args[1:]
		case args[0] == "--config" && len(args) == 1:
			return usage(stderr, T("--config needs a path"))
		case args[0] == "--config":
			configPath, args = args[1], args[2:]
		}
	}
	if len(args) == 0 {
		return usage(stderr, T("no command: atoll --help lists them"))
	}
	switch {
	case args[0] == "--version":
		// The version of the build, as atoll_build_info gives it, before any configuration is read (specs.md §25).
		if len(args) > 1 {
			return usage(stderr, T("--version takes nothing after it"))
		}
		if err := writeText(stdout, "atoll "+atollVersion()+"\n"); err != nil {
			return failure(stderr, err)
		}
		return exitOK
	case args[0] == "--help" || args[0] == "-h" || (args[0] == "help" && len(args) == 1):
		return writeHelp("", "", stdout, stderr)
	case args[0] == "help" && len(args) == 2:
		return writeHelp(args[1], "", stdout, stderr)
	case args[0] == "help":
		return usage(stderr, T("help takes one command at most"))
	case helpAsked(args[1:]):
		// What comes right after a command's name is its subcommand, when it has any: a flag there is not one.
		sub := ""
		if !strings.HasPrefix(args[1], "-") {
			sub = args[1]
		}
		return writeHelp(args[0], sub, stdout, stderr)
	}
	switch args[0] {
	case "rules":
		return runRules(configPath, args[1:], stdout, stderr)
	case "disk":
		return runDisk(configPath, args[1:], stdout, stderr)
	case "init":
		return runInit(configPath, args[1:], stdout, stderr)
	case "scan":
		return runScan(configPath, args[1:], stdout, stderr)
	case "status":
		return runStatus(configPath, args[1:], stdout, stderr)
	case "prune":
		return runPrune(configPath, args[1:], stdout, stderr)
	case "replicate":
		return runReplicate(configPath, args[1:], stdout, stderr)
	case "trash":
		return runTrash(configPath, args[1:], stdout, stderr)
	case "daemon":
		return runDaemon(configPath, args[1:], stdout, stderr)
	case "guard":
		return runGuard(configPath, args[1:], stdout, stderr)
	case "mergerfs-config":
		return runMergerfsConfig(configPath, args[1:], stdout, stderr)
	case "polkit-rule":
		return runPolkitRule(configPath, args[1:], stdout, stderr)
	case "mount":
		return runMount(configPath, args[1:], stderr)
	case "notify":
		return runNotify(configPath, args[1:], stdout, stderr)
	case "names":
		return runNames(configPath, args[1:], stdout, stderr)
	case "scrub":
		return runScrub(configPath, args[1:], stdout, stderr)
	case "repair":
		return runRepair(configPath, args[1:], stdout, stderr)
	case "dupes":
		return runDupes(configPath, args[1:], stdout, stderr)
	case "conflicts":
		return runConflicts(configPath, args[1:], stdout, stderr)
	case "capacity":
		return runCapacity(configPath, args[1:], stdout, stderr)
	case "balance":
		return runBalance(configPath, args[1:], stdout, stderr)
	case "catalog":
		return runCatalog(configPath, args[1:], stdout, stderr)
	default:
		return usage(stderr, fmt.Sprintf(T("unknown command %q"), args[0]))
	}
}

// setFlag records a flag that takes no value. Given twice, it is a usage error (specs.md §25).
func setFlag(flag *bool, name string) error {
	if *flag {
		return fmt.Errorf(T("%s comes twice"), name)
	}
	*flag = true
	return nil
}

// lockCatalog takes the catalog's lock, waiting while another command or the daemon's pass holds it, and says
// so once on standard error (specs.md §25).
func lockCatalog(ctx context.Context, c *config.Config, stderr io.Writer) (func(), error) {
	return fsx.WaitLockFile(ctx, catalogPath(c), func() {
		report(stderr, T("waiting for the catalog: another command, or a pass of the daemon, holds it"))
	})
}

// lockedCatalog takes the catalog's lock, waiting for it as lockCatalog does, and only then opens the catalog: the order
// the daemon keeps for a pass (specs.md §15.13, §25). A command that opened the catalog first held, while it waited,
// the catalog of before: a rebuild that ended meanwhile had set that one aside, and the command worked there, its
// journal included. And each try for the lock closed a descriptor of the catalog's file, which drops the locks SQLite
// holds on it for the process. done closes the catalog and then lets go of the lock, in that order for the same
// reason. A catalog that is not there has no lock to take: the answer is the one opening it gives.
func lockedCatalog(ctx context.Context, c *config.Config, stderr io.Writer) (db *sql.DB, done func() error, err error) {
	file := catalogPath(c)
	release, err := lockCatalog(ctx, c, stderr)
	switch {
	case fsx.IsAbsent(err):
		return nil, nil, catalog.Missing(file)
	case err != nil:
		return nil, nil, err
	}
	db, err = catalog.OpenPool(ctx, file, c.PoolID)
	if err != nil {
		release()
		return nil, nil, fmt.Errorf("%w", err)
	}
	warnClockBehind(ctx, db, stderr)
	return db, func() error {
		err := db.Close()
		release()
		return err
	}, nil
}

// warnClockBehind says, to a command that opens the catalog to write, that the clock guard stands: the wall clock is
// earlier than the newest time the catalog saw (specs.md §15.6). What cannot be read here is said by whatever the
// command reads next.
func warnClockBehind(ctx context.Context, db *sql.DB, stderr io.Writer) {
	now, err := nowOf()
	if err != nil {
		return
	}
	newest, behind, err := catalog.ClockBehind(ctx, db, now)
	if err != nil || !behind {
		return
	}
	report(stderr, fmt.Sprintf(T("warning: the clock (%s) is behind the newest time the catalog saw (%s): until it gets there, no changed copy is judged, no copy is written, nothing leaves the trash for its age, and what goes to the trash is dated that time. Check the clock: timedatectl"),
		time.Unix(0, now).UTC().Format(time.RFC3339), time.Unix(0, newest).UTC().Format(time.RFC3339)))
}

// lockedConfig takes the catalog's lock for a command that edits the configuration, then reads the configuration
// again: the command that held the lock may have written it, and this one edits what that one left (specs.md §10,
// §25). first is the configuration as the command read it to find the catalog. Read only before the wait, the text
// was that of before the other command: the second of two disk commands run at once failed for a file "changed since
// it was read", having changed nothing. A configuration that names another catalog by then is one this lock does
// not cover: the command gives up.
func lockedConfig(ctx context.Context, configPath string, first *config.Config, stderr io.Writer) (text []byte, c *config.Config, release func(), err error) {
	release, err = lockCatalog(ctx, first, stderr)
	if err != nil {
		return nil, nil, nil, err
	}
	text, c, err = readConfig(configPath)
	if err == nil && catalogPath(c) != catalogPath(first) {
		err = errors.New(T("the configuration names another catalog since this command started: nothing is changed, run it again"))
	}
	if err == nil {
		err = upToDate(ctx, c)
	}
	if err != nil {
		release()
		return nil, nil, nil, err
	}
	return text, c, release, nil
}

// upToDate brings the catalog up to this version of Atoll for a command that holds its lock and looks at the catalog
// after, each time as what holds no lock does, since its --dry-run holds none: its schema and the keys of its names
// (specs.md §9, §25).
func upToDate(ctx context.Context, c *config.Config) error {
	db, err := catalog.OpenPool(ctx, catalogPath(c), c.PoolID)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// configInPlace says what a replacement of the configuration left (fsx.ReplaceFile): the new one in place, with a
// warning when its folder could not be synced after, or an error, the file then as it was.
func configInPlace(err error, warn func(kind, message string)) (partial bool, failed error) {
	if errors.Is(err, fsx.ErrNotSynced) {
		warn(warnConfigNotSynced, fmt.Sprintf(T("the configuration is written, but a power cut now could bring the one before back: %v"), err))
		return true, nil
	}
	return false, err
}

func usage(stderr io.Writer, message string) int {
	report(stderr, message)
	return exitUsage
}

func failure(stderr io.Writer, err error) int {
	report(stderr, err.Error())
	if errors.Is(err, catalog.ErrBehind) {
		// What brings it up to date, in the user's language (specs.md §9, §25).
		report(stderr, T("the catalog is that of a release of Atoll before this one, and this command, which takes no lock, leaves it so: restarting the daemon brings it up to date, as does a command that takes the catalog's lock, such as atoll scan, after which a daemon of the release before refuses it"))
	}
	if errors.Is(err, watch.ErrCatalogOlder) {
		// What to do, in the user's language: the error itself comes from below the CLI (specs.md §9).
		report(stderr, T("the catalog is older than what a disk holds, as a backup put back is: atoll catalog rebuild makes a new catalog from the disks"))
	}
	return exitError
}

// report writes a line for a person on standard error: a usage error, an error, or a warning. What the message holds
// of a path, an argument, a label or an error from below the CLI may hold a control or a format character, or bytes
// that are not UTF-8, which are escaped (names.Escaped), so that the line writes no line of its own and reorders or
// hides nothing (specs.md §25).
func report(stderr io.Writer, message string) {
	// Nothing is left to tell, should standard error fail too: the exit code still says it.
	_, _ = fmt.Fprintf(stderr, "atoll: %s\n", names.Escaped(message))
}
