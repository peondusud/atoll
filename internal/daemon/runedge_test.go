package daemon

import (
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/metrics"
	"github.com/peondusud/atoll/internal/notify"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

// A setting the options leave out takes the daemon's own: a check every checkEvery, and the machine's fstab; one given
// is kept. The time zone is the machine's for "local", and the one named else (specs.md §15.13, §24).
func TestReadSettingsFillsWhatIsLeftOut(t *testing.T) {
	for _, tc := range []struct{ zone, want string }{{"local", "Local"}, {"UTC", "UTC"}} {
		c, err := config.Parse([]byte("timezone = \"" + tc.zone + "\"\npool_id = \"p\"\n[view]\nmount = \"/srv/pool\"\n"))
		if err != nil {
			t.Fatal(err)
		}
		s, err := readSettings(c, &Options{})
		if err != nil {
			t.Fatal(err)
		}
		if s.checkEvery != checkEvery || s.fstab != machineSystemd.fstab || s.location.String() != tc.want {
			t.Errorf("%q: a check every %v, fstab %q, zone %v", tc.zone, s.checkEvery, s.fstab, s.location)
		}
		s, err = readSettings(c, &Options{CheckEvery: time.Second, Fstab: "/srv/fstab"})
		if err != nil {
			t.Fatal(err)
		}
		if s.checkEvery != time.Second || s.fstab != "/srv/fstab" {
			t.Errorf("%q, given: a check every %v, fstab %q", tc.zone, s.checkEvery, s.fstab)
		}
	}
}

// With no service manager to tell, the daemon tells none and says nothing of it.
func TestNoServiceManagerIsNothingToSay(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "")
	var said syncBuffer
	l := &loop{log: slog.New(slog.NewTextHandler(&said, nil))}
	l.notify("READY=1")
	if s := said.String(); s != "" {
		t.Errorf("the log:\n%s", s)
	}
}

// The folders a ripe change names are kept for the media servers only while one is set (specs.md §21.5).
func TestTheFoldersChangedAreKeptForTheMediaServersAlone(t *testing.T) {
	for _, servers := range []int{0, 1} {
		grouping, err := watch.NewGrouping(0)
		if err != nil {
			t.Fatal(err)
		}
		l := &loop{grouping: grouping, closed: map[string]bool{}, changed: map[string]bool{}}
		if servers > 0 {
			l.queues = newQueues([]notify.Server{&fakeServer{}}, nil)
		}
		if err := grouping.Add(watch.Event{Disk: "t1", Path: "tv/a/1.mkv", Kind: watch.KindWritten, Origin: watch.OriginUser, AtNS: 1}); err != nil {
			t.Fatal(err)
		}
		l.takeRipe(10)
		if got := len(l.changed); got != servers {
			t.Errorf("%d servers: %d folders kept", servers, got)
		}
	}
}

