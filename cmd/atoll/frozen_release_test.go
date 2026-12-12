package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// What each release shipped of the contracts (specs.md §29.3; the maintainer, 2026-12-09), as a file of
// conformance/frozen/ named after it pins it: v0.1.0.json for v0.1.0. It holds what v1.json holds, read at the
// release, the migrations the release shipped among it, and what v1.json's comparison leaves out: the limits the
// schemas put on a value (its pattern, its bounds, its default), the metrics, the commands with their flags, and the
// closed lists of the catalog: those of its schema, and the kinds of events, which the code's list holds.
//
// A file is written once, from the release's own tree, and never again: ATOLL_FREEZE_RELEASE=<tag> writes it, with
// ATOLL_FREEZE_COMMIT=<commit>, and refuses when it is there.
const releaseFolder = "../../conformance/frozen"

// released is what a release shipped of the contracts.
type released struct {
	Release string `json:"release"`
	Commit  string `json:"commit"`
	// Contracts is what v1.json pins of format version 1, as the release held it.
	Contracts frozen         `json:"contracts"`
	Limits    releasedLimits `json:"limits"`
	// Metrics is each metric of api/metrics.json, by its name.
	Metrics map[string]metricPin `json:"metrics"`
	// Flags is each command, a subcommand after its name, with its flags: "value" for one that takes a value, "" for
	// one that takes none. The empty command is atoll itself.
	Flags map[string]map[string]string `json:"flags"`
	// Lists is each closed list of the catalog, "<table>.<column>", with its values: those a CHECK of its schema holds,
	// and events.kind, which the code's list holds (specs.md §9).
	Lists map[string][]string `json:"lists"`
}

type releasedLimits struct {
	Configuration map[string]limits            `json:"configuration"`
	Outputs       map[string]map[string]limits `json:"outputs"`
}

// limits is what a schema says of the values of one place beyond their types: for each word of limitWords written
// there, by any schema that describes the place, the values written, each as its JSON text.
type limits map[string][]string

// limitWords are the words of JSON Schema whose values a release's file pins, in two kinds beside the pattern and the
// default: those that bound a value from below, and those that bound it from above.
var (
	lowerWords = []string{"exclusiveMinimum", "minItems", "minLength", "minimum"}
	upperWords = []string{"exclusiveMaximum", "maxItems", "maxLength", "maximum"}
	limitWords = slices.Concat([]string{"default", "pattern"}, lowerWords, upperWords)
)

// limitsOf gives the limits of each place a JSON schema describes.
func limitsOf(doc map[string]any) map[string]limits {
	out := map[string]limits{}
	walkSchema(doc, func(path string, node map[string]any, _ bool) {
		for _, word := range limitWords {
			v, ok := node[word]
			if !ok {
				continue
			}
			text, _ := json.Marshal(v)
			if out[path] == nil {
				out[path] = limits{}
			}
			out[path][word] = appendNew(out[path][word], string(text))
		}
	})
	for _, l := range out {
		for word := range l {
			sort.Strings(l[word])
		}
	}
	return out
}

// loosest gives the bound that takes the most of those written at a place: the least of the lower ones, the greatest
// of the upper ones. A place that several schemas describe takes what any of them takes.
func loosest(values []string, lower bool) (float64, error) {
	var out float64
	for i, text := range values {
		v, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return 0, fmt.Errorf("a bound that is no number: %s", text)
		}
		if i == 0 || (lower && v < out) || (!lower && v > out) {
			out = v
		}
	}
	return out, nil
}

