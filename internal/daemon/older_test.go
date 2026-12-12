package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/alerts"
	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/metrics"
	"github.com/peondusud/atoll/internal/watch"
)

// passFailures counts the passes the daemon's log says failed.
type passFailures struct {
	mu sync.Mutex
	n  int
}

func (h *passFailures) Enabled(context.Context, slog.Level) bool { return true }
func (h *passFailures) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "the pass failed" {
		h.mu.Lock()
		h.n++
		h.mu.Unlock()
	}
	return nil
}
func (h *passFailures) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *passFailures) WithGroup(string) slog.Handler      { return h }
func (h *passFailures) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.n
}

// A daemon whose pass fails as the catalog is older than what a disk holds records nothing more, and must reach its
// user (specs.md §9, §23; the maintainer, 2026-12-10): it raises the alert catalog-older, of high priority, with what
// the pass said, once; the passes that fail after it send nothing more, and the metrics tell of it. The pass that
// succeeds, that disk naming nothing past the catalog any more, forgets it with no message, so that a pass that fails
// so again raises it again, as one that begins.
func TestAnOlderCatalogIsAnAlert(t *testing.T) {
	const title = "Atoll: the catalog is older than what a disk holds | 4"
	var mu sync.Mutex
	var got, texts []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		got = append(got, r.Header.Get("Title")+" | "+r.Header.Get("Priority"))
		texts = append(texts, string(body))
	}))
	defer srv.Close()
	sent := func() ([]string, []string) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got), slices.Clone(texts)
	}
	c, m, _ := upsBench(t, "[alerts]\nntfy = "+strconv.Quote(srv.URL+"/atoll")+"\n")
	failed := &passFailures{}
	rec := metrics.NewRecorder("test")
	reload := make(chan struct{})
	passes := make(chan []string, 256)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Config: c, Machine: m, Apply: true, Log: slog.New(failed), CheckEvery: time.Hour, Inotify: true, Metrics: rec,
			Reload: reload, Load: func() (*config.Config, error) { return c, nil },
			OnPass: func(because []string, _ *jobs.Outcome) { passes <- because }})
	}()
	reloaded := func(what string) {
		t.Helper()
		select {
		case reload <- struct{}{}:
		case <-time.After(30 * time.Second):
			t.Fatalf("the daemon takes no reload %s", what)
		}
	}
	pass := func(why string) {
		t.Helper()
		deadline := time.After(30 * time.Second)
		for {
			select {
			case because := <-passes:
				if slices.Contains(because, why) {
					return
				}
			case <-deadline:
				t.Fatalf("no pass because %s", why)
			}
		}
	}
	tells := func() bool {
		text, err := rec.Text()
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(text), `atoll_alert{alert="catalog-older",disk=""} 1`)
	}
	pass(BecauseStart)
	eventually(t, "no copy", func() bool { return exists(filepath.Join(c.Disks[1].Mount, "media", "a")) })
	if s, _ := sent(); len(s) != 0 || failed.count() != 0 || tells() {
		t.Fatalf("before any name: sent %q, %d passes failed, the metrics tell of it: %v", s, failed.count(), tells())
	}

	// The second disk's trash names an operation the catalog never gave: each pass that looks at it fails.
	named := filepath.Join(c.Disks[1].Mount, "Atoll", "trash", "2026-12-10")
	if err := os.MkdirAll(filepath.Join(named, "999999"), 0o755); err != nil {
		t.Fatal(err)
	}
	reloaded("with the name")
	eventually(t, "no alert", func() bool { s, _ := sent(); return len(s) > 0 })
	s, bodies := sent()
	if !slices.Equal(s, []string{title}) {
		t.Fatalf("sent: %q", s)
	}
	for _, want := range []string{"disk t2: its trash names the operation 999999", "each pass of the daemon fails while that disk is there", "atoll catalog rebuild"} {
		if !strings.Contains(bodies[0], want) {
			t.Errorf("the text lacks %q: %s", want, bodies[0])
		}
	}
	if strings.Contains(bodies[0], "lasted since") {
		t.Errorf("the first alert says since when: %s", bodies[0])
	}
	if !tells() {
		t.Error("the metrics do not tell of it")
	}
	// Two passes more fail so: nothing more is sent.
	failsAgain := func(what string) {
		t.Helper()
		before := failed.count()
		reloaded(what)
		eventually(t, "no pass failed "+what, func() bool { return failed.count() > before })
	}
	failsAgain("a second time")
	failsAgain("a third time")
	// The loop runs a pass once it is done with the one before: as a fourth fails, the two before it are done with,
	// their alerts too.
	failsAgain("a fourth time")
	if s, _ := sent(); !slices.Equal(s, []string{title}) {
		t.Errorf("after passes that failed again: %q", s)
	}

	// The name gone, the pass succeeds: nothing is sent, and the metrics tell of it no more.
	if err := os.RemoveAll(named); err != nil {
		t.Fatal(err)
	}
	for len(passes) > 0 {
		<-passes
	}
	reloaded("the name gone")
	pass(BecauseReload)
	if s, _ := sent(); !slices.Equal(s, []string{title}) || tells() {
		t.Errorf("after the pass that succeeds: %q, the metrics tell of it: %v", s, tells())
	}

	// Named again: it begins again, and is sent as one that begins.
	if err := os.MkdirAll(filepath.Join(named, "999999"), 0o755); err != nil {
		t.Fatal(err)
	}
	reloaded("named again")
	eventually(t, "no second alert", func() bool { s, _ := sent(); return len(s) > 1 })
	s, bodies = sent()
	if !slices.Equal(s, []string{title, title}) || strings.Contains(bodies[1], "lasted since") {
		t.Errorf("sent: %q; %s", s, bodies[1])
	}
	// The loop records an alert once it went, then takes its next step: as one more pass fails, that one is recorded.
	// Stopped between the two, a daemon records nothing, and its next start sends the alert as one that begins.
	failsAgain("once the alert went again")
	if s, _ := sent(); !slices.Equal(s, []string{title, title}) {
		t.Errorf("after one more pass that failed: %q", s)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	file, _ := c.Effective()["catalog"].(string)
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := catalog.ReadAlerts(t.Context(), db)
	if err != nil || len(rows) != 1 || rows[0].Key != "catalog-older" || rows[0].Count != 1 || rows[0].FirstNS != rows[0].SentNS {
		t.Errorf("recorded %+v, %v", rows, err)
	}
}

