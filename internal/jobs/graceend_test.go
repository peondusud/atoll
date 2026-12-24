package jobs

import (
	"testing"
	"time"
)

func TestAPassAsksForTheNextOnceTheGraceOfADiskAwayIsOver(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		grace        time.Duration
	}{
		{"by default", "", 24 * time.Hour},
		{"one hour", "[health]\nmissing_grace = \"1h\"\n", time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, tc.config, "t1", "t2", "t3")
			b.write("t1", "a", "x")
			b.write("t2", "a", "x")
			b.scan(true)
			b.settle()
			b.gone[b.dirs["t2"]] = true
			b.now += int64(time.Minute)
			out := b.pass()
			over := int64(b.count("SELECT last_seen_ns FROM disks WHERE id = 't2'")) + tc.grace.Nanoseconds() + 1
			if !out.NextDue.Valid || out.NextDue.Int64 != over || out.Waiting != 0 {
				t.Fatalf("with t2 away: %d waiting, the next due %+v, want %d", out.Waiting, out.NextDue, over)
			}
			b.now = over - 1
			if out = b.pass(); b.exists("t3", "media/a") || out.NextDue.Int64 != over {
				t.Fatalf("as the grace ends: t3 has a copy: %v, the next due %+v", b.exists("t3", "media/a"), out.NextDue)
			}
			b.now = over
			p := newPass(b.db, b.config, b, true, nil, nil)
			p.scope = Scope{}
			out, err := p.run(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !b.exists("t3", "media/a") {
				t.Errorf("the grace over, t3 has no copy: %+v", out.Operations)
			}
			if out.NextDue.Valid {
				t.Errorf("the grace over, another pass is due at %d", out.NextDue.Int64)
			}
		})
	}
}

func TestADiskAwayThatHoldsNothingAsksForNoPass(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.settle()
	b.gone[b.dirs["t3"]] = true
	b.now += int64(time.Minute)
	if out := b.pass(); out.NextDue.Valid {
		t.Errorf("t3, empty, is away: a pass is due at %d", out.NextDue.Int64)
	}
}
