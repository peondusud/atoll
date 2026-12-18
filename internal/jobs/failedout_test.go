package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/config"
)

// A copy on a failed or retired disk is no copy for a modification: never the reference, nothing to wait for (specs.md
// §15.4; flaw 85 of conformance/models/README.md, the maintainer's remedy of 2026-12-13, "failed out"). A file never
// read, so with no hash, on t1 and t2; a chmod of t2's copy, and t1 failed, or retired, before a pass decides that
// change. It waited for good for a reference no pass can read, t1's, and the plan's copy to t3 waited on it, the file
// below its level, as neither t1 retired nor a full scan ended the wait. Now t2's copy alone decides, its content the
// file's, and the plan copies the file to t3; t1's row stays as it was.
func TestAChangeBesideAFailedDiskIsDecided(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := newBench(t, "t1", "t2", "t3")
			b.write("t1", "a", "version 2")
			b.write("t2", "a", "version 2")
			b.scan(false)
			if got := b.text("SELECT state || ':' || (blake3 IS NULL) FROM files"); got != "ok:1" {
				t.Fatalf("the file is %s, want one in no conflict, never read", got)
			}
			// A change in the tick the walk looked in is no user's, as its time says nothing of which came first (flaw
			// 94, the look's time): the chmod comes a tick later.
			pastTick()
			mode := b.chmod("t2", "a", 0o600, 0o640)
			switch how {
			case "failed":
				b.config.Disks[0].State = config.DiskFailed
			case "retired":
				b.withoutDisk("t1")
			}
			b.decided("t2")
			for range 3 {
				b.now += 600_000_000_000
				b.pass()
			}
			if got := b.text("SELECT state || ':' || (blake3 IS NOT NULL) FROM files"); got != "ok:1" {
				t.Fatalf("the file is %s, want its change decided, read and at its level: copies %s, jobs %s", got, copiesOf(b), jobsOf(b))
			}
			if got := b.text("SELECT group_concat(c, ' ') FROM (SELECT disk_id || ':' || state AS c FROM copies ORDER BY disk_id)"); got != "t1:ok t2:ok t3:ok" {
				t.Errorf("copies %s, want t1's as it was, t2's and a copy on t3", got)
			}
			if got := b.readMedia("t3", "a"); got != "version 2" {
				t.Errorf("t3 holds %q, want the file", got)
			}
			if got := b.modeOf("t3", "a"); got != int64(mode) {
				t.Errorf("t3's copy has mode %o, want t2's, %o", got, mode)
			}
			if got := b.count("SELECT count(*) FROM trash"); got != 0 {
				t.Errorf("%d entries in a trash, want none", got)
			}
		})
	}
}
