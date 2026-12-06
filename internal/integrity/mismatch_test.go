package integrity

import (
	"encoding/json"
	"testing"

	"github.com/peondusud/atoll/internal/vectors"
)

type mismatchVector struct {
	Note        string          `json:"note"`
	Verified    *bool           `json:"verified"`
	BeganNS     json.RawMessage `json:"began_ns"`
	CtimeNS     *int64          `json:"ctime_ns"`
	PrecisionNS *int64          `json:"precision_ns"`
	Verdict     *string         `json:"verdict"`
}

func TestScrubMismatchVectors(t *testing.T) {
	for i, v := range vectors.Load[mismatchVector](t, "scrub_mismatch.json") {
		if v.Verified == nil || v.BeganNS == nil || v.CtimeNS == nil || v.PrecisionNS == nil || v.Verdict == nil {
			t.Fatalf("vector %d: want verified, began_ns, ctime_ns, precision_ns and verdict", i)
		}
		// began_ns null is a row from before migration 0030; the key itself is never left out.
		var began *int64
		if err := json.Unmarshal(v.BeganNS, &began); err != nil {
			t.Fatalf("vector %d: began_ns: %v", i, err)
		}
		if got := ScrubMismatch(*v.Verified, began, *v.CtimeNS, *v.PrecisionNS); string(got) != *v.Verdict {
			t.Errorf("vector %d (%s): %q, want %q", i, v.Note, got, *v.Verdict)
		}
		if vouch := TimesVouch(began, *v.CtimeNS, *v.PrecisionNS); *v.Verified && vouch != (*v.Verdict == string(MismatchCorrupt)) {
			t.Errorf("vector %d (%s): times vouch %v", i, v.Note, vouch)
		}
	}
}

// Times far apart, as a change time before 1970 and a read of today, or the other way, never wrap around.
func TestTimesVouchFarApart(t *testing.T) {
	late, early := int64(1<<62), int64(-1<<62)
	if !TimesVouch(&late, early, 1) {
		t.Error("a read long after the change: no vouch")
	}
	if TimesVouch(&early, late, 1) {
		t.Error("a read long before the change: a vouch")
	}
	most := int64(1<<63 - 1)
	if TimesVouch(&late, early, most) {
		t.Error("a precision coarser than any time apart: a vouch")
	}
}
