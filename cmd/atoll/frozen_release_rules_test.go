package main

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// The rules a release's file is compared by (frozen_release_test.go), each on a change it must refuse and on the
// changes beside it that keep the contract: the head passing against v0.1.0.json says nothing of a rule that refuses
// nothing.
func TestTheRulesOfAReleasesFileOnLimits(t *testing.T) {
	type change struct {
		name     string
		was, now limits
		// input and output say whether the configuration, then an output, may change so.
		input, output bool
	}
	changes := []change{
		{"the same", limits{"minimum": {"1"}, "maximum": {"9"}, "pattern": {`"^a$"`}, "default": {"4"}},
			limits{"minimum": {"1"}, "maximum": {"9"}, "pattern": {`"^a$"`}, "default": {"4"}}, true, true},
		{"no limit at all", limits{}, limits{}, true, true},
		{"the place gone, which had no limit", limits{}, nil, true, true},

		{"a default changed", limits{"default": {"4"}}, limits{"default": {"5"}}, false, false},
		{"a default gone", limits{"default": {"4"}}, limits{}, false, false},
		{"a default written where none was", limits{}, limits{"default": {"4"}}, true, true},
		{"a default of another type", limits{"default": {"4"}}, limits{"default": {`"4"`}}, false, false},

		{"a pattern changed", limits{"pattern": {`"^a$"`}}, limits{"pattern": {`"^b$"`}}, false, false},
		{"a pattern gone", limits{"pattern": {`"^a$"`}}, limits{}, true, false},
		{"a pattern where none was", limits{}, limits{"pattern": {`"^a$"`}}, false, true},
		{"a second pattern", limits{"pattern": {`"^a$"`}}, limits{"pattern": {`"^a$"`, `"^b$"`}}, false, false},
		{"one of two patterns gone", limits{"pattern": {`"^a$"`, `"^b$"`}}, limits{"pattern": {`"^a$"`}}, false, false},

		{"a bound that is no number", limits{"minimum": {`"one"`}}, limits{"minimum": {"1"}}, false, false},
		{"a bound of now that is no number", limits{"minimum": {"1"}}, limits{"minimum": {`"one"`}}, false, false},
	}
	// Each word that bounds from below, then from above: tighter, looser, gone, new, and several written at a place.
	for _, word := range lowerWords {
		changes = append(changes,
			change{word + " raised", limits{word: {"1"}}, limits{word: {"2"}}, false, true},
			change{word + " lowered", limits{word: {"1"}}, limits{word: {"0"}}, true, false},
			change{word + " lowered below zero", limits{word: {"1"}}, limits{word: {"-1.5"}}, true, false},
			change{word + " gone", limits{word: {"1"}}, limits{}, true, false},
			change{word + " where none was", limits{}, limits{word: {"1"}}, false, true},
			change{word + " the tighter of two raised", limits{word: {"1", "5"}}, limits{word: {"1", "7"}}, true, true},
			change{word + " the looser of two raised", limits{word: {"1", "5"}}, limits{word: {"2", "5"}}, false, true},
			change{word + " the looser of two lowered", limits{word: {"1", "5"}}, limits{word: {"0", "5"}}, true, false},
			change{word + " compared as numbers", limits{word: {"9"}}, limits{word: {"10"}}, false, true},
		)
	}
	for _, word := range upperWords {
		changes = append(changes,
			change{word + " lowered", limits{word: {"5"}}, limits{word: {"4"}}, false, true},
			change{word + " raised", limits{word: {"5"}}, limits{word: {"6"}}, true, false},
			change{word + " gone", limits{word: {"5"}}, limits{}, true, false},
			change{word + " where none was", limits{}, limits{word: {"5"}}, false, true},
			change{word + " the tighter of two lowered", limits{word: {"1", "5"}}, limits{word: {"0", "5"}}, true, true},
			change{word + " the looser of two lowered", limits{word: {"1", "5"}}, limits{word: {"1", "4"}}, false, true},
			change{word + " the looser of two raised", limits{word: {"1", "5"}}, limits{word: {"1", "6"}}, true, false},
			change{word + " compared as numbers", limits{word: {"10"}}, limits{word: {"9"}}, false, true},
		)
	}
	for _, c := range changes {
		was := map[string]limits{"a.place": c.was}
		now := map[string]limits{}
		if c.now != nil {
			now["a.place"] = c.now
		}
		for _, input := range []bool{true, false} {
			may, kind := c.output, "an output"
			if input {
				may, kind = c.input, "the configuration"
			}
			got := limitProblems("doc", was, now, input)
			if (len(got) == 0) != may {
				t.Errorf("%s, in %s: %q; may change so: %v", c.name, kind, got, may)
			}
			for _, problem := range got {
				if !strings.HasPrefix(problem, `doc: "a.place": `) {
					t.Errorf("%s: the problem names no place: %q", c.name, problem)
				}
			}
		}
	}
	// A place of now that the release had not is not the release's to judge, and the problems come in the places' order.
	got := limitProblems("doc", map[string]limits{"b": {"default": {"1"}}, "a": {"default": {"1"}}},
		map[string]limits{"a": {"default": {"2"}}, "b": {"default": {"2"}}, "new": {"minimum": {"9"}, "pattern": {`"x"`}}}, true)
	if len(got) != 2 || !strings.HasPrefix(got[0], `doc: "a": `) || !strings.HasPrefix(got[1], `doc: "b": `) {
		t.Errorf("two places changed and one new: %q", got)
	}
}

