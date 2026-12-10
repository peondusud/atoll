package jobs

import (
	"database/sql"
	"slices"
	"testing"
	"time"
)

// clockSetBack makes the bench's clock one set back by a duration: the catalog saw a time that much later, the time of
// an event, and gives that time.
func (b *bench) clockSetBack(by time.Duration) int64 {
	b.t.Helper()
	newest := b.now + by.Nanoseconds()
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", newest)
	return newest
}

// copyRows gives every copy's row as far as a decision writes it.
func (b *bench) copyRows() string {
	b.t.Helper()
	return b.text(`SELECT group_concat(disk_id || ' ' || state || ' ' || created_by || ' ' || coalesce(size, '-') || ' ' || coalesce(mtime_ns, '-') || ' ' ||
		coalesce(ctime_ns, '-'), ',') FROM (SELECT * FROM copies ORDER BY disk_id)`)
}

// While the wall clock is behind the newest time the catalog saw, the clock guard stands, and no changed copy is
// judged: nothing is read, nothing decided, no row written, in a dry run too. Each changed copy counts in waiting,
// next_due is that time, the pass says that a guard holds something, and no disk is marked unsettled, as the wait may
// last (specs.md §15.4, §15.6). A clock set back stamps a user's write with a change time earlier than its copy's row
// holds, which a pass judges as no user's change. Once the clock is at that time, the change is judged as ever.
func TestAChangedCopyIsNotJudgedWhileTheClockIsBehind(t *testing.T) {
	for _, tc := range []struct {
		name string
		// ahead is how far the row's change time is past the copy's own, or -1 for a row as the scan left it.
		ahead int64
		after string
	}{
		{"a write whose change time is later than its row's", -1, "modified"},
		// The limit of §15.6: what the clock stamped while it was behind stays stamped, and is a conflict afterwards,
		// both versions kept.
		{"a write the clock set back stamped earlier than its row", int64(time.Hour), "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.write("t1", "a", "content")
			b.write("t2", "a", "content")
			b.scan(true)
			b.changeAgain("t1", "a", "x")
			ctime := b.ctimeOf("t1", "a")
			if tc.ahead >= 0 {
				b.exec("UPDATE copies SET ctime_ns = ? WHERE disk_id = 't1'", ctime+tc.ahead)
			}
			b.now = ctime + settleNS
			// With the clock right, a dry run counts the changed copy as due: nothing waits, for no time.
			if out := b.dryPass(); out.Waiting != 0 || out.NextDue.Valid || out.ClockBehindNS != 0 || out.Held {
				t.Fatalf("a dry run before the clock is set back: %+v", out)
			}
			newest := b.clockSetBack(time.Hour)
			rows, events := b.copyRows(), b.count("SELECT count(*) FROM events")
			reads := b.countReads()
			for i, out := range []*Outcome{b.dryPass(), b.pass(), b.pass()} {
				if len(out.Decisions)+len(out.Operations) != 0 || out.Waiting != 1 || out.NextDue != (sql.NullInt64{Int64: newest, Valid: true}) ||
					out.ClockBehindNS != newest || !out.Held || len(out.Unsettled) != 0 || len(out.Guards) != 0 || out.Partial {
					t.Fatalf("pass %d under the guard: %+v", i, out)
				}
			}
			if *reads != 0 {
				t.Errorf("%d reads of content under the guard", *reads)
			}
			if got := b.copyRows(); got != rows {
				t.Errorf("the rows changed: %s, were %s", got, rows)
			}
			if got := b.text("SELECT state FROM files"); got != "ok" {
				t.Errorf("the file is %s", got)
			}
			if got := b.count("SELECT count(*) FROM events"); got != events {
				t.Errorf("%d events, were %d", got, events)
			}
			if b.read("t2", "a") != "content" {
				t.Error("the other copy was touched")
			}
			// A nanosecond before that time, it still stands.
			b.now = newest - 1
			if out := b.pass(); len(out.Decisions) != 0 || out.Waiting != 1 || out.ClockBehindNS != newest {
				t.Fatalf("a nanosecond before: %+v", out)
			}
			b.now = newest
			out := b.pass()
			if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: tc.after}}) || out.ClockBehindNS != 0 || out.Held {
				t.Fatalf("once the clock is there: %+v", out)
			}
		})
	}
}

// A file a pass of the daemon left to read is not judged by the slice that follows either, once the clock is behind
// (specs.md §15.6, §15.13): the slice reads nothing of it, counts its changed copy in waiting, and leaves it to the
// pass that follows the guard.
func TestAReadLeftByAPassWaitsWhileTheClockIsBehind(t *testing.T) {
	b := touched(t)
	out := b.passLater()
	if len(out.ToRead) != 1 || out.ClockBehindNS != 0 {
		t.Fatalf("%+v", out)
	}
	newest := b.clockSetBack(time.Hour)
	rows := b.copyRows()
	reads := b.countReads()
	said, left := b.readChanged(out.ToRead, farNS)
	if len(left) != 0 || len(said.Decisions)+len(said.Operations) != 0 || said.Waiting != 1 || said.NextDue != (sql.NullInt64{Int64: newest, Valid: true}) ||
		said.ClockBehindNS != newest || !said.Held || *reads != 0 {
		t.Fatalf("the slice under the guard: %+v, %d left, %d reads", said, len(left), *reads)
	}
	if got := b.copyRows(); got != rows {
		t.Errorf("the rows changed: %s, were %s", got, rows)
	}
	// The pass of the daemon holds it too, and leaves nothing to read.
	if out = b.passLater(); len(out.ToRead) != 0 || out.Waiting != 1 || out.ClockBehindNS != newest || !out.Held {
		t.Fatalf("the pass under the guard: %+v", out)
	}
	b.now = newest
	if out = b.passLater(); len(out.ToRead) != 1 || out.Waiting != 0 || out.ClockBehindNS != 0 || out.Held {
		t.Fatalf("the pass once the clock is there: %+v", out)
	}
}