// limitProblems says what the limits of a document's places no longer keep of a release's. The configuration is an
// input: a value it took is still taken, so a bound may go or loosen and a pattern may go, never the other way, and a
// default stays. An output keeps what its readers were told: a bound stays or tightens, and a pattern stays. A place
// that is gone is the shapes' to say (keeps).
func limitProblems(doc string, was, now map[string]limits, input bool) []string {
	var out []string
	say := func(place, format string, args ...any) {
		out = append(out, fmt.Sprintf("%s: %q: ", doc, place)+fmt.Sprintf(format, args...))
	}
	for _, place := range slices.Sorted(maps.Keys(was)) {
		w, n := was[place], now[place]
		if len(w["default"]) > 0 && !slices.Equal(w["default"], n["default"]) {
			say(place, "its default is %v, was %v", n["default"], w["default"])
		}
		switch wp, np := w["pattern"], n["pattern"]; {
		case input && len(np) > 0 && !slices.Equal(wp, np):
			say(place, "takes the pattern %v, took %v", np, wp)
		case !input && len(wp) > 0 && !slices.Equal(wp, np):
			say(place, "gives the pattern %v, gave %v", np, wp)
		}
		for _, lower := range []bool{true, false} {
			words := upperWords
			if lower {
				words = lowerWords
			}
			for _, word := range words {
				wb, nb := w[word], n[word]
				// For an input the bound of now must take all the old one took; for an output it is the other way.
				narrow, wide := nb, wb
				if !input {
					narrow, wide = wb, nb
				}
				if len(narrow) == 0 {
					continue
				}
				if len(wide) == 0 {
					say(place, "%s is %v, was %v", word, nb, wb)
					continue
				}
				a, errA := loosest(narrow, lower)
				b, errB := loosest(wide, lower)
				switch {
				case errA != nil:
					say(place, "%s: %v", word, errA)
				case errB != nil:
					say(place, "%s: %v", word, errB)
				case (lower && a > b) || (!lower && a < b):
					// The narrow side takes something the wide side does not.
					say(place, "%s is %v, was %v", word, nb, wb)
				}
			}
		}
	}
	return out
}

// metricPin is what api/metrics.json says of a metric besides its help.
type metricPin struct {
	Type     string   `json:"type"`
	Labels   []string `json:"labels"`
	OTelName string   `json:"otel_name"`
	Unit     string   `json:"unit"`
}

