package alerts

import (
	"slices"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
)

// What a disk names past the catalog, as the pass that failed for it said and the daemon gives it to the alert.
const saidOlder = "disk t2: its trash names the operation 9, and the catalog gave none past 7"

// The alert of a catalog older than what a disk holds holds when a pass failed so, count 1, of high priority as a
// guard's: its text gives what the pass said, that the daemon records and writes nothing more, and the rebuild
// (specs.md §9, §23; the maintainer, 2026-12-10). Nothing said, nothing holds.
func TestTheCatalogOlderAlert(t *testing.T) {
	db := newCatalog(t, nil)
	f := &Facts{CatalogOlder: saidOlder}
	if h := Holdings(f); len(h) != 1 || h[0] != (Holding{Key: KeyCatalogOlder, Count: 1}) {
		t.Errorf("holding %+v", h)
	}
	if h := Holdings(&Facts{}); len(h) != 0 {
		t.Errorf("with nothing said, holding %+v", h)
	}
	m, err := Describe(t.Context(), db, f, Holding{Key: KeyCatalogOlder, Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if m.Key != "catalog-older" || m.Priority != priorityHigh || m.Title != "Atoll: the catalog is older than what a disk holds" {
		t.Errorf("%+v", m)
	}
	for _, want := range []string{"What the pass found: " + saidOlder + ".", "a backup of the catalog put back", "each pass of the daemon fails while that disk is there",
		"nothing new is taken in and no copy is made", "a new file is not protected", "atoll catalog rebuild", "Nothing but a rebuild answers it"} {
		if !strings.Contains(m.Body, want) {
			t.Errorf("the text lacks %q: %s", want, m.Body)
		}
	}
}

// A pass that failed so tells of that one condition, and of no other: its alert is worked out alone, the rows of the
// other conditions left as the last pass wrote them, neither ended nor sent again. It is sent once, and again every
// 24 h while passes fail so, saying since when; the pass that succeeds works every condition out, and forgets it with
// no message (specs.md §23).
func TestTheAlertOfAnOlderCatalogIsWorkedOutAlone(t *testing.T) {
	db := newCatalog(t, nil)
	ctx := t.Context()
	const hour = int64(3600e9)
	other := catalog.AlertRow{Key: "disk-missing:t1", FirstNS: hour, SentNS: hour, Count: 1}
	if err := catalog.WriteAlerts(ctx, db, []catalog.AlertRow{other}, nil); err != nil {
		t.Fatal(err)
	}
	rows := func() []catalog.AlertRow {
		t.Helper()
		list, err := catalog.ReadAlerts(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	keys := func(due *Due) string {
		var list []string
		for _, m := range due.Messages {
			list = append(list, m.Key)
		}
		return strings.Join(list, " ")
	}
	// The pass fails: one alert to send, and nothing recorded of it before it goes.
	due, err := PrepareOlder(ctx, db, saidOlder, 2*hour)
	if err != nil {
		t.Fatal(err)
	}
	if keys(due) != KeyCatalogOlder || !strings.Contains(due.Messages[0].Body, saidOlder) || strings.Contains(due.Messages[0].Body, "lasted since") {
		t.Fatalf("to send: %q, %+v", keys(due), due.Messages)
	}
	if got := rows(); !slices.Equal(got, []catalog.AlertRow{other}) {
		t.Errorf("before it went: %+v", got)
	}
	// It did not go: the next pass that fails so has it to send still.
	if again, err := PrepareOlder(ctx, db, saidOlder, 2*hour+1); err != nil || keys(again) != KeyCatalogOlder {
		t.Errorf("not sent yet: %q, %v", keys(again), err)
	}
	// It went: recorded, the other row as it was.
	if err := Record(ctx, db, due, []string{KeyCatalogOlder}); err != nil {
		t.Fatal(err)
	}
	sent := catalog.AlertRow{Key: KeyCatalogOlder, FirstNS: 2 * hour, SentNS: 2 * hour, Count: 1}
	if got := rows(); !slices.Equal(got, []catalog.AlertRow{sent, other}) {
		t.Errorf("once sent: %+v", got)
	}
	// The passes that fail after it send nothing, and write nothing, up to the last moment before 24 h have gone by.
	for _, at := range []int64{2*hour + 1, 25 * hour, 26*hour - 1} {
		due, err = PrepareOlder(ctx, db, saidOlder, at)
		if err != nil || keys(due) != "" || due.RemindNS != 26*hour {
			t.Errorf("at %d, before the reminder: %q, reminded at %d, %v", at, keys(due), due.RemindNS, err)
		}
		if got := rows(); !slices.Equal(got, []catalog.AlertRow{sent, other}) {
			t.Errorf("at %d, before the reminder: %+v", at, got)
		}
	}
	// 24 h after it was sent: again, saying since when; the other condition's own reminder, due as well, is not this
	// pass's to send.
	due, err = PrepareOlder(ctx, db, saidOlder, 26*hour)
	if err != nil || keys(due) != KeyCatalogOlder || !strings.Contains(due.Messages[0].Body, "\nThis has lasted since ") {
		t.Fatalf("the reminder: %q, %v", keys(due), err)
	}
	if err := Record(ctx, db, due, []string{KeyCatalogOlder}); err != nil {
		t.Fatal(err)
	}
	reminded := catalog.AlertRow{Key: KeyCatalogOlder, FirstNS: 2 * hour, SentNS: 26 * hour, Count: 1}
	if got := rows(); !slices.Equal(got, []catalog.AlertRow{reminded, other}) {
		t.Errorf("once reminded: %+v", got)
	}
	// The pass that succeeds works every condition out: the catalog older than a disk no more, forgotten with no
	// message, the disk still missing reminded of.
	f := &Facts{Disks: []jobs.DiskLine{{ID: "t1", Verdict: disks.Verdict{State: disks.Missing}}}}
	due, err = Prepare(ctx, db, f, 27*hour, true)
	if err != nil || keys(due) != "disk-missing:t1" {
		t.Fatalf("the pass that succeeds: %q, %v", keys(due), err)
	}
	if got := rows(); len(got) != 1 || got[0] != other {
		t.Errorf("after the pass that succeeds: %+v", got)
	}
}

// What a pass left unsent is tried with the alert of a pass that failed after it, each recorded as its pass worked it
// out once it goes; an alert of the same key is the later one's, and so is the next reminder.
func TestWhatWaitedIsTriedWithTheAlert(t *testing.T) {
	waited := &Due{RemindNS: 50, Messages: []*Message{{Key: "disk-missing:t1", Title: "old"}, {Key: "pool-full", Title: "full"}},
		rows: map[string]catalog.AlertRow{"disk-missing:t1": {Key: "disk-missing:t1", SentNS: 1}, "pool-full": {Key: "pool-full", SentNS: 1}}}
	older := &Due{RemindNS: 40, Messages: []*Message{{Key: KeyCatalogOlder, Title: "older"}, {Key: "disk-missing:t1", Title: "new"}},
		rows: map[string]catalog.AlertRow{KeyCatalogOlder: {Key: KeyCatalogOlder, SentNS: 2}, "disk-missing:t1": {Key: "disk-missing:t1", SentNS: 2}}}
	titles := func(d *Due) string {
		var list []string
		for _, m := range d.Messages {
			list = append(list, m.Key+"="+m.Title)
		}
		return strings.Join(list, " ")
	}
	both := waited.With(older)
	if got := titles(both); got != "catalog-older=older disk-missing:t1=new pool-full=full" {
		t.Errorf("to send: %s", got)
	}
	if both.RemindNS != 40 || len(both.rows) != 3 || both.rows["disk-missing:t1"].SentNS != 2 || both.rows["pool-full"].SentNS != 1 || both.rows[KeyCatalogOlder].SentNS != 2 {
		t.Errorf("%d, %+v", both.RemindNS, both.rows)
	}
	// Neither is changed, and nothing that waited is the alert alone.
	if titles(waited) != "disk-missing:t1=old pool-full=full" || len(waited.rows) != 2 || titles(older) != "catalog-older=older disk-missing:t1=new" {
		t.Errorf("changed: %s; %s", titles(waited), titles(older))
	}
	var none *Due
	if got := none.With(older); titles(got) != titles(older) || got.RemindNS != 40 || len(got.rows) != 2 {
		t.Errorf("with nothing that waited: %s", titles(got))
	}
	// The next reminder is the later pass's, whatever the one of what waited.
	if got := (&Due{RemindNS: 30}).With(&Due{}); got.RemindNS != 0 || len(got.Messages) != 0 {
		t.Errorf("no reminder of the later: %+v", got)
	}
	if got := (&Due{RemindNS: 30}).With(older); got.RemindNS != 40 || titles(got) != titles(older) {
		t.Errorf("the reminder of what waited due first: %+v", got)
	}
	if !both.Holds(KeyCatalogOlder) || waited.Holds(KeyCatalogOlder) || none.Holds(KeyCatalogOlder) || !waited.Holds("pool-full") {
		t.Errorf("holds: %v %v %v %v", both.Holds(KeyCatalogOlder), waited.Holds(KeyCatalogOlder), none.Holds(KeyCatalogOlder), waited.Holds("pool-full"))
	}
}
