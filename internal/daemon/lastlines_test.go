package daemon

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
)

// A disk a pass spared, or looked at some names of alone, says for the alerts what the last pass that walked it said,
// the names that walk could not reach and those past its branch's limit, with the verdict of its mount check now; a
// walk replaces what it said (specs.md §23). Its test was the marker's until 2026-11-22 (e9192a2), when a disk whose
// marker went became missing at every check, so that a verdict no longer holds through the passes that spare the disk:
// the names still do, and nothing tested them since.
func TestASparedDiskSaysWhatItsLastWalkSaid(t *testing.T) {
	l := &loop{}
	online := disks.Verdict{State: disks.Online}
	readonly := disks.Verdict{State: disks.Readonly, Reason: disks.ReadOnlyMount, Message: "mounted read-only"}
	walked := jobs.DiskLine{ID: "t1", Verdict: online, Walked: true, Refused: 2, RefusedFirst: []string{"a", "b"}, TooLong: 1, TooLongFirst: []string{"c"}}
	line := func(lines ...jobs.DiskLine) jobs.DiskLine {
		t.Helper()
		out := l.withLastLines(&jobs.Outcome{Disks: lines})
		if len(out.Disks) != len(lines) {
			t.Fatalf("%d lines for %d", len(out.Disks), len(lines))
		}
		return out.Disks[0]
	}
	same := func(got, want jobs.DiskLine) bool {
		return got.ID == want.ID && got.Verdict == want.Verdict && got.Walked == want.Walked && got.Refused == want.Refused &&
			slices.Equal(got.RefusedFirst, want.RefusedFirst) && got.TooLong == want.TooLong && slices.Equal(got.TooLongFirst, want.TooLongFirst)
	}

	if got := line(walked); !same(got, walked) {
		t.Errorf("the walk: %+v", got)
	}
	if got, want := line(jobs.DiskLine{ID: "t1", Verdict: readonly, Spared: true}), (jobs.DiskLine{ID: "t1", Verdict: readonly, Walked: true,
		Refused: 2, RefusedFirst: []string{"a", "b"}, TooLong: 1, TooLongFirst: []string{"c"}}); !same(got, want) {
		t.Errorf("spared: %+v, not %+v", got, want)
	}
	if got, want := line(jobs.DiskLine{ID: "t1", Verdict: online, Walked: true, Partial: true}, jobs.DiskLine{ID: "t2", Verdict: online, Walked: true}), walked; !same(got, want) {
		t.Errorf("some names looked at: %+v, not %+v", got, want)
	}
	clean := jobs.DiskLine{ID: "t1", Verdict: online, Walked: true}
	if got := line(clean); !same(got, clean) {
		t.Errorf("a walk that reaches every name: %+v", got)
	}
	if got, want := line(jobs.DiskLine{ID: "t1", Verdict: online, Spared: true}), clean; !same(got, want) {
		t.Errorf("spared after that walk: %+v, not %+v", got, want)
	}
	if got, want := line(jobs.DiskLine{ID: "t3", Verdict: online, Spared: true}), (jobs.DiskLine{ID: "t3", Verdict: online, Spared: true}); !same(got, want) || !got.Spared {
		t.Errorf("a disk no walk said anything of yet: %+v", got)
	}
}
