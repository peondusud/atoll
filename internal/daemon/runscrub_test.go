package daemon

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/watch"
)

// scrubbedBench is upsBench's pool with a on both disks, its copies due to a scrub, and a loop that scrubs it with a
// budget of 2 h a stretch, its log in said.
func scrubbedBench(t *testing.T, said *syncBuffer) (*loop, *config.Config, *sql.DB) {
	t.Helper()
	c, m, _ := upsBench(t, "[[rule]]\nlabel = \"all\"\npath = \"**\"\nmode = \"immediate\"\n")
	file, _ := c.Effective()["catalog"].(string)
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for range 2 {
		if _, err := jobs.Run(t.Context(), db, c, m, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(t.Context(), "UPDATE copies SET verified_ns = 1"); err != nil {
		t.Fatal(err)
	}
	l := &loop{opt: &Options{Machine: m, Config: c, Apply: true}, set: &settings{catalog: file, scrubBudget: 2 * time.Hour},
		log: slog.New(slog.NewTextHandler(said, nil))}
	return l, c, db
}

// A slice of the scrub reads within what is left of its stretch's budget: one with nothing left reads nothing and
// leaves the copies due to the next. The next stretch reads them, and says so of each disk; a slice that reads nothing
// says nothing. What each slice takes is added to what its stretch spent (specs.md §15.13, §16).
func TestAScrubSaysWhatItReadAndCountsItsTime(t *testing.T) {
	var said syncBuffer
	l, _, _ := scrubbedBench(t, &said)
	ctx := t.Context()
	l.scrubOpened, l.scrubSpent = 1, 2*time.Hour-time.Nanosecond
	l.scrub(ctx, 1)
	if l.scrubIdle == 1 || strings.Contains(said.String(), "scrubbed") {
		t.Errorf("a slice with nothing of its budget left read everything, idle %d:\n%s", l.scrubIdle, said.String())
	}
	said.Reset()
	l.scrub(ctx, 2)
	got := said.String()
	for _, id := range []string{"t1", "t2"} {
		if !strings.Contains(got, `msg=scrubbed disk=`+id+` copies=1 `) {
			t.Errorf("%s not said scrubbed:\n%s", id, got)
		}
	}
	if l.scrubIdle != 2 {
		t.Errorf("everything read, idle %d", l.scrubIdle)
	}
	said.Reset()
	l.scrubSpent = time.Hour
	l.scrub(ctx, 2)
	if got := said.String(); strings.Contains(got, "scrubbed") {
		t.Errorf("a slice that read nothing:\n%s", got)
	}
	if l.scrubSpent < time.Hour || l.scrubSpent > time.Hour+time.Minute {
		t.Errorf("the stretch spent %v after an hour and a slice", l.scrubSpent)
	}
}

// A scrub that fails, its catalog not there, says so and goes on later, a slice of its stretch's budget spent; one
// stopped as the daemon stops says nothing and spends nothing more (specs.md §15.13).
func TestAScrubThatFailsSaysSoAndSpendsASlice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stopped bool
	}{
		{"failed", false},
		{"stopped", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var said syncBuffer
			l, _, _ := scrubbedBench(t, &said)
			l.set.catalog = filepath.Join(t.TempDir(), "none", "atoll.db")
			ctx, cancel := context.WithCancel(t.Context())
			if tc.stopped {
				cancel()
			}
			defer cancel()
			l.scrubOpened = 1
			l.scrub(ctx, 1)
			failed := strings.Contains(said.String(), "the scrub failed")
			if failed == tc.stopped || (l.scrubSpent >= hashSlice) == tc.stopped {
				t.Errorf("spent %v, the log:\n%s", l.scrubSpent, said.String())
			}
		})
	}
}

