package view

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A file's operation of the view is compared at its paths and at each place the later folders' renames of the view
// carried them to, in their order: a folder renamed and back carries a file's names there and back, a chain carries
// them on, and a rename of another folder, a file's rename or a folder's made or removed carry nothing (ComparedAt in
// ViewNames.tla; the ViewReadable candidate of 2026-12-05, conformance/models/README.md).
func TestAFileOperationIsComparedWhereLaterFolderRenamesCarriedIt(t *testing.T) {
	folder := func(from, to string) catalog.ViewOp {
		return catalog.ViewOp{Kind: catalog.ViewRename, Folder: true, Path: from, Path2: to}
	}
	for _, tc := range []struct {
		name  string
		later []catalog.ViewOp
		paths []string
		want  []string
	}{
		{"back", []catalog.ViewOp{folder("Shows/E", "Shows/D")}, []string{"Shows/E/x.mkv", "Shows/E/y.mkv"},
			[]string{"Shows/E/x.mkv", "Shows/D/x.mkv", "Shows/E/y.mkv", "Shows/D/y.mkv"}},
		{"chain", []catalog.ViewOp{folder("Shows/E", "Shows/D"), folder("Shows/D", "TV/F")}, []string{"Shows/E/x.mkv"},
			[]string{"Shows/E/x.mkv", "Shows/D/x.mkv", "TV/F/x.mkv"}},
		{"above", []catalog.ViewOp{folder("Shows", "TV")}, []string{"Shows/E/x.mkv"},
			[]string{"Shows/E/x.mkv", "TV/E/x.mkv"}},
		{"others", []catalog.ViewOp{
			folder("Shows/Ex", "Shows/D"),
			{Kind: catalog.ViewRename, Path: "Shows/E/x.mkv", Path2: "Shows/E/z.mkv"},
			{Kind: catalog.ViewRename, Folder: true, Path: "Shows/E"},
			{Kind: catalog.ViewMkdir, Folder: true, Path: "Shows/E"},
		}, []string{"Shows/E/x.mkv"}, []string{"Shows/E/x.mkv"}},
	} {
		if got := carriedOn(tc.later, tc.paths); !slices.Equal(got, tc.want) {
			t.Errorf("%s: compared at %q, not %q", tc.name, got, tc.want)
		}
	}
}
