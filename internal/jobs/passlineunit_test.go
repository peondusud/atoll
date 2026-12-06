package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
)

// What a pass's line says of a disk it does not walk (look; specs.md §10, §18): a disk not mounted is missing for that
// reason, the check's, and one the check found mounted that failed its confirmation at the reprise of an operation left
// planned there is missing for an error of the disk, the confirmation's.
func TestWhyAPassSaysADiskIsMissing(t *testing.T) {
	t.Run("not mounted", func(t *testing.T) {
		b := pool(t)
		b.gone[b.dirs["t2"]] = true
		line := lineOf(b.pass(), "t2")
		if line == nil || line.Walked || line.Verdict.State != disks.Missing || line.Verdict.Reason != disks.NotMounted {
			t.Errorf("t2's line: %+v", line)
		}
	})
	t.Run("lost at the reprise", func(t *testing.T) {
		b := pool(t)
		b.rename("t1", "a", "b")
		b.pass()
		b.now += 30_000_000_000
		b.crashAt("moved")
		delete(b.at, "moved")
		b.unread[b.dirs["t2"]] = true
		line := lineOf(b.pass(), "t2")
		if line == nil || line.Walked || line.Verdict.State != disks.Missing || line.Verdict.Reason != disks.IOError ||
			line.Verdict.Message != "the disk failed its confirmation" {
			t.Errorf("t2's line: %+v", line)
		}
	})
}

// What a pass looks at for the operations of the view no pass took in (viewNames; specs.md §15.13, §21.2): nothing for
// a part written in parallel, which is in tmp/, and the name of every operation journaled after it.
func TestWhatAPassLooksAtForTheView(t *testing.T) {
	p := &pass{viewOps: []catalog.ViewOp{
		{ID: 1, Kind: catalog.ViewPart, Disk: "t1", Path: "a.mkv"},
		{ID: 2, Kind: catalog.ViewCreate, Disk: "t1", Path: "b.mkv"},
	}}
	names, err := p.viewNames(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := names["t1"].Names
	if len(got) != 1 || got[0].Path != "b.mkv" {
		t.Errorf("looked at on t1: %+v", got)
	}
}