func TestTheRulesOfAReleasesFileOnTheRest(t *testing.T) {
	gauge := metricPin{Type: "gauge", Labels: []string{"disk", "state"}, OTelName: "atoll.x", Unit: "{item}"}
	with := func(change func(m *metricPin)) map[string]metricPin {
		m := gauge
		m.Labels = slices.Clone(gauge.Labels)
		change(&m)
		return map[string]metricPin{"atoll_x": m, "atoll_new": gauge}
	}
	metrics := map[string]map[string]metricPin{
		"":              with(func(*metricPin) {}),
		"type":          with(func(m *metricPin) { m.Type = "counter" }),
		"labels' order": with(func(m *metricPin) { slices.Reverse(m.Labels) }),
		"a label more":  with(func(m *metricPin) { m.Labels = append(m.Labels, "kind") }),
		"a label less":  with(func(m *metricPin) { m.Labels = m.Labels[:1] }),
		"otel name":     with(func(m *metricPin) { m.OTelName = "atoll.y" }),
		"unit":          with(func(m *metricPin) { m.Unit = "By" }),
		"gone":          {"atoll_new": gauge},
	}
	for _, name := range slices.Sorted(maps.Keys(metrics)) {
		got := metricProblems(map[string]metricPin{"atoll_x": gauge}, metrics[name])
		if (len(got) == 0) != (name == "") || (len(got) > 0 && !strings.Contains(got[0], "atoll_x")) {
			t.Errorf("a metric's %s changed: %q", name, got)
		}
	}

	flagsWas := map[string]map[string]string{"scan": {"--disk": "value", "--json": ""}, "mount": {}}
	flags := map[string]map[string]map[string]string{
		"":                       {"scan": {"--disk": "value", "--json": "", "--new": ""}, "mount": {}, "new": {"--x": ""}},
		"a command gone":         {"scan": {"--disk": "value", "--json": ""}},
		"a flag gone":            {"scan": {"--disk": "value"}, "mount": {}},
		"a value where none was": {"scan": {"--disk": "value", "--json": "value"}, "mount": {}},
		"no value where one was": {"scan": {"--disk": "", "--json": ""}, "mount": {}},
	}
	for _, name := range slices.Sorted(maps.Keys(flags)) {
		if got := flagProblems(flagsWas, flags[name]); (len(got) == 0) != (name == "") || len(got) > 1 {
			t.Errorf("flags, %s: %q", name, got)
		}
	}

	listsWas := map[string][]string{"copies.state": {"ok", "stale"}}
	lists := map[string]map[string][]string{
		"":              {"copies.state": {"new", "ok", "stale"}, "new.list": {"a"}},
		"a value gone":  {"copies.state": {"ok"}},
		"the list gone": {"new.list": {"a"}},
	}
	for _, name := range slices.Sorted(maps.Keys(lists)) {
		if got := listProblems(listsWas, lists[name]); (len(got) == 0) != (name == "") || len(got) > 1 {
			t.Errorf("lists, %s: %q", name, got)
		}
	}

	// All of them together, in one release's file against now.
	was := &released{Metrics: map[string]metricPin{"atoll_x": gauge}, Flags: flagsWas, Lists: listsWas}
	was.Limits.Configuration = map[string]limits{"k": {"minimum": {"1"}}}
	was.Limits.Outputs = map[string]map[string]limits{"o.schema.json": {"f": {"minimum": {"1"}}}, "gone.schema.json": {"f": {"minimum": {"1"}}}}
	now := &released{Metrics: metrics["unit"], Flags: flags["a flag gone"], Lists: lists["a value gone"]}
	now.Limits.Configuration = map[string]limits{"k": {"minimum": {"2"}}}
	now.Limits.Outputs = map[string]map[string]limits{"o.schema.json": {"f": {"minimum": {"0"}}}}
	got := releaseProblems(was, now)
	want := []string{`configuration: "k": `, `gone.schema.json: "f": `, `o.schema.json: "f": `, "metrics: atoll_x ", `flags: "scan" no longer has --json`, "lists: copies.state lost values"}
	if len(got) != len(want) {
		t.Fatalf("every contract changed: %q", got)
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("problem %d is %q, want it to begin %q", i, got[i], want[i])
		}
	}
	if got := releaseProblems(was, was); len(got) != 0 {
		t.Errorf("a release against itself: %q", got)
	}
}