// Once a pass failed as the catalog is older than what a disk holds, each pass looks at that disk, one whose every
// reason is events or due too, which spared it, watched all along and heard of nothing: each fails as that one did,
// and the alert stands, until a pass walks that disk (specs.md §9, §15.13, §23). Before, the pass tried a minute
// after the one that failed looked at no disk, ended, and forgot the alert a minute after it was sent.
func TestEachPassLooksAtTheDiskThatToldAnOlderCatalog(t *testing.T) {
	c := bench(t, "[[disk]]\nid = \"t2\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c40\"\nmount = \"/mnt/t2\"\nfs = \"ext4\"\n")
	file, _ := c.Effective()["catalog"].(string)
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	l := &loop{opt: &Options{Machine: machine, Config: c, Apply: true}, set: &settings{catalog: file}, log: slog.New(slog.DiscardHandler),
		disks: map[string]*diskState{"t1": newDiskState(disks.Online), "t2": newDiskState(disks.Online)}}
	for _, st := range l.disks {
		st.watched = true
	}
	l.walked("t1")
	l.walked("t2")
	walks := func(because string) string {
		scope := l.scope([]string{because})
		for id, looking := range scope {
			if len(looking.Names) != 0 {
				t.Errorf("%s is looked at by names", id)
			}
		}
		return strings.Join(slices.Sorted(maps.Keys(scope)), " ")
	}
	if got := walks(BecauseDue) + walks(BecauseEvents); got != "" || l.scope([]string{BecauseDue}) == nil {
		t.Fatalf("before any failure, a pass walks %q", got)
	}
	l.alertOlder(t.Context(), &watch.OlderError{Disk: "t2", Names: "disk t2: its trash names the operation 9, and the catalog gave none past 7"})
	if due, events := walks(BecauseDue), walks(BecauseEvents); due != "t2" || events != "t2" {
		t.Errorf("after the pass that failed, a pass walks %q, %q", due, events)
	}
	// A disk the configuration no longer has is no disk to walk; another reason walks every disk, as ever.
	l.alertOlder(t.Context(), &watch.OlderError{Disk: "t9", Names: "disk t9: its links name the file 6, and the catalog gave none past 5"})
	if got := walks(BecauseDue); got != "t2" || l.scope([]string{BecauseReload}) != nil {
		t.Errorf("with a disk the configuration does not have, a pass walks %q", got)
	}
	// A pass walked it: its names told nothing, and it is spared again.
	l.walked("t2")
	if got := walks(BecauseDue) + walks(BecauseEvents); got != "" {
		t.Errorf("once walked, a pass walks %q", got)
	}
}

