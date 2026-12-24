package solver

import "testing"

func TestAFileTakesBackTheNameOfACopyAsItsRowSays(t *testing.T) {
	g := "g"
	for verdict, want := range map[CopyVerdict][2]string{VerdictThere: {"t2", "g"}, VerdictEdited: {}, VerdictReplaced: {}, VerdictUnknown: {}} {
		f := &PropFile{Path: "h", State: StateConflict, NewThere: []string{"t2"}, Copies: []PropCopy{
			{Disk: "t1", Verdict: VerdictThere},
			{Disk: "t2", Position: 1, Verdict: verdict, OldPath: &g},
		}}
		if disk, name := TakesBack(f); disk != want[0] || name != want[1] {
			t.Errorf("with a copy %s, it takes back %q of %q, want %v", verdict, name, disk, want)
		}
	}
	if disk, name := TakesBack(&PropFile{Path: "h", State: StateOK}); disk != "" || name != "" {
		t.Errorf("with no new file, it takes back %q of %q", name, disk)
	}
}
