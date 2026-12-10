package models

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The instances of ViewNames.tla and the gate of specs.md §21.2 (the maintainer's decision 16 of 2026-12-09): an
// instance without the gate that renames folders through the view reaches what a journal the gate wrote never starts.
// It is run by hand (test/tla/run.sh --by-hand), marked so in its comments, and a twin with the gate, the same
// instance but for the gate, takes its place in the CI.

var (
	// The mark test/tla/run.sh reads: a comment line of the instance.
	byHand = regexp.MustCompile(`(?m)^\\\* by hand: `)
	// The operations of the view an instance has.
	viewActs = regexp.MustCompile(`(?m)^    ViewActs = \{([^}]*)\}$`)
)

// twinPrefix names the twin with the gate of an instance run by hand.
const twinPrefix = "Gated"

// gateInvariant is what every instance with the gate that checks invariants checks: BehindTheGate of ViewNames.tla.
const gateInvariant = "    BehindTheGate"

// instances reads every instance of the model, by its name.
func instances(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.cfg")
	if err != nil || len(files) == 0 {
		t.Fatalf("the instances: %d, %v", len(files), err)
	}
	all := map[string]string{}
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		all[strings.TrimSuffix(file, ".cfg")] = strings.ReplaceAll(string(text), "\r\n", "\n")
	}
	return all
}

// ofTheView says whether an instance checks ViewNames.tla.
func ofTheView(text string) bool {
	return strings.Contains(text, "\n\\* module: MCViewNames.tla\n")
}

// renamesFolders says whether the view of an instance renames folders.
func renamesFolders(text string) bool {
	acts := viewActs.FindStringSubmatch(text)
	return acts != nil && strings.Contains(acts[1], `"mvdir"`)
}

// bare gives an instance without its comments, and without the gate's invariant: without its section of invariants
// too when that leaves it empty, as the twin of an instance of liveness alone has the section for that invariant.
func bare(text string) string {
	var kept []string
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, `\*`) || line == gateInvariant {
			continue
		}
		if last := len(kept) - 1; last >= 0 && kept[last] == "INVARIANTS" && !strings.HasPrefix(line, "    ") {
			kept = kept[:last]
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func TestInstancesWithoutTheGateRunByHand(t *testing.T) {
	all := instances(t)
	marked := 0
	for _, name := range slices.Sorted(maps.Keys(all)) {
		text := all[name]
		reaches := ofTheView(text) && renamesFolders(text) && strings.Contains(text, "\n    Gate = FALSE\n")
		if got := byHand.MatchString(text); got != reaches {
			t.Errorf("%s.cfg: marked by hand: %v, and an instance of ViewNames.tla without the gate that renames folders: %v", name, got, reaches)
		}
		if strings.HasPrefix(name, twinPrefix) {
			if of, ok := all[strings.TrimPrefix(name, twinPrefix)]; !ok || !byHand.MatchString(of) {
				t.Errorf("%s.cfg is the twin of no instance run by hand", name)
			}
		}
		if !reaches {
			continue
		}
		marked++
		twin, ok := all[twinPrefix+name]
		if !ok {
			t.Errorf("%s.cfg runs by hand, and no %s%s.cfg runs with the gate in its place", name, twinPrefix, name)
			continue
		}
		if want := strings.Replace(bare(text), "\n    Gate = FALSE\n", "\n    Gate = TRUE\n", 1); bare(twin) != want {
			t.Errorf("%s%s.cfg is not %s.cfg with the gate:\n%s\nwant:\n%s", twinPrefix, name, name, bare(twin), want)
		}
	}
	if marked == 0 {
		t.Error("no instance runs by hand: the test reads nothing")
	}
}

func TestEveryInstanceWithTheGateChecksIt(t *testing.T) {
	all := instances(t)
	gated := 0
	for _, name := range slices.Sorted(maps.Keys(all)) {
		text := all[name]
		if !ofTheView(text) || !strings.Contains(text, "\n    Gate = TRUE\n") {
			if strings.Contains(text, gateInvariant+"\n") {
				t.Errorf("%s.cfg checks the gate's invariant without the gate", name)
			}
			continue
		}
		gated++
		if !strings.Contains(text, "\nINVARIANTS\n") || !strings.Contains(text, "\n"+gateInvariant+"\n") {
			t.Errorf("%s.cfg has the gate and does not check BehindTheGate", name)
		}
	}
	if gated == 0 {
		t.Error("no instance has the gate: the test reads nothing")
	}
}

// TestTheRunnerLeavesOutWhatRunsByHand pins the mark to what test/tla/run.sh reads.
func TestTheRunnerLeavesOutWhatRunsByHand(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "test", "tla", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `grep -q '^\\\* by hand: ' "$cfg"`) {
		t.Error(`test/tla/run.sh no longer reads the mark "\* by hand: " of an instance`)
	}
}
