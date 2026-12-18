package view

import (
	"testing"

	"github.com/peondusud/atoll/internal/solver"
)

// A copy at a row's path other than the path asked, whose clock is moved, on a disk a folder's rename of the view
// carried the path through, is in sync for the view: the walk found it where the rename put it. Not at the path's own
// row, and not on a disk no such rename went through; the file given is left as it was (explained; flaw 90's remedy,
// specs.md §21.2).
func TestTheViewsRenameExplainsAMovedClock(t *testing.T) {
	file := func() *File {
		return &File{Copies: []Copy{
			{Disk: "t1", State: solver.CopyOK, GoneKind: string(solver.VerdictMoved)},
			{Disk: "t2", State: solver.CopyOK, GoneKind: string(solver.VerdictMoved)},
		}}
	}
	through := &Source{Through: []string{"t1"}}
	for _, tc := range []struct {
		name    string
		s       *Source
		p       string
		inSync  []bool
		cleared bool
	}{
		{"at the old name, through t1", through, "D/x", []bool{true, false}, true},
		{"at the path's own row", through, "E/x", []bool{false, false}, false},
		{"no rename carried the path", &Source{}, "D/x", []bool{false, false}, false},
	} {
		given := file()
		got := explained(given, tc.s, "E/x", tc.p)
		for i, want := range tc.inSync {
			if inSync(&got.Copies[i]) != want {
				t.Errorf("%s: the copy on %s in sync: %v", tc.name, got.Copies[i].Disk, !want)
			}
		}
		if given.Copies[0].GoneKind != string(solver.VerdictMoved) || (got != given) != tc.cleared {
			t.Errorf("%s: the file given changed, or a clone came back where none was needed", tc.name)
		}
	}
	if explained(nil, through, "E/x", "D/x") != nil {
		t.Error("no file: one came back")
	}
}