// limitsOf reads each word it pins wherever a schema writes it for a place: in the place's own schema, in one it refers
// to, and in each of its alternatives, a value written twice kept once.
func TestLimitsOf(t *testing.T) {
	var doc map[string]any
	text := `{"$defs": {"count": {"type": "integer", "minimum": 0, "maximum": 9}},
		"type": "object", "properties": {
			"a": {"$ref": "#/$defs/count", "default": 4},
			"b": {"anyOf": [{"type": "string", "pattern": "^x$", "minLength": 1, "maxLength": 8}, {"type": "string", "pattern": "^y$", "minLength": 1}]},
			"c": {"type": "array", "minItems": 1, "maxItems": 3, "items": {"type": "number", "exclusiveMinimum": 0, "exclusiveMaximum": 1.5}},
			"d": {"type": "string", "description": "no limit", "enum": ["x"]}}}`
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	want := map[string]limits{
		"a":   {"default": {"4"}, "minimum": {"0"}, "maximum": {"9"}},
		"b":   {"pattern": {`"^x$"`, `"^y$"`}, "minLength": {"1"}, "maxLength": {"8"}},
		"c":   {"minItems": {"1"}, "maxItems": {"3"}},
		"c[]": {"exclusiveMinimum": {"0"}, "exclusiveMaximum": {"1.5"}},
	}
	got := limitsOf(doc)
	if len(got) != len(want) {
		t.Errorf("the places with a limit: %v", slices.Sorted(maps.Keys(got)))
	}
	for place, w := range want {
		if !maps.EqualFunc(got[place], w, func(a, b []string) bool { return slices.Equal(a, b) }) {
			t.Errorf("%s: %v, want %v", place, got[place], w)
		}
	}
	if len(limitWords) != 10 {
		t.Errorf("%d words are pinned: %v", len(limitWords), limitWords)
	}
}

// A problem the maintainer judged is let through, word for word, and one judged that nothing says any more is seen as
// such.
func TestUnjudged(t *testing.T) {
	judged := map[string]string{"a: changed": "kept, 2026-12-10", "gone: changed": "kept, 2026-12-10"}
	seen := map[string]bool{}
	got := unjudged([]string{"a: changed", "b: changed", "a: changed more"}, judged, seen)
	if !slices.Equal(got, []string{"b: changed", "a: changed more"}) || len(seen) != 1 || !seen["a: changed"] {
		t.Errorf("left %q, seen %v", got, seen)
	}
	if got := unjudged(nil, judged, seen); got != nil {
		t.Errorf("no problem: %q", got)
	}
}

