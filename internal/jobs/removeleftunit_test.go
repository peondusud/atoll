package jobs

import (
	"math"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// What removeLeftAt does at a removal's name on a disk where a file now holds the inode the removal keyed there, given
// out again once the folder went, on a disk that gives no creation time to tell the two apart: nothing, as it takes
// away only a folder; no operation of its own is journaled, and the file stays.
func TestARemovalOfTheViewLeavesAFileWithItsFoldersInode(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "N", "x")
	b.scan(true)
	key := b.text("SELECT file_key FROM copies WHERE disk_id = 't2'")
	p := unitPass(t, b, nil)
	v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRmdir, Disk: "t2", Path: "N", Folder: true, State: catalog.OpDone,
		Holders: []string{"t2"}, HolderKeys: map[string]string{"t2": key}, AtNS: math.MaxInt64}
	went, err := p.removeLeftAt(t.Context(), &v, "t2")
	if err != nil || went {
		t.Errorf("went %v, %v", went, err)
	}
	if n := b.text("SELECT count(*) FROM ops"); n != "0" {
		t.Errorf("%s operations journaled", n)
	}
	if got := b.readMedia("t2", "N"); got != "x" {
		t.Errorf("t2 holds at N %q", got)
	}
}
