package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
)

// A folder's rename of the view explains only a clock moved, at the row's own name, on a disk it went through: a copy
// found gone stays gone, one moved to another name stays moved; and each copy is looked at, past one left as it was
// (explained; flaw 90's remedy, specs.md §21.2).
func TestTheViewsRenameExplainsOnlyAClockMovedThroughIt(t *testing.T) {
	through := &Source{Through: []string{"t1"}}
	gone := explained(&File{Copies: []Copy{
		{Disk: "t1", State: solver.CopyOK, GoneKind: string(solver.VerdictGone)},
	}}, through, "E/x", "D/x")
	if inSync(&gone.Copies[0]) {
		t.Error("a copy found gone taken for in sync")
	}
	moved := explained(&File{Copies: []Copy{
		{Disk: "t1", State: solver.CopyOK, GoneKind: string(solver.VerdictMoved), OldPath: "D/z"},
	}}, through, "E/x", "D/x")
	if inSync(&moved.Copies[0]) {
		t.Error("a copy moved from another name taken for in sync")
	}
	past := explained(&File{Copies: []Copy{
		{Disk: "t2", State: solver.CopyOK, GoneKind: string(solver.VerdictMoved)},
		{Disk: "t1", State: solver.CopyOK, GoneKind: string(solver.VerdictMoved)},
	}}, through, "E/x", "D/x")
	if inSync(&past.Copies[0]) || !inSync(&past.Copies[1]) {
		t.Errorf("past a copy left as it was: %+v", past.Copies)
	}
}

// A node is its file's copy on its disk only where the file has a copy there that holds its key: none on that disk, or
// no key on the node, and it is not (holdsNode; specs.md §21.2).
func TestANodeIsItsFilesCopyOnlyWhereTheFileHasOne(t *testing.T) {
	file := &File{Copies: []Copy{{Disk: "t2", FileKey: "7"}}}
	for _, tc := range []struct {
		name string
		n    Node
		want bool
	}{
		{"its copy", Node{Disk: "t2", FileKey: "7"}, true},
		{"another inode there", Node{Disk: "t2", FileKey: "8"}, false},
		{"no copy on its disk", Node{Disk: "t1", FileKey: "7"}, false},
		{"no key", Node{Disk: "t2"}, false},
	} {
		if got := holdsNode(file, &tc.n); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

// A copy in sync on a disk missing stands for no copy that left its name: the open answers that the file is absent, as
// with no other copy (Open, nextCopies; specs.md §21.2).
func TestNoCopyOnAMissingDiskStandsForACopyThatLeftItsName(t *testing.T) {
	tree, _, top := readBenchAt(t, [2]string{"online", "missing"}, [2]string{})
	n, err := tree.Lookup(t.Context(), "Films/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("presents %+v, %v", n, err)
	}
	if err := os.Remove(filepath.Join(top, "t1", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	if f, err := tree.Open(t.Context(), "Films/a.mkv", n); !fsx.IsAbsent(err) {
		if err == nil {
			_ = f.Close()
		}
		t.Errorf("the open gives %v, want that it is absent: the other copy's disk is missing", err)
	}
}
