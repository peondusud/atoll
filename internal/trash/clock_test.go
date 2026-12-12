package trash

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// purgeNow purges in one go, as atoll trash purge --yes does, with --older-than when olderThan is given.
func (b *bench) purgeNow(olderThan *time.Duration) ([]EntryItem, *Summary) {
	b.t.Helper()
	s, err := Open(b.t.Context(), b.db, b.config, b, true)
	if err != nil {
		b.t.Fatal(err)
	}
	defer s.Close()
	var items []EntryItem
	summary, err := s.Purge(b.t.Context(), olderThan, func(i *EntryItem) error {
		items = append(items, *i)
		return nil
	})
	if err != nil {
		b.t.Fatal(err)
	}
	if err := s.Finish(b.t.Context()); err != nil {
		b.t.Fatal(err)
	}
	return items, summary
}

// While the wall clock is behind the newest time the catalog saw, the clock guard stands, and nothing leaves the trash
// for its age: not by the daemon's slices, not in one go, not with --older-than, and a purge is not due (specs.md
// §15.6, §17). A clock set back says nothing of what has reached its time. What goes for room still goes, and once the
// clock is at that time, what has reached its time goes as ever.
func TestNothingLeavesTheTrashForItsAgeWhileTheClockIsBehind(t *testing.T) {
	b := trashed(t, "b", "c", "d", "e", "f")
	b.exec("UPDATE trash SET expires_ns = 1")
	// The catalog saw a time an hour past the clock: the clock was set back.
	newest := b.Now() + int64(time.Hour)
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", newest)
	s, err := Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if at, behind := s.ClockBehind(); !behind || at != newest {
		t.Errorf("the session: the newest time %d, behind %v", at, behind)
	}
	s.Close()
	if due, err := PurgeDue(t.Context(), b.db, b.config, b.Now()); err != nil || due {
		t.Fatalf("a purge is due with the clock behind: %v, %v", due, err)
	}
	if items, summary, left := b.until(b.Now() + int64(time.Minute)); len(items) != 0 || left || summary.Bytes != 0 {
		t.Fatalf("the slices: %+v, %+v, left %v", items, summary, left)
	}
	if items, summary := b.purgeNow(nil); len(items) != 0 || summary.ClockHeld != 6 || summary.Bytes != 0 {
		t.Fatalf("a purge in one go: %+v, %+v", items, summary)
	}
	none := time.Duration(0)
	if items, summary := b.purgeNow(&none); len(items) != 0 || summary.ClockHeld != 6 {
		t.Fatalf("a purge with --older-than: %+v, %+v", items, summary)
	}
	if got := b.count("SELECT count(*) FROM trash"); got != 6 {
		t.Fatalf("%d entries left, want all six", got)
	}
	// roomFor makes the trash one that may hold so many bytes, 5 % of its disk: a session records the capacity it finds.
	roomFor := func(bytes int64) {
		t.Helper()
		b.capacity = 20 * bytes
		s, err := Open(t.Context(), b.db, b.config, b, false)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
		if due, err := PurgeDue(t.Context(), b.db, b.config, b.Now()); err != nil || !due {
			t.Fatalf("a purge for room is due: %v, %v", due, err)
		}
	}
	const byDate = "SELECT group_concat(op_id, ',') FROM (SELECT op_id FROM trash ORDER BY deleted_ns)"
	all := strings.Split(b.text(byDate), ",")
	oldestGone := func(left int) {
		t.Helper()
		if got, want := b.text(byDate), strings.Join(all[len(all)-left:], ","); got != want {
			t.Fatalf("the entries left: %s, want the %d newest, %s", got, left, want)
		}
	}
	// Room for four: the two oldest go for room, by the daemon's slices, and the guard holds the four left.
	roomFor(4)
	items, _, left := b.until(b.Now() + int64(time.Minute))
	if len(items) != 2 || left || items[0].Why != "max-size" || items[1].Why != "max-size" || items[0].Outcome != OutcomePurged {
		t.Fatalf("the slices, for room: %+v, left %v", items, left)
	}
	oldestGone(4)
	// Room for two: a purge in one go takes two more for room, and says that the guard held the two left, not those
	// it took.
	roomFor(2)
	items, summary := b.purgeNow(nil)
	if len(items) != 2 || items[0].Why != "max-size" || items[1].Why != "max-size" || summary.ClockHeld != 2 || summary.Bytes != 2 {
		t.Fatalf("a purge in one go, for room: %+v, %+v", items, summary)
	}
	oldestGone(2)
	if items, summary := b.purgeNow(nil); len(items) != 0 || summary.ClockHeld != 2 {
		t.Fatalf("a purge in one go, the room made: %+v, %+v", items, summary)
	}
	// The clock gets there: the guard ends, and what has reached its time goes.
	b.elapsed += int64(time.Hour)
	s, err = Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, behind := s.ClockBehind(); behind {
		t.Error("the clock at the newest time is behind")
	}
	s.Close()
	if due, err := PurgeDue(t.Context(), b.db, b.config, b.Now()); err != nil || !due {
		t.Fatalf("a purge is due once the clock is there: %v, %v", due, err)
	}
	items, summary, _ = b.until(b.Now() + int64(time.Minute))
	if len(items) != 2 || items[0].Why != "expired" || summary.ClockHeld != 0 {
		t.Fatalf("once the clock is there: %+v, %+v", items, summary)
	}
	if got := b.count("SELECT count(*) FROM trash"); got != 0 {
		t.Errorf("%d entries left", got)
	}
}

