package catalog

import (
	"math"
	"strings"
	"testing"
)

// The newest time the catalog saw is the latest time of its events, whatever order they came in, and a clock earlier
// than it is behind: one at that very time is not, and a catalog with no event has seen none (specs.md §15.6).
func TestClockBehind(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	for _, now := range []int64{math.MinInt64, 0, 50} {
		if newest, behind, err := ClockBehind(ctx, b.sql(), now); err != nil || behind || newest != 0 {
			t.Fatalf("no event, at %d: newest %d, behind %v, %v", now, newest, behind, err)
		}
	}
	for _, ts := range []int64{40, 100, 70} {
		b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", ts)
	}
	for now, want := range map[int64]bool{99: true, 100: false, 101: false, 0: true, -5: true} {
		newest, behind, err := ClockBehind(ctx, b.sql(), now)
		if err != nil || behind != want || newest != 100 {
			t.Errorf("at %d: newest %d, behind %v, %v", now, newest, behind, err)
		}
	}
}

// What one journaled trash operation wrote of its time: the operation, the entry, its name and its event.
type trashDates struct {
	started, deleted, expires, event int64
	name                             string
}

func (b *testDB) datesOf(op *Op) trashDates {
	b.t.Helper()
	var d trashDates
	var name []byte
	err := b.db.QueryRowContext(b.t.Context(), `
		SELECT o.started_ns, t.deleted_ns, t.expires_ns, t.trash_path, (SELECT MAX(id) FROM events)
		FROM ops o JOIN trash t ON t.op_id = o.id WHERE o.id = ?`, op.ID).Scan(&d.started, &d.deleted, &d.expires, &name, &d.event)
	if err != nil {
		b.t.Fatal(err)
	}
	// The event the operation wrote is the last one.
	if err := b.db.QueryRowContext(b.t.Context(), "SELECT ts_ns FROM events WHERE id = ?", d.event).Scan(&d.event); err != nil {
		b.t.Fatal(err)
	}
	d.name = string(name)
	return d
}

const day = int64(86400e9)

// A copy sent to the trash is dated the clock's time, or the newest time the catalog saw while the clock is behind
// it: its operation, its entry, its event and its name, with a retention as long as asked (specs.md §15.6, §17.1). A
// retention counted from a clock that is behind would be over, or nearly, once the clock is right.
func TestATrashEntryIsDatedNoEarlierThanTheCatalogSaw(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	start := func(path string, now, expires int64) *TrashStart {
		return &TrashStart{Disk: "u1", Path: path, FileKey: "7", Reason: "deleted", NowNS: now, ExpiresNS: expires}
	}
	// With no event, and with the clock at or past the newest one, the entry carries the clock's time.
	first := start("a", 10*day, 40*day)
	op, err := BeginTrash(ctx, b.sql(), first)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := b.datesOf(op), (trashDates{10 * day, 10 * day, 40 * day, 10 * day, "1970-01-11/1/a"}); got != want {
		t.Errorf("no event before: %+v", got)
	}
	if op, err = BeginTrash(ctx, b.sql(), start("b", 10*day, 40*day)); err != nil {
		t.Fatal(err)
	}
	if got, want := b.datesOf(op), (trashDates{10 * day, 10 * day, 40 * day, 10 * day, "1970-01-11/2/b"}); got != want {
		t.Errorf("the clock at the newest time: %+v", got)
	}
	// The clock set back seven days: the entry is dated the newest time, its retention as long, and what was asked is
	// left as it was asked.
	behind := start("c", 3*day, 33*day)
	if op, err = BeginTrash(ctx, b.sql(), behind); err != nil {
		t.Fatal(err)
	}
	if got, want := b.datesOf(op), (trashDates{10 * day, 10 * day, 40 * day, 10 * day, "1970-01-11/3/c"}); got != want {
		t.Errorf("the clock behind: %+v", got)
	}
	if behind.NowNS != 3*day || behind.ExpiresNS != 33*day {
		t.Errorf("what was asked changed: %+v", behind)
	}
	// A retention that would end past the largest time ends there.
	if op, err = BeginTrash(ctx, b.sql(), start("d", 3*day, math.MaxInt64-day)); err != nil {
		t.Fatal(err)
	}
	if got := b.datesOf(op); got.deleted != 10*day || got.expires != math.MaxInt64 {
		t.Errorf("a retention to the end of time: %+v", got)
	}
	if op, err = BeginTrash(ctx, b.sql(), start("e", 3*day, math.MaxInt64-7*day)); err != nil {
		t.Fatal(err)
	}
	if got := b.datesOf(op); got.deleted != 10*day || got.expires != math.MaxInt64 {
		t.Errorf("a retention that ends at the largest time exactly: %+v", got)
	}
	// The clock past it again: the clock's time.
	if op, err = BeginTrash(ctx, b.sql(), start("f", 12*day, 42*day)); err != nil {
		t.Fatal(err)
	}
	if got, want := b.datesOf(op), (trashDates{12 * day, 12 * day, 42 * day, 12 * day, "1970-01-13/6/f"}); got != want {
		t.Errorf("the clock past the newest time: %+v", got)
	}
}

