//go:build flaws

package view

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 57 of conformance/models/README.md: the view makes a folder at Shows/C on t1 alone, renames it to Shows/B, then
// makes a folder at Shows/C again, on t2, which held none of the folder renamed. The take-in leaves out at the old name
// what such a disk holds there (dropUnheld, the maintainer's remedy of 2026-12-04): t2's folder, which the view presents
// from t2. The first make never agrees at Shows/C, nor the rename, nor the second make, and none is taken in, for good.
func TestFlaw57AFolderTheViewMakesAgainWhereItRenamedOneIsTakenIn(t *testing.T) {
	takenInAll(t, map[string][]string{"t1": {"Shows", "Shows/B"}, "t2": {"Shows", "Shows/C"}}, []*catalog.ViewOp{
		{Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/C", Folder: true, Holders: []string{"t1"}, AtNS: 10},
		{Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/C", Path2: "Shows/B", Folder: true, Holders: []string{"t1"}, AtNS: 12},
		{Kind: catalog.ViewMkdir, Disk: "t2", Path: "Shows/C", Folder: true, Holders: []string{"t2"}, AtNS: 14},
	})
}