// askedKeys is a channel that keeps the key of each alert it is asked to send, and takes one only when it is up.
type askedKeys struct {
	up   *bool
	keys *[]string
}

func (askedKeys) Name() string { return "alerts.ntfy" }
func (a askedKeys) Send(_ context.Context, m *alerts.Message) error {
	*a.keys = append(*a.keys, m.Key)
	if *a.up {
		return nil
	}
	return errors.New("unreachable")
}

// The alert of a catalog older than what a disk holds waits as any alert does when it does not go (specs.md §23): it
// is tried again alone, with what an earlier pass left unsent, and not by each pass that fails, a minute apart; once
// sent, the passes that fail after it leave what waits as it is.
func TestTheAlertOfAnOlderCatalogWaitsAsAnyAlert(t *testing.T) {
	const found = "disk t1: its trash names the operation 9, and the catalog gave none past 7"
	c := bench(t, "")
	file, _ := c.Effective()["catalog"].(string)
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	up, keys := false, []string{}
	l := &loop{opt: &Options{Machine: machine, Config: c, Apply: true}, set: &settings{catalog: file, channels: []alerts.Channel{askedKeys{&up, &keys}}},
		log: slog.New(slog.DiscardHandler)}
	waits := func() string {
		if l.unsent == nil {
			return ""
		}
		var list []string
		for _, m := range l.unsent.Messages {
			list = append(list, m.Key)
		}
		return strings.Join(list, " ")
	}
	recorded := func() string {
		t.Helper()
		db, err := catalog.OpenPool(t.Context(), file, "p")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		rows, err := catalog.ReadAlerts(t.Context(), db)
		if err != nil {
			t.Fatal(err)
		}
		var list []string
		for _, r := range rows {
			list = append(list, r.Key)
		}
		return strings.Join(list, " ")
	}
	// The last pass left an alert unsent, its server down; then a pass fails as the catalog is older than a disk: its
	// alert is tried at once, and waits with the other.
	l.sendAlerts(t.Context(), &alerts.Due{Messages: []*alerts.Message{{Key: "pool-full"}}})
	l.alertOlder(t.Context(), &watch.OlderError{Disk: "t1", Names: found})
	if got := strings.Join(keys, " "); got != "pool-full catalog-older" || waits() != "catalog-older pool-full" || l.alertTries != 2 || l.alertDue == nil {
		t.Fatalf("asked %q, waiting %q, %d tries, tried again at %v", got, waits(), l.alertTries, l.alertDue)
	}
	// The passes that fail after it, a minute apart, do not try it again: its own try comes.
	due := *l.alertDue
	l.alertOlder(t.Context(), &watch.OlderError{Disk: "t1", Names: found})
	l.alertOlder(t.Context(), &watch.OlderError{Disk: "t1", Names: found})
	if got := strings.Join(keys, " "); got != "pool-full catalog-older" || waits() != "catalog-older pool-full" || l.alertTries != 2 || *l.alertDue != due {
		t.Errorf("asked %q, waiting %q, %d tries, tried again at %d, was %d", got, waits(), l.alertTries, *l.alertDue, due)
	}
	if got := recorded(); got != "" {
		t.Errorf("recorded before it went: %q", got)
	}
	// The server back, both go at that try, and the alert is recorded as sent.
	up = true
	l.resendAlerts(t.Context())
	if got := strings.Join(keys, " "); got != "pool-full catalog-older catalog-older pool-full" || waits() != "" || l.alertDue != nil || l.alertTries != 0 {
		t.Errorf("asked %q, waiting %q, %d tries", got, waits(), l.alertTries)
	}
	if got := recorded(); got != "catalog-older" {
		t.Errorf("recorded once sent: %q", got)
	}
	// Once sent, a pass that fails so has nothing to send: what another pass left unsent meanwhile waits as it did.
	up = false
	l.sendAlerts(t.Context(), &alerts.Due{Messages: []*alerts.Message{{Key: "pool-full"}}})
	due, asks := *l.alertDue, len(keys)
	l.alertOlder(t.Context(), &watch.OlderError{Disk: "t1", Names: found})
	if len(keys) != asks || waits() != "pool-full" || l.alertTries != 1 || l.alertDue == nil || *l.alertDue != due {
		t.Errorf("asked %q, waiting %q, %d tries", keys[asks:], waits(), l.alertTries)
	}
}