// A step that fails ends the loop with its error, as a Wake that cannot work out what is due does.
func TestAStepThatFailsEndsTheLoop(t *testing.T) {
	c, folders := lightBench(t)
	l := branchLoop(t, c, folders, nil)
	l.set.rescanEvery = 0
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- l.run(ctx) }()
	select {
	case err := <-ended:
		if err == nil || !strings.Contains(err.Error(), "rescan_every") {
			t.Errorf("the loop ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		cancel()
		t.Fatalf("the loop went on past a step that failed, and ended with %v once stopped", <-ended)
	}
}

// A configuration read again that drops a disk drops what the loop knew of it, and keeps the rest: the disks still
// there, the reading of SMART due, and the debounce, which it says nothing of when it takes the new one (specs.md
// §15.13).
func TestAReloadDropsOnlyTheDisksItDrops(t *testing.T) {
	c, folders := lightBench(t)
	l := branchLoop(t, c, folders, nil)
	var said syncBuffer
	l.log = slog.New(slog.NewTextHandler(&said, nil))
	l.disks = map[string]*diskState{"t1": {state: disks.Online}, "t2": {state: disks.Online}}
	due := int64(42)
	l.smartDue = &due
	fewer := *c
	fewer.Disks = c.Disks[:1]
	l.opt.Load = func() (*config.Config, error) { return &fewer, nil }
	l.reload()
	if got := slices.Sorted(maps.Keys(l.disks)); !slices.Equal(got, []string{"t1"}) {
		t.Errorf("the disks known: %q", got)
	}
	if l.smartDue == nil || *l.smartDue != 42 {
		t.Errorf("the reading of SMART due at %v, want 42", l.smartDue)
	}
	if s := said.String(); strings.Contains(s, "debounce") || !strings.Contains(s, "the configuration was read again") {
		t.Errorf("the log:\n%s", s)
	}
}

// An event the grouping takes is said nothing of.
func TestAnEventTakenIsSaidNothingOf(t *testing.T) {
	c, folders := lightBench(t)
	l := branchLoop(t, c, folders, nil)
	var said syncBuffer
	l.log = slog.New(slog.NewTextHandler(&said, nil))
	l.add(watch.Event{Disk: "t1", Path: "a", Kind: watch.KindWritten, Origin: watch.OriginUser, AtNS: 1})
	if s := said.String(); s != "" {
		t.Errorf("the log:\n%s", s)
	}
}

// What each walk said of a disk is kept, past a disk the pass spared (specs.md §23).
func TestTheLastLinesAreKeptPastADiskSpared(t *testing.T) {
	l := &loop{}
	l.withLastLines(&jobs.Outcome{Disks: []jobs.DiskLine{{ID: "t1", Spared: true}, {ID: "t2", Walked: true}}})
	if got := slices.Sorted(maps.Keys(l.lines)); !slices.Equal(got, []string{"t2"}) {
		t.Errorf("kept the lines of %q", got)
	}
}

// A pass's sink keeps the folders an operation changed, and those where a walk of a disk whose watch may have missed
// them found new copies, past a disk watched all along; with no folders asked for, it keeps none (specs.md §21.5).
func TestThePassSinkKeepsTheFoldersChanged(t *testing.T) {
	s := &passSink{folders: map[string]bool{}, unheard: map[string]bool{"t2": true}}
	if err := s.Disks([]jobs.DiskLine{{ID: "t1", NewFolders: []string{"a"}}, {ID: "t2", NewFolders: []string{"b"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Operation(&jobs.Operation{Kind: jobs.KindTrash, Path: "films/x.mkv", Outcome: trash.OutcomeTrashed}); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(s.folders)); !slices.Equal(got, []string{"b", "films"}) {
		t.Errorf("kept %q", got)
	}
	none := &passSink{}
	if err := none.Operation(&jobs.Operation{Kind: jobs.KindTrash, Path: "films/x.mkv", Outcome: trash.OutcomeTrashed}); err != nil || none.operations != 1 {
		t.Errorf("with no folders asked for: %v, %d operations", err, none.operations)
	}
}

// stepLoop is the loop on bench's disk, more after it, past its first pass and check, the next check an hour away, in
// shadow mode unless apply.
func stepLoop(t *testing.T, more string, apply bool) *loop {
	t.Helper()
	c := bench(t, more)
	real, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	m := &folderDisks{Machine: real, list: c.Disks}
	l := branchLoop(t, c, m, nil)
	l.opt.Apply, l.first, l.smartDue = apply, false, nil
	now := m.Now()
	l.checkDue = now + time.Hour.Nanoseconds()
	l.lastEnd, l.lastFullEnd = &now, &now
	return l
}

// A daemon in shadow mode neither backs the catalog up nor scrubs, inside maintenance.window, after its first pass:
// it sleeps; the same daemon applying has a step to take (specs.md §9, §16).
func TestAShadowDaemonNeitherBacksUpNorScrubs(t *testing.T) {
	l := stepLoop(t, windowAt(-time.Hour), false)
	if stop, err := l.step(stopped(t), t.Context()); err != nil || !stop {
		t.Errorf("in shadow mode, a step taken: %v, %v", stop, err)
	}
	l = stepLoop(t, windowAt(-time.Hour), true)
	if stop, err := l.step(stopped(t), t.Context()); err != nil || stop {
		t.Errorf("applying, no step taken: %v, %v", stop, err)
	}
}

// A step other than a pass, as the read of changed copies, ends the turn other steps have after a pass.
func TestAReadAfterAPassEndsItsTurn(t *testing.T) {
	l := stepLoop(t, windowAt(2*time.Hour), true)
	l.afterPass, l.toRead = true, []jobs.PendingRead{{FileID: 999}}
	if stop, err := l.step(stopped(t), t.Context()); err != nil || stop {
		t.Fatalf("the read not taken: %v, %v", stop, err)
	}
	if l.afterPass {
		t.Error("the turn after a pass goes on past the read")
	}
}

// changedPool is a loop over two disks that each hold a, scanned, copies settling for settle and no guard on
// modifications, with a to read; with change, t1's copy changed first, its time set back unless it is to settle. Its
// log is in said and its metrics in a recorder that counted 5 bytes copied.
func changedPool(t *testing.T, settle string, change bool, said *syncBuffer) (*loop, *folderDisks) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	text := "pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) +
		"\n[defaults]\nsettle = \"" + settle + "\"\n[modifies.mass_guard]\npercent = \"100%\"\n[modifies.day_guard]\npercent = \"100%\"\n"
	for i, id := range []string{"t1", "t2"} {
		mount := filepath.Join(dir, id)
		if err := os.MkdirAll(filepath.Join(mount, "media"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mount, "media", "a"), []byte("a film"), 0o644); err != nil {
			t.Fatal(err)
		}
		text += "[[disk]]\nid = " + strconv.Quote(id) + "\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3" + strconv.Itoa(i) + "\"\nmount = " + strconv.Quote(mount) + "\nfs = \"ext4\"\n"
	}
	c, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	real, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	m := &folderDisks{Machine: real, list: c.Disks}
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := watch.Scan(t.Context(), db, c, m, watch.Options{}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := db.QueryRowContext(t.Context(), "SELECT id FROM files").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if change {
		a := filepath.Join(dir, "t1", "media", "a")
		if err := os.WriteFile(a, []byte("another film"), 0o644); err != nil {
			t.Fatal(err)
		}
		if settle == "0s" {
			past := time.Unix(1_700_000_000, 0)
			if err := os.Chtimes(a, past, past); err != nil {
				t.Fatal(err)
			}
		}
	}
	rec := metrics.NewRecorder("test")
	rec.Update(func(s *metrics.Snapshot) { s.CopiedBytes = 5 })
	return &loop{
		opt: &Options{Machine: m, Config: c, Apply: true, Metrics: rec}, log: slog.New(slog.NewTextHandler(said, nil)),
		set:    &settings{catalog: file, disksByID: map[string]*config.Disk{"t1": &c.Disks[0], "t2": &c.Disks[1]}},
		disks:  map[string]*diskState{"t1": {state: disks.Online, walked: true}, "t2": {state: disks.Online, walked: true}},
		toRead: []jobs.PendingRead{{FileID: id}},
	}, m
}

// The read of changed copies says in the log what it decided, and nothing when it found nothing to decide; it copies
// nothing, and adds nothing to the bytes copied (specs.md §15.4, §15.13, §23.1).
func TestTheReadOfChangedCopiesSaysWhatItDecided(t *testing.T) {
	for _, change := range []bool{true, false} {
		var said syncBuffer
		l, _ := changedPool(t, "0s", change, &said)
		l.readChanged(t.Context())
		if s := said.String(); strings.Contains(s, "changed copies were read") != change || (change && !strings.Contains(s, "decisions=1")) {
			t.Errorf("changed %v: the log:\n%s", change, s)
		}
		l.opt.Metrics.Update(func(s *metrics.Snapshot) {
			if s.CopiedBytes != 5 {
				t.Errorf("changed %v: %d bytes copied, want the 5 from before", change, s.CopiedBytes)
			}
		})
	}
}

// A changed copy that waits to settle brings a pass when it is due, unless one is due sooner (specs.md §15.4).
func TestAChangeThatSettlesBringsAPass(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before time.Duration // the pass due before, from now; 0 for none
		want   time.Duration // the pass due after, about
	}{
		{"none due", 0, time.Hour},
		{"one due later", 2 * time.Hour, time.Hour},
		{"one due sooner", 30 * time.Minute, 30 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var said syncBuffer
			l, m := changedPool(t, "1h", true, &said)
			now := m.Now()
			if tc.before > 0 {
				due := now + tc.before.Nanoseconds()
				l.passDue = &due
			}
			l.readChanged(t.Context())
			if l.passDue == nil {
				t.Fatal("no pass due")
			}
			if got := time.Duration(*l.passDue - now); got < tc.want-time.Minute || got > tc.want+time.Minute {
				t.Errorf("a pass due in %v, want about %v", got, tc.want)
			}
		})
	}
}