// A copy sent to the trash while the clock is behind is dated the newest time the catalog saw, with its whole
// retention from there (specs.md §15.6, §17.1): dated the clock's, it had reached its time, or nearly, once the clock
// was right, and the first purge took what the user had a retention to take back.
func TestWhatGoesToTheTrashWhileTheClockIsBehindKeepsItsRetention(t *testing.T) {
	b := newBench(t)
	b.addFiles("b")
	const year = 365 * 24 * int64(time.Hour)
	newest := b.Now() + year
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", newest)
	b.prune()
	if got := b.count(fmt.Sprintf("SELECT count(*) FROM trash WHERE deleted_ns = %d AND expires_ns = %d", newest, newest+30*24*int64(time.Hour))); got != 2 {
		t.Fatalf("%d entries dated the newest time with 30 days from there, want both", got)
	}
	// The clock set right, a day past that time: nothing has reached its time.
	b.elapsed += year + 24*int64(time.Hour)
	if due, err := PurgeDue(t.Context(), b.db, b.config, b.Now()); err != nil || due {
		t.Fatalf("a purge is due a day later: %v, %v", due, err)
	}
	if items, summary := b.purgeNow(nil); len(items) != 0 || summary.ClockHeld != 0 {
		t.Fatalf("a purge a day later: %+v, %+v", items, summary)
	}
}

// A run reads the clock guard once, as its session opens. An event another process writes meanwhile, as the view's
// writer journals one without the catalog's lock, carries a time later than the session's, which read the clock
// first: that is no clock behind, and the purge goes on (specs.md §15.6). The purge read the guard again with the
// session's time, found that event later, took nothing and exited with 3.
func TestAnEventWrittenDuringAPurgeIsNoClockBehind(t *testing.T) {
	b := trashed(t, "b")
	b.exec("UPDATE trash SET expires_ns = 1")
	s, err := Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'view', '{}')", b.Now()+int64(time.Second))
	var items []EntryItem
	summary, err := s.Purge(t.Context(), nil, func(i *EntryItem) error {
		items = append(items, *i)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Why != "expired" || items[0].Outcome != OutcomePurged || summary.ClockHeld != 0 {
		t.Fatalf("%+v, %+v", items, summary)
	}
	if err := s.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
}
