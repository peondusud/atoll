//go:build flaws

package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/config"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 85: a file never read, so with no hash, on t1 and t2; a chmod of t2's copy, and t1 failed before a pass decides
// that change. The file needs a reference, the first other copy that can be read (specs.md §15.4), and the only other
// is on a disk no pass reads: the change waits for good, and the plan's copy to t3 waits on it, the file below its level.
// Neither t1 retired nor a full scan ends the wait. Without the chmod, the plan copies the file to t3 and reads it.
func TestFlaw85AChangeBesideAFailedDiskIsDecided(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.write("t1", "a", "version 2")
	b.write("t2", "a", "version 2")
	b.scan(false)
	if got := b.text("SELECT state || ':' || (blake3 IS NULL) FROM files"); got != "ok:1" {
		t.Fatalf("the file is %s, want one in no conflict, never read", got)
	}
	b.chmod("t2", "a", 0o600, 0o640)
	b.config.Disks[0].State = config.DiskFailed
	b.decided("t2")
	for range 4 {
		b.now += 600_000_000_000
		b.pass()
	}
	if got := b.text("SELECT state || ':' || (blake3 IS NULL) FROM files"); got != "conflict:1" && got[len(got)-1] != '0' {
		t.Errorf("the file is %s, its change undecided: copies %s, jobs %s", got, copiesOf(b), jobsOf(b))
	}
}
