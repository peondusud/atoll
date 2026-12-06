//go:build flaws

package jobs

import "testing"

// Flaw 53 of conformance/models/README.md, open: the code's test of a trace TLC gave on 2026-12-06 once observation
// 10's remedy was in (FlawViewWaitedOldName). Shows/D/x.mkv on t1 and t2; the view renames Shows/D to Shows/E on both,
// makes a folder at Shows/D on t1, fails to remove it there, the disk lost, and makes one again on t2. A pass begins
// with the removal planned, and walks Shows/D on t1 as a name that waits (watch.Look.Planned): the folder the rename
// moved, found at Shows/E, gets an entry of its own there, and no move is found. The view's check resolves the removal
// undone, during that pass or after it. The next pass takes the rename in, the folders at Shows/D the view's own on
// both disks (filesBelow, "made-past"), while the catalog still holds Shows/D/x.mkv, which neither disk holds there:
// the view presents the file there, where it cannot be opened, until a walk decides the move, one pass later. Nothing
// is lost. It fails until the maintainer's remedy is in.
func TestFlawAPassThatBeganWithARemovalPlannedLetsTheRenameBeTakenInBeforeItsFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spare bool
		when  string
	}{
		{"resolved during the pass", false, "during"},
		{"resolved during the pass, which spared t2", true, "during"},
		{"resolved after the pass", false, "after"},
		{"resolved after the pass, which spared t2", true, "after"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rmdirLostMadePast(t, tc.spare, tc.when)
		})
	}
}
