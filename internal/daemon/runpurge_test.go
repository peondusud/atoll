package daemon

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/alerts"
	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/metrics"
)

// trashedBench is syncedBench's pool once a modification went through the daemon's passes: a changed on t1, the
// version its copy on t2 held in the trash, which a purge for room may take, as a file's last copy it may not. Its
// clock runs ahead as the test adds; its log is said.
func trashedBench(t *testing.T, said *syncBuffer) (*loop, *ahead, *config.Config) {
	t.Helper()
	c, u := syncedBench(t, "1s", false)
	m := &ahead{unpluggable: u}
	l := branchLoop(t, c, m, &fakeMergerfs{})
	l.log = slog.New(slog.NewTextHandler(said, nil))
	ctx := t.Context()
	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	if err := os.WriteFile(filepath.Join(c.Disks[0].Mount, "media", "a"), []byte("version 2"), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		m.by.Add(11 * time.Minute.Nanoseconds())
		l.pass(ctx, []string{BecauseRescan})
		for len(l.toRead) > 0 {
			l.readChanged(ctx)
		}
		db, err := catalog.OpenPool(ctx, l.set.catalog, "p")
		if err != nil {
			t.Fatal(err)
		}
		var n int
		err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM trash WHERE disk_id = 't2'").Scan(&n)
		if cerr := db.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return l, m, c
		}
	}
	t.Fatalf("nothing in t2's trash:\n%s", said.String())
	return nil, nil, nil
}

// The daemon's purge after a pass says nothing while nothing in the trash is due. Once its entry is due, it says what
// it purged, and, as every run that may write, records its look at the folders the operations journaled since the
// last look left, such as another process's (specs.md §15.13, §17, §17.5).
func TestThePurgeSaysWhatItPurgedAndRecordsItsLookAtTheFolders(t *testing.T) {
	var said syncBuffer
	l, m, c := trashedBench(t, &said)
	if got := said.String(); strings.Contains(got, "the trash was purged") || strings.Contains(got, "the trash could not be read") {
		t.Errorf("with nothing due:\n%s", got)
	}
	said.Reset()
	ctx := t.Context()
	db, err := catalog.OpenPool(ctx, l.set.catalog, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// An operation journaled since the pass, as the view's.
	if _, err := db.ExecContext(ctx, "INSERT INTO ops(disk_id, kind, path, path2, file_key, started_ns, state) VALUES ('t1', 'trash', x'7a', x'7a', '9:9', 0, 'done')"); err != nil {
		t.Fatal(err)
	}
	m.by.Add(31 * 24 * time.Hour.Nanoseconds())
	if l.purgeSlice(ctx, db) {
		t.Error("entries left")
	}
	if got := said.String(); !strings.Contains(got, `msg="the trash was purged" entries=1 `) {
		t.Errorf("its retention past:\n%s", got)
	}
	left, err := os.ReadDir(filepath.Join(c.Disks[1].Mount, "Atoll", "trash"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("t2's trash still holds %d names", len(left))
	}
	through, err := catalog.FoldersTidiedThrough(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if highest, err := catalog.HighestOp(ctx, db); err != nil || through != highest {
		t.Errorf("the folders looked at through operation %d, the journal's last %d (%v)", through, highest, err)
	}
}

// A purge whose catalog cannot be read says so, and leaves nothing pending.
func TestThePurgeSaysWhenTheTrashCannotBeRead(t *testing.T) {
	c := bench(t, "")
	file, _ := c.Effective()["catalog"].(string)
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	var said syncBuffer
	l := &loop{opt: &Options{Config: c, Machine: machine, Apply: true}, log: slog.New(slog.NewTextHandler(&said, nil))}
	if l.purgeSlice(t.Context(), db) {
		t.Error("entries left")
	}
	if got := said.String(); !strings.Contains(got, "the trash could not be read") {
		t.Errorf("the log:\n%s", got)
	}
}

// A trash over its limit is told of, unless a purge still under way will bring it back under (specs.md §23).
func TestATrashAPurgeUnderWayBringsUnderItsLimitIsNotFull(t *testing.T) {
	var said syncBuffer
	l, _, _ := trashedBench(t, &said)
	l.opt.Metrics = metrics.NewRecorder("test")
	ctx := t.Context()
	db, err := catalog.OpenPool(ctx, l.set.catalog, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// t2's trash, the 9 bytes of a's first version, holds more than 5% of a capacity of 10 bytes.
	if _, err := db.ExecContext(ctx, "UPDATE disks SET capacity_bytes = 10"); err != nil {
		t.Fatal(err)
	}
	for _, pending := range []bool{false, true} {
		l.purgePending = pending
		l.prepareAlerts(ctx, db, &jobs.Outcome{}, &alerts.Refused{})
		full := false
		l.opt.Metrics.Update(func(s *metrics.Snapshot) {
			full = slices.ContainsFunc(s.Alerts, func(a metrics.Alert) bool { return a.Key == alerts.KeyTrashFull+"t2" })
		})
		if full == pending {
			t.Errorf("a purge under way %v: t2's trash told of as full %v", pending, full)
		}
	}
	if got := said.String(); strings.Contains(got, "the alerts could not be worked out") {
		t.Errorf("the log:\n%s", got)
	}
}

// An alert that does not go says so in the log; with nothing sent, nothing is recorded. A try again with nothing kept
// to send sends nothing and keeps the count of tries (specs.md §23).
func TestAnAlertNotSentIsSaidAndNothingRecorded(t *testing.T) {
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	var said syncBuffer
	up := false
	// No catalog where it is said to be: a record would fail, and say so.
	l := &loop{
		opt: &Options{Machine: machine}, log: slog.New(slog.NewTextHandler(&said, nil)),
		set: &settings{catalog: filepath.Join(t.TempDir(), "none", "catalog.db"), channels: []alerts.Channel{recovering{&up}}},
	}
	l.sendAlerts(t.Context(), &alerts.Due{Messages: []*alerts.Message{{Key: "files-corrupt"}}})
	if got := said.String(); !strings.Contains(got, "an alert could not be sent") || strings.Contains(got, "could not be recorded") {
		t.Errorf("the log:\n%s", got)
	}
	for _, kept := range []*alerts.Due{nil, {}} {
		l.unsent, l.alertTries = kept, 3
		l.resendAlerts(t.Context())
		if l.alertTries != 3 {
			t.Errorf("kept %+v: %d tries", kept, l.alertTries)
		}
	}
	// A daemon that stops says nothing of an alert that could not go.
	said.Reset()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	l.sendAlerts(ctx, &alerts.Due{Messages: []*alerts.Message{{Key: "files-corrupt"}}})
	if got := said.String(); strings.Contains(got, "an alert could not be sent") {
		t.Errorf("stopping:\n%s", got)
	}
}