func metricsOf(t *testing.T) map[string]metricPin {
	t.Helper()
	data, err := os.ReadFile("../../api/metrics.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Metrics []struct {
			Name string `json:"name"`
			metricPin
		} `json:"metrics"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("api/metrics.json: %v", err)
	}
	out := map[string]metricPin{}
	for _, m := range doc.Metrics {
		if m.Labels == nil {
			m.Labels = []string{}
		}
		out[m.Name] = m.metricPin
	}
	return out
}

// metricProblems says which metrics of a release no longer are what they were: each keeps its name, its type, its
// labels in their order, its OpenTelemetry name and its unit (specs.md §29.3).
func metricProblems(was, now map[string]metricPin) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(was)) {
		w := was[name]
		n, ok := now[name]
		if !ok {
			out = append(out, fmt.Sprintf("metrics: %s went", name))
			continue
		}
		if w.Type != n.Type || !slices.Equal(w.Labels, n.Labels) || w.OTelName != n.OTelName || w.Unit != n.Unit {
			out = append(out, fmt.Sprintf("metrics: %s is %+v, was %+v", name, n, w))
		}
	}
	return out
}

// synopsis is what a line of a command's synopsis says (commandHelps): the command, a subcommand after its name; what
// the line cannot go without, as arguments that stand for it; and each flag, with a value that stands for the one it
// takes, or "" for a flag that takes none.
type synopsis struct {
	command  string
	required []string
	flags    map[string]string
}

// readSynopsis reads a line of a synopsis: "atoll", the command's words, then arguments, those in brackets optional. A
// flag takes a value when a placeholder or a word follows it; a|b stands for one of them.
func readSynopsis(line string) synopsis {
	type token struct {
		text  string
		depth int
	}
	var tokens []token
	depth := 0
	for i := 0; i < len(line); {
		switch c := line[i]; {
		case c == ' ':
			i++
		case c == '[':
			depth++
			i++
		case c == ']':
			depth--
			i++
		case c == '<' && strings.IndexByte(line[i:], '>') > 0:
			end := i + strings.IndexByte(line[i:], '>') + 1
			tokens = append(tokens, token{line[i:end], depth})
			i = end
		default:
			end := i + 1
			for end < len(line) && !strings.ContainsRune(" []<", rune(line[end])) {
				end++
			}
			tokens = append(tokens, token{line[i:end], depth})
			i = end
		}
	}
	s := synopsis{flags: map[string]string{}}
	at := 1
	var words []string
	for ; at < len(tokens) && tokens[at].depth == 0 && !strings.ContainsAny(tokens[at].text[:1], "-<"); at++ {
		words = append(words, tokens[at].text)
	}
	s.command = strings.Join(words, " ")
	// What stands for a placeholder: a mount point is an absolute path, and an operation a number.
	valueOf := func(text string) string {
		switch {
		case text == "<mount point>":
			return "/x"
		case text == "<n>":
			return "1"
		case strings.HasPrefix(text, "<"):
			return "x"
		}
		first, _, _ := strings.Cut(text, "|")
		return first
	}
	for ; at < len(tokens); at++ {
		tok := tokens[at]
		switch {
		case strings.HasPrefix(tok.text, "--"):
			value := ""
			if at+1 < len(tokens) && !strings.ContainsAny(tokens[at+1].text[:1], "-|,") {
				at++
				value = valueOf(tokens[at].text)
			}
			s.flags[tok.text] = value
			if tok.depth == 0 {
				s.required = append(s.required, tok.text)
				if value != "" {
					s.required = append(s.required, value)
				}
			}
		case strings.HasPrefix(tok.text, "<") && tok.depth == 0:
			s.required = append(s.required, valueOf(tok.text))
		}
	}
	return s
}

// globalFlags are atoll's own, which no command's synopsis has (specs.md §25).
var globalFlags = map[string]string{"--config": "value", "--help": "", "--version": ""}

// synopses gives each line of each command's synopsis, read.
func synopses() []synopsis {
	var out []synopsis
	for _, h := range commandHelps() {
		for _, line := range h.synopsis {
			out = append(out, readSynopsis(line))
		}
	}
	return out
}

// flagsOf gives each command with its flags, as the synopses write them: "value" for one that takes a value.
func flagsOf() map[string]map[string]string {
	out := map[string]map[string]string{"": globalFlags}
	for _, s := range synopses() {
		if out[s.command] == nil {
			out[s.command] = map[string]string{}
		}
		for flag, value := range s.flags {
			if value != "" {
				value = "value"
			}
			out[s.command][flag] = value
		}
	}
	return out
}

// flagProblems says which commands and flags of a release the synopses no longer have, or have with a value where they
// had none, or the other way (specs.md §29.3: each command and flag stays).
func flagProblems(was, now map[string]map[string]string) []string {
	var out []string
	for _, command := range slices.Sorted(maps.Keys(was)) {
		flags, ok := now[command]
		if !ok {
			out = append(out, fmt.Sprintf("flags: the command %q went", command))
			continue
		}
		for _, flag := range slices.Sorted(maps.Keys(was[command])) {
			switch value, ok := flags[flag]; {
			case !ok:
				out = append(out, fmt.Sprintf("flags: %q no longer has %s", command, flag))
			case value != was[command][flag]:
				out = append(out, fmt.Sprintf("flags: %s of %q takes %q, took %q", flag, command, value, was[command][flag]))
			}
		}
	}
	return out
}

// eventKindsList is the name the kinds of events have among the closed lists: no CHECK of the schema holds them.
const eventKindsList = "events.kind"

// closedList is a column of the catalog's schema that takes the values of a list alone.
var closedList = regexp.MustCompile(`CHECK\s*\(\s*([a-z_]+)\s+IN\s*\(([^)]*)\)`)

// listsOf gives each closed list of the catalog: those of its schema, as a catalog made now holds it, every migration
// applied, and the kinds of events, as the code's list holds them.
func listsOf(t *testing.T) map[string][]string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "catalog.db")
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(t.Context(), "SELECT name, sql FROM sqlite_master WHERE type = 'table' AND sql IS NOT NULL ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]string{}
	for rows.Next() {
		var table, text string
		if err := rows.Scan(&table, &text); err != nil {
			t.Fatal(err)
		}
		for _, m := range closedList.FindAllStringSubmatch(text, -1) {
			key := table + "." + m[1]
			for _, v := range strings.Split(m[2], ",") {
				out[key] = appendNew(out[key], strings.Trim(strings.TrimSpace(v), "'"))
			}
			sort.Strings(out[key])
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	out[eventKindsList] = catalog.EventKinds()
	return out
}

// listProblems says which closed lists of a release the schema no longer has, and which values they lost: a value
// may be added, none goes (specs.md §29.3).
func listProblems(was, now map[string][]string) []string {
	var out []string
	for _, key := range slices.Sorted(maps.Keys(was)) {
		switch values, ok := now[key]; {
		case !ok:
			out = append(out, fmt.Sprintf("lists: %s is no longer a closed list", key))
		case !subset(was[key], values):
			out = append(out, fmt.Sprintf("lists: %s lost values: %v, had %v", key, values, was[key]))
		}
	}
	return out
}

// releasedNow reads every contract a release's file pins, as it is now.
func releasedNow(t *testing.T) *released {
	t.Helper()
	r := &released{Contracts: *current(t), Metrics: metricsOf(t), Flags: flagsOf(), Lists: listsOf(t)}
	r.Limits.Configuration = limitsOf(readSchema(t, "../../schema/config.schema.json"))
	r.Limits.Outputs = map[string]map[string]limits{}
	outputs, err := filepath.Glob("../../api/schemas/*.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range outputs {
		r.Limits.Outputs[filepath.Base(o)] = limitsOf(readSchema(t, o))
	}
	return r
}

// judged lists the changes the maintainer judged to keep a release's contract though the rules here cannot tell: the
// problem, word for word, and his decision with its date. A release's file is never written again to let one through.
var judged = map[string]string{}

// releaseProblems says what the contracts of now no longer keep of a release's, beyond what keepsFrozen checks.
func releaseProblems(was, now *released) []string {
	out := limitProblems("configuration", was.Limits.Configuration, now.Limits.Configuration, true)
	for _, name := range slices.Sorted(maps.Keys(was.Limits.Outputs)) {
		out = append(out, limitProblems(name, was.Limits.Outputs[name], now.Limits.Outputs[name], false)...)
	}
	out = append(out, metricProblems(was.Metrics, now.Metrics)...)
	out = append(out, flagProblems(was.Flags, now.Flags)...)
	return append(out, listProblems(was.Lists, now.Lists)...)
}

// TestContractsKeepWhatEachReleaseShipped: what each file of conformance/frozen/ named after a release pins still
// holds (specs.md §29.3), and each command still knows each flag the release gave it.
func TestContractsKeepWhatEachReleaseShipped(t *testing.T) {
	now := releasedNow(t)
	if release := os.Getenv("ATOLL_FREEZE_RELEASE"); release != "" {
		file := filepath.Join(releaseFolder, release+".json")
		if _, err := os.Stat(file); err == nil {
			t.Fatalf("%s is there: what a release shipped is written once", file)
		}
		now.Release, now.Commit = release, os.Getenv("ATOLL_FREEZE_COMMIT")
		data, err := json.MarshalIndent(now, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(releaseFolder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Skip("written")
	}
	files, err := filepath.Glob(filepath.Join(releaseFolder, "v*.*.*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no release is pinned in %s: %v", releaseFolder, err)
	}
	seen := map[string]bool{}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var was released
			if err := json.Unmarshal(data, &was); err != nil {
				t.Fatal(err)
			}
			if was.Release+".json" != filepath.Base(file) || len(was.Commit) != 40 {
				t.Errorf("the file names the release %q at the commit %q", was.Release, was.Commit)
			}
			if len(was.Contracts.Migrations) == 0 || len(was.Limits.Configuration) == 0 || len(was.Limits.Outputs) == 0 ||
				len(was.Metrics) == 0 || len(was.Flags) == 0 || len(was.Lists) == 0 {
				t.Fatal("the file pins nothing of a contract")
			}
			keepsFrozen(t, &was.Contracts, &now.Contracts)
			for _, problem := range unjudged(releaseProblems(&was, now), judged, seen) {
				t.Error(problem)
			}
			knowsFlags(t, was.Flags)
		})
	}
	for _, problem := range slices.Sorted(maps.Keys(judged)) {
		if !seen[problem] {
			t.Errorf("judged, and no release's file says it any more: %s", problem)
		}
	}
}

// unjudged gives the problems that no judgment lets through, and records in seen those one does.
func unjudged(problems []string, judged map[string]string, seen map[string]bool) []string {
	var out []string
	for _, problem := range problems {
		if _, ok := judged[problem]; ok {
			seen[problem] = true
			continue
		}
		out = append(out, problem)
	}
	return out
}

// knowsFlags checks, by running each command, that it still knows each flag a release gave it: what the synopsis says
// is the help's word, and the command's own reading of its arguments is what a script meets. A command given a flag it
// does not know says "unknown argument", which the same line with a flag no command has must say, or the question
// asks nothing. The configuration named is not there: nothing runs past the arguments.
func knowsFlags(t *testing.T, was map[string]map[string]string) {
	t.Helper()
	ask := func(s *synopsis, more ...string) (int, string) {
		args := []string{"--config", filepath.Join(t.TempDir(), "atoll.toml")}
		args = append(append(append(args, strings.Fields(s.command)...), s.required...), more...)
		var stdout, stderr bytes.Buffer
		code := run(args, &stdout, &stderr)
		return code, stderr.String()
	}
	lines := synopses()
	const none = "--no-such-flag"
	for i := range lines {
		s := &lines[i]
		if code, said := ask(s, none); code != exitUsage || !strings.Contains(said, "unknown argument "+strconv.Quote(none)) {
			t.Errorf("atoll %s %s: exit %d, %q; want a usage error that names the argument", s.command, none, code, said)
		}
	}
	for _, command := range slices.Sorted(maps.Keys(was)) {
		if command == "" {
			continue
		}
		for _, flag := range slices.Sorted(maps.Keys(was[command])) {
			at := slices.IndexFunc(lines, func(s synopsis) bool {
				_, ok := s.flags[flag]
				return s.command == command && ok
			})
			if at < 0 {
				continue // flagProblems says it
			}
			s := &lines[at]
			var more []string
			if !slices.Contains(s.required, flag) {
				more = append(more, flag)
				if s.flags[flag] != "" {
					more = append(more, s.flags[flag])
				}
			}
			if _, said := ask(s, more...); strings.Contains(said, "unknown argument "+strconv.Quote(flag)) {
				t.Errorf("atoll %s does not know %s, which its synopsis gives: %q", command, flag, said)
			}
		}
	}
	// atoll's own flags.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, &stdout, &stderr); code != exitOK || !strings.HasPrefix(stdout.String(), "atoll ") {
		t.Errorf("atoll --version: exit %d, %q", code, stdout.String())
	}
	stdout.Reset()
	if code := run([]string{"--help"}, &stdout, &stderr); code != exitOK || !strings.Contains(stdout.String(), "atoll [--config <path>] <command>") {
		t.Errorf("atoll --help: exit %d, %q", code, stdout.String())
	}
	if code := run([]string{"--config", filepath.Join(t.TempDir(), "atoll.toml"), "status"}, &stdout, &stderr); code != exitError {
		t.Errorf("atoll --config <a file that is not there> status: exit %d, want %d", code, exitError)
	}
}