// With its server up, the alert goes at once with what an earlier pass left unsent, and nothing waits any more; an
// alert that cannot be worked out, the catalog not to be opened, is said in the log and left to the next pass that
// fails so, what waited kept as it was, and a daemon that is stopping says nothing of it.
func TestTheAlertOfAnOlderCatalogGoesWithWhatWaited(t *testing.T) {
	const found = "disk t1: its trash names the operation 9, and the catalog gave none past 7"
	c := bench(t, "")
	file, _ := c.Effective()["catalog"].(string)
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	up, keys := false, []string{}
	log := &strings.Builder{}
	l := &loop{opt: &Options{Machine: machine, Config: c, Apply: true}, set: &settings{catalog: file, channels: []alerts.Channel{askedKeys{&up, &keys}}},
		log: slog.New(slog.NewTextHandler(log, nil))}
	l.sendAlerts(t.Context(), &alerts.Due{Messages: []*alerts.Message{{Key: "pool-full"}}})
	if l.unsent == nil || l.alertDue == nil {
		t.Fatalf("nothing waits: %+v, %v", l.unsent, l.alertDue)
	}
	// The catalog cannot be opened: nothing is asked, what waited stays, and the log says so.
	due := *l.alertDue
	l.set.catalog = filepath.Join(t.TempDir(), "none", "none.db")
	l.alertOlder(t.Context(), &watch.OlderError{Disk: "t1", Names: found})
	const said = "the alert of a catalog older than a disk could not be worked out"
	if len(keys) != 1 || l.unsent == nil || len(l.unsent.Messages) != 1 || l.alertDue == nil || *l.alertDue != due || strings.Count(log.String(), said) != 1 {
		t.Fatalf("asked %q, waiting %+v, tried again at %v:\n%s", keys, l.unsent, l.alertDue, log)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	l.alertOlder(gone, &watch.OlderError{Disk: "t1", Names: found})
	if len(keys) != 1 || l.unsent == nil || strings.Count(log.String(), said) != 1 {
		t.Errorf("a daemon that stops: asked %q, waiting %+v:\n%s", keys, l.unsent, log)
	}
	// The catalog there and the server up: both go, in key order, and nothing waits.
	l.set.catalog = file
	up = true
	before := machine.Now()
	l.alertOlder(t.Context(), &watch.OlderError{Disk: "t1", Names: found})
	if got := strings.Join(keys, " "); got != "pool-full catalog-older pool-full" || l.unsent != nil || l.alertDue != nil || l.alertTries != 0 {
		t.Errorf("asked %q, waiting %+v, tried again at %v, %d tries", got, l.unsent, l.alertDue, l.alertTries)
	}
	// It is recorded as begun and sent at the time of the pass that failed.
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := catalog.ReadAlerts(t.Context(), db)
	if err != nil || len(rows) != 1 || rows[0].Key != "catalog-older" || rows[0].FirstNS < before || rows[0].FirstNS > machine.Now() || rows[0].SentNS != rows[0].FirstNS || rows[0].Count != 1 {
		t.Errorf("recorded %+v, %v, between %d and %d", rows, err, before, machine.Now())
	}
}

// The metrics tell of a catalog older than what a disk holds once, beside what the last pass worked out, whether or
// not a channel is set (specs.md §23.1); with no channel the table stays as it is, so that a channel set later hears
// of it, and a daemon in shadow mode sends nothing and records nothing (§15.13).
func TestTheAlertOfAnOlderCatalogWithNoChannelOrInShadowMode(t *testing.T) {
	const found = "disk t1: its trash names the operation 9, and the catalog gave none past 7"
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		apply   bool
		channel bool
	}{{"no channel", true, false}, {"shadow mode", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			c := bench(t, "")
			file, _ := c.Effective()["catalog"].(string)
			up, keys := true, []string{}
			rec := metrics.NewRecorder("test")
			rec.Update(func(s *metrics.Snapshot) { s.Alerts = []metrics.Alert{{Key: "disk-missing:t1", Count: 1}} })
			set := &settings{catalog: file}
			if tc.channel {
				set.channels = []alerts.Channel{askedKeys{&up, &keys}}
			}
			l := &loop{opt: &Options{Machine: machine, Config: c, Apply: tc.apply, Metrics: rec}, set: set, log: slog.New(slog.DiscardHandler)}
			l.alertOlder(t.Context(), &watch.OlderError{Disk: "t1", Names: found})
			l.alertOlder(t.Context(), &watch.OlderError{Disk: "t1", Names: found})
			text, err := rec.Text()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(text), `atoll_alert{alert="catalog-older",disk=""} 1`) != 1 || !strings.Contains(string(text), `atoll_alert{alert="disk-missing",disk="t1"} 1`) {
				t.Errorf("the metrics:\n%s", text)
			}
			db, err := catalog.OpenPool(t.Context(), file, "p")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if rows, err := catalog.ReadAlerts(t.Context(), db); err != nil || len(rows) != 0 || len(keys) != 0 || l.unsent != nil {
				t.Errorf("recorded %+v, %v; asked %q; waiting %+v", rows, err, keys, l.unsent)
			}
		})
	}
}

