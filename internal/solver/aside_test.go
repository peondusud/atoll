package solver

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/vectors"
)

type asideCopyVector struct {
	Disk        *string    `json:"disk"`
	State       *CopyState `json:"state"`
	DiskState   *DiskState `json:"disk_state"`
	CreatedBy   *string    `json:"created_by"`
	FirstSeenNS *int64     `json:"first_seen_ns"`
	Verified    bool       `json:"verified"`
}

type asideVector struct {
	FirstSeenNS *int64            `json:"first_seen_ns"`
	Copies      []asideCopyVector `json:"copies"`
	Aside       *[]string         `json:"aside"`
	OfAChange   *[]string         `json:"aside_of_a_change"`
	Note        string            `json:"note"`
}

func TestSetAsideVectors(t *testing.T) {
	for i, v := range vectors.Load[asideVector](t, "aside.json") {
		if v.FirstSeenNS == nil || v.Aside == nil {
			t.Errorf("vector %d (%s): want first_seen_ns and aside", i, v.Note)
			continue
		}
		copies := make([]AsideCopy, 0, len(v.Copies))
		disks := make([]string, 0, len(v.Copies))
		complete := true
		for _, c := range v.Copies {
			if c.Disk == nil || c.State == nil || c.DiskState == nil || c.CreatedBy == nil || c.FirstSeenNS == nil {
				complete = false
				break
			}
			copies = append(copies, AsideCopy{State: *c.State, DiskState: *c.DiskState, CreatedBy: *c.CreatedBy, FirstSeenNS: *c.FirstSeenNS, Verified: c.Verified})
			disks = append(disks, *c.Disk)
		}
		if !complete {
			t.Errorf("vector %d (%s): a copy needs disk, state, disk_state, created_by and first_seen_ns", i, v.Note)
			continue
		}
		got := []string{}
		for j, aside := range SetAside(*v.FirstSeenNS, copies) {
			if aside {
				got = append(got, disks[j])
			}
		}
		if !slices.Equal(got, *v.Aside) {
			t.Errorf("vector %d (%s): set aside %q, want %q", i, v.Note, got, *v.Aside)
		}
		// For the decision of a changed copy alone, the same disks unless the vector names others.
		want := *v.Aside
		if v.OfAChange != nil {
			want = *v.OfAChange
		}
		got = []string{}
		for j, aside := range SetAsideOfAChange(*v.FirstSeenNS, copies) {
			if aside {
				got = append(got, disks[j])
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("vector %d (%s): set aside for the decision of a change %q, want %q", i, v.Note, got, want)
		}
	}
}

// SetAside changes nothing of its input, and gives one answer a copy, in the order given.
func TestSetAsideKeepsItsInput(t *testing.T) {
	copies := []AsideCopy{
		{State: CopyOK, DiskState: DiskOnline, CreatedBy: "user", FirstSeenNS: 1, Verified: true},
		{State: CopyOK, DiskState: DiskOnline, CreatedBy: "user", FirstSeenNS: 2},
	}
	before := slices.Clone(copies)
	if got := SetAside(1, copies); !slices.Equal(got, []bool{false, true}) || !slices.Equal(copies, before) {
		t.Errorf("got %v, input %+v", got, copies)
	}
	if got := SetAsideOfAChange(1, copies); !slices.Equal(got, []bool{false, true}) || !slices.Equal(copies, before) {
		t.Errorf("for the decision of a change: got %v, input %+v", got, copies)
	}
}
