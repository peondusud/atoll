package jobs

import (
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// t1's user renames Shows/B to Shows/A, and t2's user makes Shows/A once the pass walked t2, right before its folder's
// job looks at that name. No removal of the view left the folder there, so nothing goes first (leftGoesFirst), and the
// job is not ready, as for any name taken: it goes, its copies following one by one, without another look at that name,
// which, failing as it does here, would end the job failed and keep it queued (folderReady; specs.md §15.12, §21.2).
func TestAFolderJobOntoANameNoRemovalLeftGoesWithoutAnotherLook(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/B/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/B", "Shows/A")
	b.passes(1)
	looks := 0
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call != "stat" || name != "A" {
			return nil
		}
		looks++
		switch looks {
		case 1:
			b.mkdir("t2", "Shows/A")
		case 2:
			return syscall.EIO
		}
		return nil
	}
	out := b.pass()
	if looks == 0 {
		t.Fatal("no look at Shows/A on t2")
	}
	for _, o := range out.Operations {
		if o.Disk == "t2" && o.Kind == KindFolder {
			t.Errorf("t2's folder job ends %+v", o)
		}
	}
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'rename' AND state = ?", catalog.JobQueued); got != 0 {
		t.Errorf("%d folder jobs stay queued", got)
	}
}