// A retention that starts again, as a reprise that finishes a move to the trash starts it, starts no earlier than the
// newest time the catalog saw either (specs.md §15.6, §17.2).
func TestARetentionThatStartsAgainIsDatedNoEarlierThanTheCatalogSaw(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	op, err := BeginTrash(ctx, b.sql(), &TrashStart{Disk: "u1", Path: "a", FileKey: "7", Reason: "deleted", NowNS: 10 * day, ExpiresNS: 40 * day})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ now, deleted, expires int64 }{{4 * day, 10 * day, 40 * day}, {11 * day, 11 * day, 41 * day}} {
		if err := FinishTrash(ctx, b.sql(), op, &Restart{DeletedNS: c.now, ExpiresNS: c.now + 30*day}, nil); err != nil {
			t.Fatal(err)
		}
		if got := b.datesOf(op); got.deleted != c.deleted || got.expires != c.expires {
			t.Errorf("started again at day %d: %+v", c.now/day, got)
		}
	}
}

// The chunks a repair saves are an entry of the trash, dated as any other (specs.md §15.6, §16.1).
func TestARepairsEntryIsDatedNoEarlierThanTheCatalogSaw(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", 10*day)
	asked := &RepairStart{Disk: "u1", Path: "a", FileKey: "7", Bad: []int64{0}, Size: 9, MtimeNS: 5, NowNS: 3 * day, ExpiresNS: 33 * day}
	op, err := BeginRepair(ctx, b.sql(), asked)
	if err != nil {
		t.Fatal(err)
	}
	got := b.datesOf(op)
	if got.started != 10*day || got.deleted != 10*day || got.expires != 40*day || got.event != 10*day || !strings.HasPrefix(got.name, "1970-01-11/") {
		t.Errorf("the clock behind: %+v", got)
	}
	if asked.NowNS != 3*day || asked.ExpiresNS != 33*day {
		t.Errorf("what was asked changed: %+v", asked)
	}
	if op, err = BeginRepair(ctx, b.sql(), &RepairStart{Disk: "u1", Path: "b", FileKey: "8", Bad: []int64{0}, Size: 9, MtimeNS: 5, NowNS: 12 * day, ExpiresNS: 42 * day}); err != nil {
		t.Fatal(err)
	}
	if got := b.datesOf(op); got.started != 12*day || got.deleted != 12*day || got.expires != 42*day || got.event != 12*day {
		t.Errorf("the clock past the newest time: %+v", got)
	}
}

// With no event the catalog saw no time, and an entry carries the clock's, whatever it says: one before 1970 is not
// behind a time nothing recorded.
func TestAnEntryIsDatedTheClocksTimeWithNoEvent(t *testing.T) {
	b := openForOps(t)
	for _, now := range []int64{-5 * day, 0, 3 * day} {
		tx, err := b.sql().BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		date, end, err := dated(t.Context(), tx, now, now+30*day)
		if err != nil || date != now || end != now+30*day {
			t.Errorf("at %d: dated %d until %d, %v", now, date, end, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}
}
