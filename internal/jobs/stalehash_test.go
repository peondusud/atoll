package jobs

import (
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/watch"
)

func TestAStaleCopyThatWaitsIsNotReadForItsFilesHash(t *testing.T) {
	for _, by := range []string{"the daemon's reading", "scan --full"} {
		t.Run(by, func(t *testing.T) {
			b := newBenchWith(t, "", "t1", "t2")
			b.realClock()
			b.write("t1", "a", "x")
			b.write("t2", "a", "x")
			b.scan(true)
			b.settle()
			b.ro[b.dirs["t2"]] = true
			b.now += int64(time.Minute)
			b.pass()
			pastTick()
			b.write("t1", "a", "longer")
			b.now += int64(time.Hour)
			b.pass()
			states := func() string {
				return b.text("SELECT (SELECT state || (blake3 IS NOT NULL) FROM files) || ' ' || group_concat(disk_id || state || (verified_ns IS NOT NULL), ' ') FROM (SELECT * FROM copies ORDER BY disk_id)")
			}
			if got := states(); got != "degraded0 t1ok0 t2stale0" {
				t.Fatalf("once a is edited, t2 read-only: %s", got)
			}
			if by == "scan --full" {
				b.scan(true)
			} else {
				var k watch.HashKeeper
				if _, err := k.HashNew(t.Context(), b.db, b.config, b, b.now+int64(time.Hour), true); err != nil {
					t.Fatal(err)
				}
			}
			if got := states(); got != "degraded1 t1ok1 t2stale0" {
				t.Fatalf("once its copies are read: %s", got)
			}
			b.ro[b.dirs["t2"]] = false
			b.now += int64(time.Hour)
			b.pass()
			if got := states(); got != "ok1 t1ok1 t2ok1" {
				t.Errorf("once t2 can be written to: %s", got)
			}
			if got := b.read("t2", "a"); got != "longer" {
				t.Errorf("t2 holds %q", got)
			}
		})
	}
}
