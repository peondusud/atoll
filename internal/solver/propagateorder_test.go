package solver

import (
	"slices"
	"testing"
)

func TestOnlyADeletionOfTheViewPutsAFileFirst(t *testing.T) {
	files := []PropFile{
		{Path: "direct", Copies: []PropCopy{{Verdict: VerdictGone, ViewGoneOp: 1}}},
		{Path: "moved", Copies: []PropCopy{{Verdict: VerdictMoved, ThroughView: true, ViewGoneOp: 2}}},
		{Path: "unknown", Copies: []PropCopy{{Verdict: VerdictGone, ThroughView: true}}},
		{Path: "late", Copies: []PropCopy{{Verdict: VerdictGone, ThroughView: true, ViewGoneOp: 7}}},
		{Path: "early", Copies: []PropCopy{{Verdict: VerdictGone, ThroughView: true, ViewGoneOp: 9}, {Verdict: VerdictGone, ThroughView: true, ViewGoneOp: 5}}},
	}
	if got := inDeletionOrder(files, true); !slices.Equal(got, []int{4, 3, 0, 1, 2}) {
		t.Errorf("the deletions: %v", got)
	}
	if got := inDeletionOrder(files, false); !slices.Equal(got, []int{0, 1, 2, 3, 4}) {
		t.Errorf("the others: %v", got)
	}
}

func TestAFilePresentedAtItsOwnNameDidNotGoWithItsDisks(t *testing.T) {
	lost := []PropCopy{{Disk: "t1", Verdict: VerdictMoved, Target: "b", DiskLost: true, ViewMoved: true}}
	for _, c := range []struct {
		view string
		want bool
	}{{"b", true}, {"a", false}, {"", false}} {
		if got := wentWithDisks(&PropFile{Path: "a", ViewPath: c.view, Copies: lost}); got != c.want {
			t.Errorf("presented at %q: %v", c.view, got)
		}
	}
}

func TestAFileIsWhereACopyOfItMoved(t *testing.T) {
	f := &PropFile{Path: "a", Copies: []PropCopy{{Disk: "t1", Verdict: VerdictMoved, Target: "b", Due: true}, {Disk: "t2", Verdict: VerdictThere, Target: "c"}}}
	for name, want := range map[string]bool{"b": true, "c": false, "a": false} {
		if got := isAt(f, name); got != want {
			t.Errorf("at %s: %v", name, got)
		}
	}
}

func TestANameTheViewPresentsAnotherFileAtLeavesTheNextNamesTheirRivals(t *testing.T) {
	moved := func(path, disk, target string) PropFile {
		return PropFile{Path: path, State: StateOK, Copies: []PropCopy{{Disk: disk, Verdict: VerdictMoved, Target: target, Due: true}}}
	}
	files := []PropFile{
		{Path: "0", State: StateOK, ViewPath: "a", Copies: []PropCopy{{Disk: "t3", Verdict: VerdictThere}}},
		moved("1", "t1", "a"), moved("2", "t2", "a"),
		moved("3", "t1", "b"), moved("4", "t2", "b"),
	}
	got := rivals(files, nil, map[string]PropDecision{})
	for path, want := range map[string]bool{"0": false, "1": false, "2": false, "3": true, "4": true} {
		if _, is := got[path]; is != want {
			t.Errorf("%s a rival: %v", path, is)
		}
	}
}
