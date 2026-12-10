package alerts

import (
	"slices"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/jobs"
)

// The clock guard's alert holds while the wall clock, as the alerts are worked out, is earlier than the newest time
// the catalog saw, the latest of its events: count 1, both times in its text, with what waits and what ends it
// (specs.md §15.6, §23). A clock at that time, or with no event to be behind, holds nothing.
func TestTheClockBehindAlert(t *testing.T) {
	db := newCatalog(t, nil)
	c, err := config.Parse([]byte("pool_id = \"p\"\ncatalog = \"/srv/catalog.db\"\n[view]\nmount = \"/srv/pool\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	const hour = int64(3600e9)
	holds := func(now int64) (*Facts, bool) {
		t.Helper()
		f, err := Gather(t.Context(), db, c, now, &jobs.Outcome{}, &Refused{})
		if err != nil {
			t.Fatal(err)
		}
		return f, slices.Contains(Holdings(f), Holding{Key: KeyClock, Count: 1})
	}
	if f, held := holds(0); held || f.ClockNewestNS != 0 || f.ClockNowNS != 0 {
		t.Errorf("no event: %+v", f)
	}
	for _, ts := range []int64{2 * hour, 5 * hour, 3 * hour} {
		if _, err := db.ExecContext(t.Context(), "INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", ts); err != nil {
			t.Fatal(err)
		}
	}
	for _, now := range []int64{5 * hour, 5*hour + 1, 9 * hour} {
		if f, held := holds(now); held || f.ClockNewestNS != 0 || f.ClockNowNS != 0 {
			t.Errorf("the clock at %d, not behind: %+v", now, f)
		}
	}
	f, held := holds(5*hour - 1)
	if !held || f.ClockNewestNS != 5*hour || f.ClockNowNS != 5*hour-1 {
		t.Fatalf("the clock a nanosecond behind: held %v, %+v", held, f)
	}
	f, held = holds(hour + 62e9)
	if !held {
		t.Fatal("the clock four hours behind holds nothing")
	}
	m, err := Describe(t.Context(), db, f, Holding{Key: KeyClock, Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if m.Key != KeyClock || m.Priority != priorityHigh || m.Title != "Atoll: the clock is behind" {
		t.Errorf("%+v", m)
	}
	for _, want := range []string{"The clock says 1970-01-01 01:01:02 UTC,", "the catalog saw, 1970-01-01 05:00:00 UTC:", "judges no changed copy",
		"takes nothing from the trash for its age", "dated the later time", "timedatectl", "atoll catalog rebuild"} {
		if !strings.Contains(m.Body, want) {
			t.Errorf("the text lacks %q: %s", want, m.Body)
		}
	}
	// Another condition's count is its own.
	if h := Holdings(&Facts{Files: &catalog.FileAlerts{ByState: map[string]int64{}}, ClockNewestNS: 7}); len(h) != 1 || h[0] != (Holding{Key: KeyClock, Count: 1}) {
		t.Errorf("%+v", h)
	}
}
