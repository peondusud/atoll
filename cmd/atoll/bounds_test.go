package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/telemetry"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/watch"
)

func said(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n%q\nwant\n%q", what, got, want)
	}
}

func ptr[T any](v T) *T { return &v }

func TestTheTextOfStatus(t *testing.T) {
	var b bytes.Buffer
	err := textStatus{w: &b}.end(&statusSummary{
		Disks: []statusDisk{
			{ID: "t1", State: "online", Mount: "/a", FS: "ext4", Copies: 2, Bytes: 30, Free: ptr(int64(5)), Capacity: ptr(int64(9)), LastSeen: ptr("then"), LinksUnnamed: 1, NamesDisagree: 2},
			{ID: "t2", State: "missing", Mount: "/b", FS: "ntfs"},
		},
		FilesTotal: 4, FilesAtLevel: 1, BytesTotal: 200, BytesAtLevel: 50, BytesPlaced: 100, ByState: map[string]int{"ok": 3, "pending": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	said(t, "status", b.String(), "t1: online (/a, ext4), 2 copies, 30 bytes, 5 of 9 bytes free, seen then\n"+
		"  1 links of the guard hold data nothing names: they stay in Atoll/links, for you to look at\n"+
		"  2 operations stay planned: names and records disagree on its volume, which needs a repair with chkdsk /f on Windows\n"+
		"t2: missing (/b, ntfs), 0 copies, 0 bytes\n"+
		"files: 4, at their level: 1 (25.0 %)\nbytes: 200, at their level: 50 (25.0 %)\nbytes correctly placed: 100 (50.0 %)\n  pending: 1\n  ok: 3\n")
	b.Reset()
	if err := (textStatus{w: &b}).end(&statusSummary{}); err != nil {
		t.Fatal(err)
	}
	said(t, "an empty pool", b.String(), "files: 0, at their level: 0\nbytes: 0, at their level: 0\nbytes correctly placed: 0\n")
	var text strings.Builder
	printStatusFile(&text, &statusFile{Path: "a", State: "ok", Size: 7, Mtime: "m", Replicas: 1, Original: ptr("t2"), Copies: []statusCopy{
		{Disk: "t1", State: "ok", Mtime: ptr("n")}, {Disk: "t2", State: "ok", Created: ptr("c")}}})
	printStatusFile(&text, &statusFile{Path: "b", State: "pending", Copies: []statusCopy{{Disk: "t1", State: "stale"}}})
	said(t, "a file", text.String(), "a: ok, 7 bytes, modified m, wants 2 copies\n  t1: ok, modified n\n  t2: ok, created c, original\n"+
		"b: pending, 0 bytes, modified , wants 1 copies\n  t1: stale\n")
}

func TestWhatACommandThatWritesExitsWith(t *testing.T) {
	for _, c := range []struct {
		dryRun bool
		s      trash.Summary
		want   int
	}{
		{false, trash.Summary{}, exitOK},
		{true, trash.Summary{ToDo: 1, Stayed: 1, DiskLost: true}, exitOK},
		{false, trash.Summary{ToDo: 1}, exitConfirm},
		{false, trash.Summary{ToDo: 1, Stayed: 1}, exitConfirm},
		{false, trash.Summary{Stayed: 1}, exitPartial},
		{false, trash.Summary{DiskLost: true}, exitPartial},
		{false, trash.Summary{ClockHeld: 1}, exitConfirm},
		{false, trash.Summary{ClockHeld: 1, Stayed: 1}, exitPartial},
	} {
		if got := exitOf(&writeFlags{dryRun: c.dryRun}, &c.s); got != c.want {
			t.Errorf("%+v: %d, want %d", c, got, c.want)
		}
	}
	for _, c := range []struct {
		partial, found, applied, dryRun bool
		want                            int
	}{
		{want: exitOK}, {partial: true, found: true, want: exitPartial}, {found: true, want: exitConfirm},
		{found: true, applied: true, want: exitOK}, {found: true, dryRun: true, want: exitOK},
	} {
		if got := exitOfFound(c.partial, c.found, c.applied, c.dryRun); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
	for _, c := range []struct {
		s    jobs.ReplicateSummary
		want int
	}{
		{jobs.ReplicateSummary{Applied: true}, exitOK}, {jobs.ReplicateSummary{Applied: true, Failed: 1}, exitPartial},
		{jobs.ReplicateSummary{Applied: true, DiskLost: true}, exitPartial}, {jobs.ReplicateSummary{Failed: 1, DiskLost: true}, exitOK},
		{jobs.ReplicateSummary{ClockHeld: true}, exitConfirm},
	} {
		if got := exitOfCopies(&c.s); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
	one := []string{"a"}
	for _, c := range []struct {
		d            jobs.ScrubDisk
		kept, toMove bool
	}{
		{jobs.ScrubDisk{Corrupt: one, Changed: one}, false, false}, {jobs.ScrubDisk{Kept: one}, true, false}, {jobs.ScrubDisk{Conflict: one}, true, false},
		{jobs.ScrubDisk{Quarantined: one}, false, true}, {jobs.ScrubDisk{Repaired: one}, false, true}, {jobs.ScrubDisk{Kept: one, Repaired: one}, true, true},
	} {
		if kept, toMove := scrubFound([]jobs.ScrubDisk{{}, c.d, {}}); kept != c.kept || toMove != c.toMove {
			t.Errorf("%+v: %v, %v", c.d, kept, toMove)
		}
	}
}

func TestTheEndOfACommandThatWrites(t *testing.T) {
	full := []string{"t1"}
	for _, c := range []struct {
		what             string
		asJSON, withSize bool
		s                trash.Summary
		want             string
	}{
		{"to do", false, true, trash.Summary{ToDo: 2, Bytes: 9, Stayed: 1}, "2 to do, 9 bytes, and 1 staying: nothing was written\n"},
		{"to do, no size", false, false, trash.Summary{ToDo: 2, Bytes: 9, Stayed: 1}, "2 to do, and 1 staying: nothing was written\n"},
		{"nothing to do", false, true, trash.Summary{Bytes: 9}, "9 bytes, and 0 staying\n"},
		{"done", false, true, trash.Summary{Applied: true, ToDo: 2, Bytes: 9}, "9 bytes, and 0 staying\n"},
		{"done, no size", false, false, trash.Summary{Applied: true, ToDo: 2, Stayed: 3}, "3 staying\n"},
		{"nothing, no size", false, false, trash.Summary{}, "0 staying\n"},
		{"full", false, false, trash.Summary{Full: full}, "the trash of t1 still holds more than trash.max_size: what is left there waits for its time\n0 staying\n"},
		{"JSON", true, true, trash.Summary{Applied: true, Bytes: 9}, "{\n  \"entries\": [],\n  \"applied\": true,\n  \"bytes\": 9\n}\n"},
		{"JSON, full", true, false, trash.Summary{Full: full}, "{\n  \"entries\": [],\n  \"applied\": false,\n  \"full\": [\n    \"t1\"\n  ]\n}\n"},
	} {
		var b bytes.Buffer
		if err := endWrite(&b, newJSONList(&b, "entries"), c.asJSON, &c.s, c.withSize); err != nil {
			t.Fatal(err)
		}
		said(t, c.what, b.String(), c.want)
	}
}

func TestTheArgumentsOfEachCommand(t *testing.T) {
	reads := map[string]func(args []string) error{
		"dupes":        func(a []string) error { _, err := parseDupes(a); return err },
		"names check":  func(a []string) error { _, err := parseNamesCheck(a); return err },
		"repair":       func(a []string) error { _, err := parseRepair(a); return err },
		"scrub":        func(a []string) error { _, err := parseScrub(a); return err },
		"scan":         func(a []string) error { _, err := parseScan(a); return err },
		"rules":        func(a []string) error { _, err := parseExplain(a); return err },
		"restore":      func(a []string) error { _, err := parseRestore(a); return err },
		"disk replace": func(a []string) error { _, _, err := splitReplace(a); return err },
	}
	for _, c := range []struct{ command, args, want string }{
		{"dupes", "", ""}, {"dupes", "--json --path a --min-size=1B", ""}, {"dupes", "--path=a --json", ""},
		{"dupes", "--json --json", "--json comes twice"}, {"dupes", "--json --zz", `unknown argument "--zz"`}, {"dupes", "--path", "--path needs a value"},
		{"names check", "", ""}, {"names check", "--json --path a", ""}, {"names check", "--json --json", "--json comes twice"}, {"names check", "--json --zz", `unknown argument "--zz"`},
		{"repair", "a", ""}, {"repair", "--disk t1 --mode chunk --json --yes a", ""}, {"repair", "a --disk=t1 --mode=half", `--mode: "half" is neither chunk nor file`},
		{"repair", "--dry-run a", ""}, {"repair", "a --yes --dry-run", "--dry-run and --yes do not go together"}, {"repair", "a --dry-run --dry-run", "--dry-run comes twice"},
		{"repair", "a --yes --yes", "--yes comes twice"}, {"repair", "a --json --json", "--json comes twice"}, {"repair", "--disk=t1 --zz", `unknown argument "--zz"`},
		{"repair", "", "a path is needed"}, {"repair", "a --disk", "--disk needs a value"},
		{"scrub", "--json --yes --budget 1h --disk t1 --path a", ""}, {"scrub", "--json --json", "--json comes twice"}, {"scrub", "--budget 0s", `--budget: "0s" is no positive duration`},
		{"scrub", "--budget soon", `--budget: "soon" is no positive duration`}, {"scrub", "--budget 1s", ""},
		{"scan", "--json --full --disk t1", ""}, {"scan", "--json --json", "--json comes twice"}, {"scan", "--json --zz", `unknown argument "--zz"`},
		{"rules", "a --json", ""}, {"rules", "a --json --json", "--json comes twice"}, {"rules", "a --size", "--size needs a size"},
		{"restore", "-- --a", ""}, {"restore", "-- a --to", "want one path, got 2"}, {"restore", "--yes -- a", ""}, {"restore", "a --op 1", "want a path or --op, not both"},
		{"disk replace", "t1 --with /b", ""}, {"disk replace", "t1 --with=/b --id t9 --domain d --tags a,b --zz", ""}, {"disk replace", "t1 --with /b --id", ""},
		{"disk replace", "t1", "want <id> --with <mount point>"}, {"disk replace", "--with /b", "want <id> --with <mount point>"}, {"disk replace", "t1 --with", "--with needs a mount point"},
		{"disk replace", "t1 --with= t2", "--with needs a mount point"}, {"disk replace", "t1 --with /b --zz t9", `one disk to replace, not "t9" too`},
	} {
		got := ""
		if err := reads[c.command](strings.Fields(c.args)); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s %s: %q, want %q", c.command, c.args, got, c.want)
		}
	}
	old, rest, err := splitReplace(strings.Fields("--id t9 --domain d t1 --tags a --dry-run --with /b"))
	if err != nil || old != "t1" || strings.Join(rest, " ") != "--id t9 --domain d --tags a --dry-run -- /b" {
		t.Errorf("%q, %q, %v", old, rest, err)
	}
	if got, err := parseRepair(strings.Fields("--disk t1 --mode file a")); err != nil || got.disk != "t1" || got.mode != "file" || got.under != "a" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestTheArgumentsRefusedBeforeAnythingIsRead(t *testing.T) {
	none := t.TempDir() + "/none.toml"
	for _, c := range []struct {
		args string
		code int
		want string
	}{
		{"guard confirm --disk t1", exitError, ""}, {"guard confirm --disk=t1 --kind=modifications --json --dry-run", exitError, ""},
		{"guard reject --kind deletions --disk t1", exitError, ""},
		{"guard confirm --disk", exitUsage, `unknown argument "--disk"`}, {"guard confirm --disk=", exitUsage, `unknown argument "--disk="`},
		{"guard confirm --disk t1 --disk t2", exitUsage, `unknown argument "--disk"`}, {"guard confirm --disk t1 --disk=t2", exitUsage, `unknown argument "--disk=t2"`},
		{"guard confirm --disk t1 --kind", exitUsage, `unknown argument "--kind"`}, {"guard confirm --disk t1 --kind deletions --kind deletions", exitUsage, `unknown argument "--kind"`},
		{"guard confirm --disk t1 --kind=deletions --kind=deletions", exitUsage, `unknown argument "--kind=deletions"`},
		{"conflicts resolve --zz", exitUsage, `unknown argument "--zz"`}, {"conflicts resolve a b", exitUsage, `unknown argument "b"`},
		{"conflicts resolve --yes --yes", exitUsage, "--yes comes twice"}, {"conflicts resolve --keep", exitUsage, "--keep needs a value"},
		{"conflicts resolve --keep t1 --keep t2", exitUsage, "--keep comes twice"}, {"conflicts resolve --keep=/a", exitUsage, `--keep: "/a" is no disk id`},
		{"conflicts resolve /a", exitUsage, "conflicts resolve: "}, {"conflicts resolve --keep t1", exitUsage, "a path is needed"},
		{"conflicts resolve a", exitUsage, "--keep is needed"}, {"conflicts resolve a --keep t1 --yes --dry-run", exitUsage, "do not go together"},
		{"conflicts resolve a --keep t1", exitError, ""}, {"conflicts list --json --json", exitUsage, "--json comes twice"},
		{"daemon --until-idle --until-idle", exitUsage, "--until-idle comes twice"}, {"guard list --json --json", exitUsage, "--json comes twice"},
		{"guard confirm --json --json", exitUsage, "--json comes twice"}, {"guard confirm --dry-run --dry-run", exitUsage, "--dry-run comes twice"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"--config", none}, strings.Fields(c.args)...), &stdout, &stderr); code != c.code || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%s: exit %d, %q", c.args, code, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--config", none, "guard", "confirm", "--disk", "", "--json"}, &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), `unknown argument "--disk"`) {
		t.Errorf("an empty disk: exit %d, %q", code, stderr.String())
	}
	stderr.Reset()
	if code := run(nil, &stdout, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "no command") {
		t.Errorf("no command: exit %d, %q", code, stderr.String())
	}
	for _, h := range commandHelps() {
		stdout.Reset()
		if code := run([]string{"help", h.name}, &stdout, &stderr); code != exitOK || stdout.Len() == 0 {
			t.Errorf("help %s: exit %d", h.name, code)
		}
	}
	if subs := (&commandHelp{synopsis: []string{"atoll x", "atoll x list", "atoll x [--a]", "atoll x <id>", "atoll x --b", "atoll x show <id>"}}).subcommands(); strings.Join(subs, " ") != "list show" {
		t.Errorf("%q", subs)
	}
}

func TestWhatTheGuardsHoldIsSaid(t *testing.T) {
	var b bytes.Buffer
	if err := (&textDaemon{w: &b}).end(&jobs.Outcome{Guards: []jobs.GuardLine{
		{Disk: "t1", Kind: jobs.GuardModifications, Window: jobs.WindowDay, Count: 3},
		{Disk: "t2", Kind: jobs.GuardModifications, Count: 4},
		{Disk: "t3", Kind: jobs.GuardDeletions, Count: 5},
	}}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	want := []string{"t1: the mass-modification guard holds what changed after 3 files modified within a day: ",
		"t2: the mass-modification guard holds what changed after 4 files modified: ", "t3: the mass-deletion guard holds 5 copies: "}
	if len(lines) < len(want) {
		t.Fatalf("%q", lines)
	}
	for i := range want {
		if !strings.HasPrefix(lines[i], want[i]) {
			t.Errorf("%q, want %q", lines[i], want[i])
		}
	}
}

func TestWhatAScrubFoundIsSaid(t *testing.T) {
	out := &scrubOutput{Disks: []scrubDiskOutput{{ID: "t1"}, {ID: "t2", Scrubbed: true, CopiesRead: 2, BytesRead: 9,
		Corrupt: pathItems([]string{"a"}), Repaired: pathItems([]string{"b"}), Quarantined: pathItems([]string{"c"})}}}
	for yes, want := range map[bool]string{
		false: "  to repair with --yes: b\n  to move to the trash with --yes: c\n",
		true:  "  repaired: b\n  moved to the trash: c\n",
	} {
		if got := scrubText(out, yes); got != "disk t1: not scrubbed\ndisk t2: 2 copies read, 9 bytes\n  corrupt: a\n"+want {
			t.Errorf("yes %v:\n%s", yes, got)
		}
	}
}

func TestWhatAResolutionDidIsSaid(t *testing.T) {
	out := func(applied, resolved bool) *conflictsResolveOutput {
		return &conflictsResolveOutput{pathItem: pathItems([]string{"a"})[0], Keep: "t1", Applied: applied, Resolved: resolved,
			Copies: []conflictCopyOutput{{Disk: "t2", Outcome: "trashed"}}}
	}
	for _, c := range []struct {
		out  *conflictsResolveOutput
		toDo int
		want string
	}{
		{out(true, true), 0, "resolved: the next pass makes its copies from t1\n"},
		{out(false, false), 1, "1 to the trash, 7 bytes: nothing was written\n"},
		{out(false, false), 0, "still in conflict: "},
		{out(true, false), 1, "still in conflict: "},
	} {
		var summary trash.ResolveSummary
		summary.ToDo, summary.Bytes = c.toDo, 7
		if got := resolveText(c.out, &summary); !strings.HasPrefix(got, "a (t2): trashed\n"+c.want) {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestWhatAPassWrites(t *testing.T) {
	decision, operation := &jobs.Decision{Path: "a", Kind: "renamed", To: "b"}, &jobs.Operation{Disk: "t1", Kind: "trash", Path: "a", Reason: "deleted", Outcome: "trashed"}
	const rest = "\n  \"guards\": [],\n"
	for _, c := range []struct {
		what                 string
		decisions, operation bool
		want                 string
	}{
		{"nothing", false, false, ",\n  \"decisions\": [],\n  \"operations\": [],"},
		{"decisions", true, false, ",\n  \"decisions\": [\n    {\n      \"path\": \"a\",\n      \"decision\": \"renamed\",\n      \"to\": \"b\"\n    },\n    {\n      \"path\": \"a\",\n      \"decision\": \"renamed\",\n      \"to\": \"b\"\n    }\n  ],\n  \"operations\": [],"},
		{"operations", false, true, ",\n  \"decisions\": [],\n  \"operations\": [\n    {\n"},
		{"both", true, true, "    }\n  ],\n  \"operations\": [\n    {\n"},
	} {
		var b bytes.Buffer
		j := &jsonDaemon{w: &b}
		if err := j.Disks(nil); err != nil {
			t.Fatal(err)
		}
		if c.decisions {
			for range 2 {
				if err := j.Decision(decision); err != nil {
					t.Fatal(err)
				}
			}
		}
		if c.operation {
			if err := j.Operation(operation); err != nil {
				t.Fatal(err)
			}
		}
		if err := j.end(&jobs.Outcome{}); err != nil {
			t.Fatal(err)
		}
		if got := b.String(); !strings.Contains(got, c.want) || !strings.Contains(got, rest) || strings.Count(got, `"decisions"`) != 1 || strings.Count(got, `"operations"`) != 1 {
			t.Errorf("%s:\n%s", c.what, got)
		}
		conformsTo(t, "daemon.schema.json", b.Bytes())
	}
	if err := (&jsonDaemon{w: brokenWriter{}}).Decision(decision); err == nil {
		t.Error("a decision on a broken output")
	}
	var b bytes.Buffer
	for _, d := range []*jobs.Decision{decision, {Path: "c", Kind: "deleted"}} {
		if err := (&textDaemon{w: &b}).Decision(d); err != nil {
			t.Fatal(err)
		}
	}
	said(t, "decisions", b.String(), "renamed a -> b\ndeleted c\n")
	if got := daemonDecisionOf(&jobs.Decision{Path: "c", Kind: "deleted"}); got.To != "" || daemonDecisionOf(decision).To != "b" {
		t.Errorf("%+v", got)
	}
	if got := daemonOperationOf(operation); got.To != "" || daemonOperationOf(&jobs.Operation{Path: "a", To: "b"}).To != "b" {
		t.Errorf("%+v", got)
	}
}

func TestTheTextOfAGuardsAnswer(t *testing.T) {
	at := ptr("then")
	held := &[]pathItem{{Path: "a"}}
	for _, c := range []struct {
		what   string
		dryRun bool
		answer guardAnswer
		want   string
	}{
		{"confirm", true, guardAnswer{UpTo: at, Paths: held}, "a dry run: nothing was written\nt1: a confirm would go up to then\n  held: a\n"},
		{"reject", true, guardAnswer{UpTo: at}, "a dry run: nothing was written\nt1: a reject would go up to then\n"},
		{"confirm", true, guardAnswer{}, "a dry run: nothing was written\nt1: nothing to confirm\n"},
		{"reject", true, guardAnswer{}, "a dry run: nothing was written\nt1: nothing to reject\n"},
		{"confirm", false, guardAnswer{UpTo: at}, "t1: confirm up to then\n"}, {"reject", false, guardAnswer{UpTo: at}, "t1: reject up to then\n"},
		{"confirm", false, guardAnswer{}, "t1: nothing to confirm\n"}, {"reject", false, guardAnswer{}, "t1: nothing to reject\n"},
	} {
		said(t, c.what, guardText(&guardRequest{what: c.what, disk: "t1", dryRun: c.dryRun}, &c.answer), c.want)
	}
	failed := errors.New("no")
	for _, c := range []struct {
		err          error
		window, want string
	}{
		{nil, "", ""}, {failed, "", "the daemon was not told, no: its next pass takes the answer (systemctl reload atoll)"},
		{failed, "7m", "the daemon was not told, no: the answer holds for 7m, for a pass that starts by then (systemctl reload atoll)"},
		{nil, "7m", "no daemon runs: the answer holds for 7m, for a pass that starts by then"},
	} {
		said(t, "untold", untoldAnswer(c.err, c.window), c.want)
	}
	s := &guardSettings{files: 7, percent: value.Percent{}}
	in := s.guardInput(&catalog.GuardRead{Gone: 1000, GoneLeft: 100, Events: 20, EventsLeft: 3}, 5, 40_000)
	if in.Count != 1025 || in.CountPercent != 108 || in.Rows != 40_020 || in.Files != 7 {
		t.Errorf("%+v", in)
	}
}

func TestTheTextOfADisksChange(t *testing.T) {
	head := "disk t1, online: 2 files depend on it, 1 have no copy elsewhere, 3 operations wait on it\n  a\n"
	for _, c := range []struct {
		change string
		done   bool
		want   string
	}{
		{changeDrain, true, "marked draining: the daemon makes elsewhere what it holds\n"}, {changeFail, true, "marked failed: the daemon makes the replicas of its files elsewhere\n"},
		{changeRemove, true, "taken out of the configuration: what it holds stays on it\n"},
		{changeDrain, false, "nothing written\n"}, {changeFail, false, "nothing written\n"}, {changeRemove, false, "nothing written\n"},
	} {
		said(t, c.change, diskChangeText(&diskChangeOutput{Disk: "t1", StateWas: "online", Change: c.change, Done: c.done, Depending: 2, OnlyThere: 1, PlannedOperations: 3,
			DependingFirst: []pathItem{{Path: "a"}}}), head+c.want)
	}
	if verbOf(changeFail) != "fail" || verbOf(changeRemove) != "remove" {
		t.Error("the commands' names")
	}
	out := diskShowOutput{ID: "t1", UUID: "u", FS: "ext4", Mount: "/a", State: "online", Configured: "online", Role: "data", Copies: map[string]int64{"ok": 2}}
	tail := "\n  copies: ok 2\n  0 files depend on it, 0 have no copy elsewhere, 0 operations wait on it\n"
	said(t, "a disk", diskShowText(&out), "disk t1: ext4 u, mounted at /a, online\n  configured: online, role data"+tail)
	out.Tags, out.Domain, out.Reason = []string{"a", "b"}, ptr("d"), ptr("why")
	said(t, "a disk with all", diskShowText(&out), "disk t1: ext4 u, mounted at /a, online (why)\n  configured: online, role data, domain d, tags a, b"+tail)
	one := []string{"x"}
	for _, r := range []watch.Report{{Changed: one}, {Moved: []watch.MovedCopy{{}}}, {Absent: one}, {PathTaken: one}, {Unreadable: one}, {TooLong: one}} {
		if undecidedOn(&r) != 1 {
			t.Errorf("%+v", r)
		}
	}
	if undecidedOn(&watch.Report{New: 1, OtherMounts: one}) != 0 {
		t.Error("nothing undecided")
	}
}

func TestWhatDiffersFromTheCatalog(t *testing.T) {
	one := []pathItem{{Path: "x"}}
	for _, d := range []scanDisk{{}, {Walked: true, New: 1}, {Walked: true, Changed: one}, {Walked: true, Moved: []movedItem{{}}}, {Walked: true, Absent: one},
		{Walked: true, PathTaken: one}, {Walked: true, Unreadable: one}, {Walked: true, TooLong: one}} {
		if !differs([]scanDisk{{Walked: true}, d}) {
			t.Errorf("no difference: %+v", d)
		}
	}
	if differs([]scanDisk{{Walked: true, Files: 3, OtherMounts: one}}) {
		t.Error("a difference")
	}
	var b bytes.Buffer
	if err := printVerify(&b, &catalogVerifyOutput{}, "c.db"); err != nil {
		t.Fatal(err)
	}
	if err := printVerify(&b, &catalogVerifyOutput{Problems: []string{"bad"}}, "c.db"); err != nil {
		t.Fatal(err)
	}
	said(t, "verify", b.String(), "the catalog c.db is in order\nproblem: bad\n")
	b.Reset()
	for _, out := range []catalogRebuildOutput{{Catalog: "c"}, {Catalog: "c", Done: true}, {Catalog: "c", Done: true, SetAside: ptr("old")}} {
		if code := writeRebuild(&out, false, exitPartial, &b, &b); code != exitPartial {
			t.Errorf("exit %d", code)
		}
	}
	said(t, "rebuild", b.String(), "would set c aside, and make a new catalog from what the disks hold, reading every copy whole: --yes to do it\na new catalog at c\na new catalog at c; the old one is at old\n")
	var stderr bytes.Buffer
	if code := writeRebuild(&catalogRebuildOutput{}, false, exitOK, brokenWriter{}, &stderr); code != exitError {
		t.Errorf("a broken output: exit %d", code)
	}
	out := scanOutputFrom(&watch.Outcome{Disks: []watch.Report{{ID: "t1", Verdict: disks.Verdict{State: disks.Online}},
		{ID: "t2", Verdict: disks.Verdict{State: disks.Missing, Reason: "why", Message: "what"}, TooLong: []string{"x"}}}})
	if a, b := out.Disks[0], out.Disks[1]; a.TooLong != nil || a.Reason != nil || len(b.TooLong) != 1 || b.Reason == nil || *b.Reason != "why" || *b.Message != "what" {
		t.Errorf("%+v", out.Disks)
	}
}

func TestTheOtherTexts(t *testing.T) {
	for mode, want := range map[string]string{"strict": "spread_mode is strict: each copy of a file in another failure domain, as far as they go\n", "best_effort": ""} {
		said(t, mode, capacityText(&capacityOutput{SpreadMode: mode}), want)
	}
	said(t, "duplicates", dupesText(&dupesOutput{Unhashed: 1}), "0 groups, 0 files, 0 bytes held more than once\n1 files not hashed yet, which a full scan reads\n")
	said(t, "no duplicate", dupesText(&dupesOutput{}), "0 groups, 0 files, 0 bytes held more than once\n")
	for _, c := range []struct {
		path, under string
		want        bool
	}{{"a", "", true}, {"a", "a", true}, {"a/b", "a", true}, {"ab", "a", false}, {"b", "a", false}} {
		if atOrBelow(c.path, c.under) != c.want {
			t.Errorf("%+v", c)
		}
	}
	copies := []conflictCopyOutput{{Disk: "c"}, {Disk: "a"}, {Disk: "gone", Size: 1}, {Disk: "b"}, {Disk: "gone", Size: 2}}
	sortCopies(copies, map[string]int{"a": 1, "b": 2, "c": 3})
	order := ""
	for _, c := range copies {
		order += c.Disk + string(rune('0'+c.Size)) + " "
	}
	said(t, "copies in conflict", order, "gone1 gone2 a0 b0 c0 ")
	for text, want := range map[string]string{" ~": `" ~"`, "\x1f\x7f": `"\u001f\u007f"`, `\"`: `"\\\""`} {
		said(t, "a string of JavaScript", jsString(text), want)
	}
	units := []polkitUnit{{Disk: "t1", Unit: "a.mount"}, {Disk: "t2", Unit: "b.mount"}}
	if got := polkitRuleText("p", &polkitOutput{Units: units}); strings.Contains(got, "Left out") || !strings.Contains(got, "\"a.mount\", // t1\n\t\t\"b.mount\" // t2\n") {
		t.Errorf("%s", got)
	}
	if got := polkitRuleText("p", &polkitOutput{LeftOut: []polkitLeftOut{{Disk: "t3", Reason: "why"}}}); !strings.Contains(got, "\t// Left out: t3 (why).\n") {
		t.Errorf("%s", got)
	}
	var b bytes.Buffer
	if err := printCheck(&b, checkOutput{Problems: []checkProblem{{Message: "m"}, {Key: "k", Message: "n"}}}); err != nil {
		t.Fatal(err)
	}
	said(t, "problems", b.String(), "problem: m\nproblem: k: n\n")
	b.Reset()
	if err := printExplain(&b, explainOutput{Policy: map[string]any{"count": int64(5), "settle_ns": int64(60e9), "spread": "x"}}); err != nil {
		t.Fatal(err)
	}
	said(t, "a policy", b.String(), "no rule matches\ncount = 5 ()\nsettle = 1m ()\nspread = x ()\n")
	if got := listOrEmpty(nil); got == nil || len(got) != 0 || len(listOrEmpty([]string{"a"})) != 1 {
		t.Errorf("%v", got)
	}
}

func TestWhatTheProcessSaysOfItself(t *testing.T) {
	info := &debug.BuildInfo{}
	if versionOf(nil) != "unknown" || versionOf(info) != "unknown" {
		t.Error("a version where the build has none")
	}
	if info.Main.Version = "v1"; versionOf(info) != "v1" {
		t.Error("the build's version")
	}
	host := ""
	for _, a := range logResource() {
		if a.Key == "host.name" {
			host = a.Value.String()
		}
	}
	if host == "" {
		t.Error("the log names no host")
	}
	for _, c := range []struct {
		at   value.Listen
		want bool
	}{
		{value.Listen{IPv4: [4]byte{100, 64, 0, 1}}, true}, {value.Listen{IPv4: [4]byte{100, 127, 0, 1}}, true}, {value.Listen{IPv4: [4]byte{100, 1, 0, 1}}, false},
		{value.Listen{IPv4: [4]byte{10, 64, 0, 1}}, false}, {value.Listen{IPv4: [4]byte{10, 1, 0, 1}}, false}, {value.Listen{IPv4: [4]byte{100, 64, 0, 1}, IsIPv6: true}, false},
	} {
		if inCarrierNAT(c.at) != c.want {
			t.Errorf("%+v", c.at)
		}
	}
	if err := readObject(strings.NewReader("[]"), map[string]any{}); err == nil {
		t.Error("a list read as an object")
	}
	if err := readObject(strings.NewReader("{}"), map[string]any{}); err != nil {
		t.Error(err)
	}
	for cmdline, want := range map[string]string{"atoll\x00": "/root" + defaultConfig, "atoll\x00daemon\x00--foreground\x00": "/root" + defaultConfig, "atoll\x00--config\x00": "/root" + defaultConfig,
		"atoll\x00--config\x00a\x00": "/cwd/a", "atoll\x00--config=/a\x00daemon\x00": "/root/a", "atoll\x00--config\x00/a\x00daemon\x00": "/root/a"} {
		said(t, cmdline, daemonConfig("7", []byte(cmdline)), "/proc/7"+want)
	}
	for cmdline, want := range map[string]bool{"a\x00--config=/a\x00": false, "a\x00--config\x00": false, "a\x00--config\x00daemon\x00": false, "a\x00daemon\x00": true} {
		if runsForGood([]byte(cmdline)) != want {
			t.Errorf("%q", cmdline)
		}
	}
	if uid, ok := effectiveUID([]byte("Uid:\t1\t2")); uid != 2 || !ok {
		t.Errorf("%d, %v", uid, ok)
	}
}

func TestTheViewsProcessEndsAndIsReady(t *testing.T) {
	var stderr bytes.Buffer
	failed := errors.New("no")
	if closedWith(exitOK, nil, &stderr) != exitOK || closedWith(exitPartial, failed, &stderr) != exitPartial || stderr.Len() != 0 || closedWith(exitOK, failed, &stderr) != exitError || stderr.Len() == 0 {
		t.Errorf("%q", stderr.String())
	}
	for _, err := range []error{nil, failed} {
		var log bytes.Buffer
		told := 0
		ready := readyAfter(2, func(state string) error {
			if state == "READY=1" {
				told++
			}
			return err
		}, slog.New(slog.NewTextHandler(&log, nil)))
		if ready(); told != 0 {
			t.Error("told before every point is mounted")
		}
		if ready(); told != 1 || (log.Len() != 0) != (err != nil) {
			t.Errorf("told %d times, %q", told, log.String())
		}
	}
}

func TestTelemetrySaysOnlyWhatFailed(t *testing.T) {
	_, c := apiPool(t, "[telemetry]\nlog_format = \"text\"\n")
	var out, log bytes.Buffer
	logs := telemetry.NewLogs(&out)
	tel := telemetry.NewManager(telemetry.Options{Logs: logs, Version: "v1"})
	to := slog.New(slog.NewTextHandler(&log, nil))
	applyTelemetry(t.Context(), tel, c, to)
	stopTelemetry(tel, to)
	if log.Len() != 0 {
		t.Errorf("%s", log.String())
	}
	was := processLogs
	t.Cleanup(func() { processLogs = was })
	processLogs = telemetry.NewLogs(&out)
	path, _ := apiPool(t, "[telemetry]\nlog_format = \"text\"\n")
	if _, err := load(path); err != nil {
		t.Fatal(err)
	}
	slog.New(processLogs).InfoContext(context.Background(), "hello")
	if strings.HasPrefix(out.String(), "{") || !strings.Contains(out.String(), "hello") {
		t.Errorf("%s", out.String())
	}
}
