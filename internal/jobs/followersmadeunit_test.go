package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// Below a folder the view renamed, Shows/D to Shows/E, held on t1 and t2, and found renamed on t1, a file a user made
// at the old name since on t3, which held none of the folder, stays there, and the folder's files after it in the order
// of their paths follow the rename all the same: e1.mkv, whose one copy is on t2 (followers, viewHolders; specs.md
// §15.12, §21.2).
func TestTheFilesAfterOneMadeAtTheOldNameSinceFollowTheView(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.write("t1", "Other/k.mkv", "k")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t3", "Shows/D/a.mkv", "a user's")
	b.scan(true)
	p := unitPass(t, b, nil)
	p.viewOps = []catalog.ViewOp{{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		State: catalog.OpDone, Holders: []string{"t1", "t2"}}}
	p.made = map[int64]map[string]bool{}
	page, err := catalog.FilesBelow(t.Context(), catalog.NewFileReader(b.db), "Shows/D")
	if err != nil || len(page) != 2 {
		t.Fatalf("below Shows/D: %+v, %v", page, err)
	}
	_, rows, _, err := p.followers(t.Context(), page, "t1", watch.FolderMove{From: "Shows/D", To: "Shows/E"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows["Shows/D/e1.mkv"] == nil {
		t.Errorf("followers: %v", rows)
	}
}