func TestReadSynopsis(t *testing.T) {
	for _, c := range []struct {
		line, command string
		required      []string
		flags         map[string]string
	}{
		{"atoll mount [<point>]", "mount", nil, map[string]string{}},
		{"atoll scan [--disk <id>] [--full] [--json]", "scan", nil, map[string]string{"--disk": "x", "--full": "", "--json": ""}},
		{"atoll disk add <mount point> [--id <id>] [--tags <tag>,...] [--dry-run]", "disk add", []string{"/x"},
			map[string]string{"--id": "x", "--tags": "x", "--dry-run": ""}},
		{"atoll disk replace <id> --with <mount point> [--id <id>] [--json]", "disk replace", []string{"x", "--with", "/x"},
			map[string]string{"--with": "/x", "--id": "x", "--json": ""}},
		{"atoll replicate <path> [--now | --force] [--dry-run]", "replicate", []string{"x"}, map[string]string{"--now": "", "--force": "", "--dry-run": ""}},
		{"atoll repair <path> [--mode chunk|file] [--yes]", "repair", []string{"x"}, map[string]string{"--mode": "chunk", "--yes": ""}},
		{"atoll daemon --until-idle [--dry-run] [--json]", "daemon", []string{"--until-idle"}, map[string]string{"--until-idle": "", "--dry-run": "", "--json": ""}},
		{"atoll init [--pool-id <id> --view-mount <path> [--catalog <path>]] [--json]", "init", nil,
			map[string]string{"--pool-id": "x", "--view-mount": "x", "--catalog": "x", "--json": ""}},
		{"atoll guard confirm --disk <id> [--kind deletions|modifications]", "guard confirm", []string{"--disk", "x"},
			map[string]string{"--disk": "x", "--kind": "deletions"}},
	} {
		got := readSynopsis(c.line)
		if got.command != c.command || !slices.Equal(got.required, c.required) || !maps.Equal(got.flags, c.flags) {
			t.Errorf("%s: the command %q, required %q, flags %v", c.line, got.command, got.required, got.flags)
		}
	}
	// Every line of the help is read whole: its command is one the help lists, and no flag is left a value's stand-in.
	for _, h := range commandHelps() {
		for _, line := range h.synopsis {
			s := readSynopsis(line)
			if s.command != h.name && !strings.HasPrefix(s.command, h.name+" ") {
				t.Errorf("%s: read as the command %q", line, s.command)
			}
			if n := strings.Count(line, "--"); n != len(s.flags) {
				t.Errorf("%s: %d flags read of %d", line, len(s.flags), n)
			}
		}
	}
}

// The kinds of events are among the closed lists a release's file pins, as the code's list holds them (specs.md §9,
// §29.3; the maintainer, 2026-12-10), though no CHECK of the schema holds them: a kind added keeps a release's file,
// and a kind taken out does not.
func TestAReleasePinsTheKindsOfEvents(t *testing.T) {
	now := listsOf(t)
	kinds := catalog.EventKinds()
	if len(kinds) < 28 || !slices.Equal(now[eventKindsList], kinds) {
		t.Fatalf("the lists hold %q of the kinds %q", now[eventKindsList], kinds)
	}
	if len(now["events.level"]) != 3 || len(now["ops.kind"]) == 0 {
		t.Errorf("the lists of the schema: %q", now)
	}
	was := map[string][]string{eventKindsList: kinds}
	more := map[string][]string{eventKindsList: append(slices.Clone(kinds), "zz-new")}
	if got := listProblems(was, more); len(got) != 0 {
		t.Errorf("a kind added: %q", got)
	}
	for i, gone := range kinds {
		less := map[string][]string{eventKindsList: slices.Delete(slices.Clone(kinds), i, i+1)}
		if got := listProblems(was, less); len(got) != 1 || !strings.Contains(got[0], "events.kind lost values") {
			t.Errorf("%s taken out: %q", gone, got)
		}
	}
}
