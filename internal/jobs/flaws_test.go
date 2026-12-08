//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Observation 11 of conformance/models/README.md: flaw 55's trace with the catalog recording nothing at Shows/E on t2
// before the renames (flaw55Trace). The view's folder made at Shows/E, the rename and the rename back are never taken
// in: the view, with every operation, presents nothing at Shows/E, which the rename back took away, while t2 holds
// there the view's own folder, which both renames missed, and the catalog records it; the folder's make disagrees
// there, and the renames wait behind it.
func TestARenameAndItsRenameBackADiskMissedBothAreTakenIn(t *testing.T) {
	flaw55Ends(t, flaw55Trace(t, false))
}