// A pass that fails as the catalog is older than what a disk holds holds the next back, for events, due and the
// rescan: 5 min after the first, twice as long after each, up to 1 h, as an alert that did not go is tried again, since
// each would read the disks again to fail the same way (specs.md §9; the maintainer, 2026-12-12). One that fails
// otherwise is tried again a minute later, and holds nothing back.
func TestAPassFailingForAnOlderCatalogHoldsTheNextBackLongerEachTime(t *testing.T) {
	c := bench(t, "")
	file, _ := c.Effective()["catalog"].(string)
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	l := &loop{opt: &Options{Machine: machine, Config: c, Apply: true, Metrics: metrics.NewRecorder("test")}, set: &settings{catalog: file},
		log: slog.New(slog.DiscardHandler)}
	older := &watch.OlderError{Disk: "t1", Names: "disk t1: its trash names the operation 9, and the catalog gave none past 7"}
	const end = int64(1_800_000_000_000_000_000)
	for i, want := range []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour} {
		l.passFailed(t.Context(), end, fmt.Errorf("look: %w", older))
		if l.passHeld == nil || *l.passHeld != end+want.Nanoseconds() || l.passDue == nil || *l.passDue != *l.passHeld {
			t.Fatalf("failure %d: held until %v, due %v; want both %s after it ended", i+1, l.passHeld, l.passDue, want)
		}
	}
	l.passFailed(t.Context(), end, errors.New("catalog: database is locked"))
	if l.passHeld != nil || l.passDue == nil || *l.passDue != end+time.Minute.Nanoseconds() {
		t.Errorf("a pass that failed otherwise: held until %v, due %v; want nothing held, due a minute later", l.passHeld, l.passDue)
	}
	// What fails so again goes on from where it was: the catalog is no less older for a failure of another kind.
	l.passFailed(t.Context(), end, older)
	if l.passHeld == nil || *l.passHeld != end+time.Hour.Nanoseconds() {
		t.Errorf("failing so again: held until %v, want an hour after it ended", l.passHeld)
	}
}