// A copy the scrub found corrupt and repaired brings a pass, which sends its alert, whichever disk it is on (specs.md
// §15.13, §16).
func TestAScrubThatRepairedACopyBringsAPass(t *testing.T) {
	var said syncBuffer
	l, c, db := scrubbedBench(t, &said)
	// Other bytes of the same size on t1, its row the times the write gave, as rot that no row tells, verified by a
	// read that began an hour after them (racy-conflict, specs.md §16).
	path := filepath.Join(c.Disks[0].Mount, "media", "a")
	if err := os.WriteFile(path, []byte("z"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := info.Sys().(*syscall.Stat_t)
	if _, err := db.ExecContext(t.Context(), "UPDATE copies SET mtime_ns = ?1, ctime_ns = ?2, verify_began_ns = ?2 + 3600000000000 WHERE disk_id = 't1'",
		info.ModTime().UnixNano(), st.Ctim.Nano()); err != nil {
		t.Fatal(err)
	}
	l.scrub(t.Context(), 1)
	if got := said.String(); !strings.Contains(got, "disk=t1 copies=0 bytes=0 corrupt=1 again=0 repaired=1 ") {
		t.Fatalf("the scrub:\n%s", got)
	}
	if l.passDue == nil {
		t.Error("no pass due")
	}
}

// A slice of the hashes or a backup that fails says so, unless the daemon stops.
func TestAHashOrABackupThatFailsSaysSo(t *testing.T) {
	c := bench(t, "")
	var said syncBuffer
	l := &loop{opt: &Options{Config: c, Apply: true}, set: &settings{catalog: filepath.Join(t.TempDir(), "none", "catalog.db")},
		log: slog.New(slog.NewTextHandler(&said, nil))}
	for _, ctx := range []context.Context{t.Context(), stopped(t)} {
		said.Reset()
		l.hash(ctx, false)
		l.backup(ctx, 1)
		got := said.String()
		for _, s := range []string{"reading new files' hashes failed", "the catalog backup failed"} {
			if strings.Contains(got, s) != (ctx.Err() == nil) {
				t.Errorf("stopping %v: %q said %v:\n%s", ctx.Err() != nil, s, !strings.Contains(got, s), got)
			}
		}
	}
}

// A name a read could not open is kept once, and brings a pass when it is new, whatever comes before it; a disk keeps
// unopenedKept names at most (specs.md §15.13, §23).
func TestWhatCouldNotBeOpenedIsKeptOnceUpToTheLimit(t *testing.T) {
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	l := &loop{opt: &Options{Machine: machine}}
	l.keepUnopened(map[string][]string{"t1": {"b"}})
	l.passDue = nil
	l.keepUnopened(map[string][]string{"t1": {"b", "c"}})
	if !slices.Equal(l.unopened["t1"], []string{"b", "c"}) || l.passDue == nil {
		t.Errorf("kept %v, a pass due %v", l.unopened["t1"], l.passDue)
	}
	many := make([]string, 0, unopenedKept)
	for i := range unopenedKept {
		many = append(many, fmt.Sprintf("x%05d", i))
	}
	l.unopened["t2"] = slices.Clone(many[:unopenedKept-1])
	l.keepUnopened(map[string][]string{"t2": {many[unopenedKept-1], "y"}})
	if kept := l.unopened["t2"]; len(kept) != unopenedKept || slices.Contains(kept, "y") {
		t.Errorf("kept %d names, y among them %v", len(kept), slices.Contains(kept, "y"))
	}
}

// What is still told of as unopened goes on past each disk it leaves: one the configuration no longer lists, one
// missing, and one whose files all open now; whatever order the map gives them in.
func TestWhatStillRefusesIsToldOfPastTheDisksLeft(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(dir, "media", name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list := []config.Disk{{ID: "t1", Mount: dir, Root: "media", FS: names.Ext4}}
	byID := map[string]*config.Disk{"t1": &list[0]}
	states := map[string]*diskState{"t1": {state: disks.Online}}
	for i := range 10 {
		for _, kind := range []string{"missing", "opens"} {
			id := kind + strconv.Itoa(i)
			byID[id] = &config.Disk{ID: id, Mount: dir, Root: "media", FS: names.Ext4}
			states[id] = &diskState{state: disks.Online}
			if kind == "missing" {
				states[id].state = disks.Missing
			}
		}
	}
	m := &refusingDisks{folderDisks: folderDisks{list: list}, refuse: map[string]bool{"a": true}}
	l := &loop{opt: &Options{Machine: m}, set: &settings{disksByID: byID}, disks: states}
	for round := range 20 {
		l.unopened = map[string][]string{"t1": {"a"}}
		for i := range 10 {
			l.unopened["gone"+strconv.Itoa(i)] = []string{"z"}
			l.unopened["missing"+strconv.Itoa(i)] = []string{"a"}
			l.unopened["opens"+strconv.Itoa(i)] = []string{"b"}
		}
		if got := l.stillUnopened(); !maps.EqualFunc(got, map[string][]string{"t1": {"a"}}, slices.Equal[[]string]) {
			t.Fatalf("round %d: told of %v", round, got)
		}
	}
}

// refusingTop is refusingDisks whose top answers as its root does: the files named in refuse answer EACCES to an
// open, whichever way they are reached.
type refusingTop struct{ *refusingDisks }

func (m refusingTop) OpenTop(mount string) (fsx.Dir, error) {
	dir, err := fsx.OpenDir(mount)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return fsx.Fault(dir, func(call, name string) error {
		if call == "openfile" && m.refuse[name] {
			return syscall.EACCES
		}
		return nil
	}), nil
}

// What a scrub could not open is kept as what the hashes could not open, and brings a pass (specs.md §16, §23).
func TestWhatAScrubCouldNotOpenIsKept(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	mount := filepath.Join(dir, "t1")
	if err := os.MkdirAll(filepath.Join(mount, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mount, "media", "b"), []byte("xb"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse([]byte("pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) + "\n" +
		"[[disk]]\nid = \"t1\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3b\"\nmount = " + strconv.Quote(mount) + "\nfs = \"ext4\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	m := &refusingDisks{folderDisks: folderDisks{list: c.Disks}, refuse: map[string]bool{}}
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := watch.Scan(t.Context(), db, c, m, watch.Options{Full: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "UPDATE copies SET verified_ns = 1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	m.refuse["b"] = true
	var said syncBuffer
	l := &loop{
		opt: &Options{Machine: refusingTop{m}, Config: c, Apply: true}, log: slog.New(slog.NewTextHandler(&said, nil)),
		set: &settings{catalog: file, scrubBudget: time.Hour, disksByID: map[string]*config.Disk{"t1": &c.Disks[0]}},
	}
	l.scrub(t.Context(), 1)
	if want := map[string][]string{"t1": {"b"}}; !maps.EqualFunc(l.unopened, want, slices.Equal[[]string]) || l.passDue == nil {
		t.Errorf("kept %v, a pass due %v:\n%s", l.unopened, l.passDue, said.String())
	}
}
