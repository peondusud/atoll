package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A folder a removal of the view keyed on a disk stays there while a later operation of the view, not undone, keyed at
// the removal's name on that disk that very inode, a make there or a folder's rename onto it, or a make there is
// planned: that folder is the later operation's, the inode handed out again on a disk that gives no creation time, or
// the removal's own renamed back through the view (keyedSince; specs.md §21.2, a hardening of "keyed-left").
func TestAFolderALaterOperationOfTheViewKeyedStays(t *testing.T) {
	removal := catalog.ViewOp{ID: 5, Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/D", Folder: true,
		Holders: []string{"t1", "t2"}, HolderKeys: map[string]string{"t1": "71488", "t2": "71549"}}
	keyed := func(disk, key string) map[string]string { return map[string]string{disk: key} }
	for _, tc := range []struct {
		name  string
		later catalog.ViewOp
		stays bool
	}{
		{"a make there since, given that inode", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true, State: catalog.OpDone, HolderKeys: keyed("t1", "71488")}, true},
		{"a make there since, of another inode", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true, State: catalog.OpDone, HolderKeys: keyed("t1", "80000")}, false},
		{"a make there planned, not keyed yet", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true, State: catalog.OpPlanned}, true},
		{"a make there undone", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true, State: catalog.OpUndone, HolderKeys: keyed("t1", "71488")}, false},
		{"a make on another disk", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Disk: "t2", Path: "Shows/D", Folder: true, State: catalog.OpDone, HolderKeys: keyed("t2", "71488")}, false},
		{"a make at another name", catalog.ViewOp{ID: 6, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/E", Folder: true, State: catalog.OpDone, HolderKeys: keyed("t1", "71488")}, false},
		{"a make before the removal", catalog.ViewOp{ID: 4, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true, State: catalog.OpDone, HolderKeys: keyed("t1", "71488")}, false},
		{"a folder renamed onto the name since, keyed there", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Disk: "t2", Path: "Shows/E", Path2: "Shows/D", Folder: true, State: catalog.OpDone, Holders: []string{"t1", "t2"}, HolderKeys: keyed("t1", "71488")}, true},
		{"a folder renamed onto the name since, of another inode", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/E", Path2: "Shows/D", Folder: true, State: catalog.OpDone, Holders: []string{"t1"}, HolderKeys: keyed("t1", "80000")}, false},
		{"a folder renamed from the name since", catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true, State: catalog.OpDone, Holders: []string{"t1"}, HolderKeys: keyed("t1", "71488")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := keyedSince([]catalog.ViewOp{removal, tc.later}, &removal, "t1", "71488"); got != tc.stays {
				t.Errorf("the folder stays: %v, want %v", got, tc.stays)
			}
		})
	}
}
