package daemon

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
)

// While the clock guard stands, each pass of the daemon says so in its log, with the newest time the catalog saw
// (specs.md §15.6): the alert says it once, the log at each pass. A pass with the clock right says nothing of it.
func TestEachPassUnderTheClockGuardSaysSoInTheLog(t *testing.T) {
	c, u := syncedBench(t, "1m", false)
	l := branchLoop(t, c, u, &fakeMergerfs{})
	var said bytes.Buffer
	l.log = slog.New(slog.NewTextHandler(&said, nil))
	ctx := t.Context()
	const line = "the clock is behind the newest time the catalog saw"
	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	if strings.Contains(said.String(), line) {
		t.Fatalf("a pass with the clock right says the guard stands:\n%s", said.String())
	}
	// The catalog saw a time an hour later than the clock: an event a clock right then stamped.
	newest := time.Unix(0, u.Now()).Add(time.Hour).Truncate(time.Second)
	db, err := catalog.OpenPool(ctx, l.set.catalog, "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", newest.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for pass := range 2 {
		said.Reset()
		l.pass(ctx, []string{BecauseRescan})
		got := said.String()
		if strings.Count(got, line) != 1 || !strings.Contains(got, "newest="+newest.UTC().Format(time.RFC3339)) {
			t.Errorf("pass %d under the guard logs:\n%s", pass+1, got)
		}
	}
}
