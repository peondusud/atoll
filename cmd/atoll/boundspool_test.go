package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/names"
)

func (b *poolBench) inTrash(disk int, day string, op int64, path string) {
	b.t.Helper()
	full := filepath.Join(b.mounts[disk-1], "Atoll", "trash", day, strconv.FormatInt(op, 10), path)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("trashed"), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func (b *poolBench) reconfigured(from, to string) {
	b.t.Helper()
	text, err := os.ReadFile(b.configPath)
	if err != nil {
		b.t.Fatal(err)
	}
	if !strings.Contains(string(text), from) {
		b.t.Fatalf("no %q in the configuration", from)
	}
	if err := os.WriteFile(b.configPath, []byte(strings.Replace(string(text), from, to, 1)), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func (b *poolBench) opsFrom() int64 {
	b.t.Helper()
	n, err := strconv.ParseInt(b.rawCatalog("SELECT seq FROM sqlite_sequence WHERE name = 'ops'"), 10, 64)
	if err != nil {
		b.t.Fatal(err)
	}
	return n
}

func (b *poolBench) quiet(want int, args ...string) {
	b.t.Helper()
	if code, stdout, stderr := b.atoll(args...); code != want || stderr != "" {
		b.t.Errorf("atoll %s: exit %d, want %d, %q\n%s", strings.Join(args, " "), code, want, stderr, stdout)
	}
}

func (b *poolBench) says(want int, line string, args ...string) {
	b.t.Helper()
	if code, stdout, stderr := b.atoll(args...); code != want || !strings.Contains(stderr, line) {
		b.t.Errorf("atoll %s: exit %d, want %d, %q\n%s", strings.Join(args, " "), code, want, stderr, stdout)
	}
}

func TestARebuildOfAHealthyPoolSaysNothing(t *testing.T) {
	b := newCopiedPool(t, "", "")
	b.ok(exitOK, "disk", "mark", "t1", "--yes")
	b.ok(exitOK, "disk", "mark", "t2", "--yes")
	b.inTrash(1, "2026-01-02", 900, "Films/z.mkv")
	b.inTrash(2, "2026-01-02", 700, "Films/y.mkv")
	marker := filepath.Join(b.mounts[1], "Atoll", layout.MarkerName)
	text, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove(marker), os.Mkdir(marker, 0o700)); err != nil {
		t.Fatal(err)
	}
	b.machine.setAway(b.mounts[1], true)
	code, stdout, stderr := b.atoll("catalog", "rebuild", "--yes", "--json")
	if code != exitPartial || !strings.Contains(stdout, `"ops_after": 900,`) || !strings.Contains(stdout, `"trash_listed": 1,`) {
		t.Errorf("with t2 away: exit %d\n%s", code, stdout)
	}
	if n := strings.Count(stderr, "warning: "); n != 2 || strings.Count(stderr, "warning: disk t2: ") != 2 {
		t.Errorf("with t2 away:\n%s", stderr)
	}
	seen := func(id string) string {
		return b.rawCatalog("SELECT count(*) FROM disks WHERE id = ? AND marker_seen_ns IS NOT NULL", id)
	}
	if seen("t1") != "1" || seen("t2") != "0" {
		t.Errorf("markers seen: t1 %s, t2 %s", seen("t1"), seen("t2"))
	}
	if err := errors.Join(os.Remove(marker), os.WriteFile(marker, text, 0o600)); err != nil {
		t.Fatal(err)
	}
	b.machine.setAway(b.mounts[1], false)
	code, stdout, stderr = b.atoll("catalog", "rebuild", "--yes", "--json")
	if code != exitOK || stderr != "" || !strings.Contains(stdout, `"ops_after": 900,`) || !strings.Contains(stdout, `"trash_listed": 2,`) || !strings.Contains(stdout, `"set_aside": "`) {
		t.Errorf("exit %d, %q\n%s", code, stderr, stdout)
	}
	if from := b.opsFrom(); from < 900 || from >= 1<<32 || seen("t1") != "1" || seen("t2") != "1" {
		t.Errorf("operations from %d", from)
	}
	if err := os.Remove(filepath.Join(b.dir, "catalog.db")); err != nil {
		t.Fatal(err)
	}
	b.reconfigured("id = \"t1\"\n", "id = \"t1\"\nstate = \"failed\"\n")
	code, stdout, stderr = b.atoll("catalog", "rebuild", "--yes", "--json")
	if !strings.Contains(stdout, `"ops_after": 700,`) || !strings.Contains(stdout, `"set_aside": null`) || strings.Count(stderr, "warning: ") != 1 || !strings.Contains(stderr, "cannot be read") {
		t.Errorf("with no catalog and t1 failed: exit %d, %q\n%s", code, stderr, stdout)
	}
	if from := b.opsFrom(); from < 1<<32 {
		t.Errorf("operations from %d", from)
	}
}

func TestARebuildSaysWhyAnEntryIsRenumbered(t *testing.T) {
	b := newCopiedPool(t, "", "")
	b.inTrash(1, "2026-01-02", catalog.MaxNamedID, "first.mkv")
	b.inTrash(2, "2026-01-02", catalog.MaxNamedID, "second.mkv")
	b.inTrash(1, "2026-01-02", catalog.MaxNamedID+1, "past.mkv")
	code, stdout, stderr := b.atoll("catalog", "rebuild", "--yes", "--json")
	if code != exitOK || !strings.Contains(stdout, `"trash_listed": 3,`) {
		t.Fatalf("exit %d, %q\n%s", code, stderr, stdout)
	}
	for _, line := range strings.Split(strings.TrimSpace(stderr), "\n") {
		twice, past := strings.Contains(line, "gives another entry has already"), strings.Contains(line, "is past those a name moves")
		if twice != strings.Contains(line, "second.mkv") || past != strings.Contains(line, "past.mkv") {
			t.Errorf("%s", line)
		}
	}
	if got := b.rawCatalog("SELECT op_id FROM trash WHERE lpath = ?", []byte("first.mkv")); strings.Count(stderr, "note: ") != 2 || got != strconv.FormatInt(catalog.MaxNamedID, 10) {
		t.Errorf("operation %s\n%s", got, stderr)
	}
}

func TestARebuildGoesOnPastADiskItCannotRead(t *testing.T) {
	b := newCopiedPool(t, "", "")
	b.ok(exitOK, "disk", "mark", "t1", "--yes")
	b.ok(exitOK, "disk", "mark", "t2", "--yes")
	b.inTrash(2, "2026-01-01", catalog.MaxNamedID+1, "past.mkv")
	b.inTrash(2, "2026-01-02", 900, "Films/z.mkv")
	rebuilt := func(how string) {
		code, stdout, stderr := b.atoll("catalog", "rebuild", "--yes", "--json")
		seen := b.rawCatalog("SELECT count(*) FROM disks WHERE id = 't2' AND marker_seen_ns IS NOT NULL")
		if !strings.Contains(stdout, `"ops_after": 900,`) || !strings.Contains(stdout, `"trash_listed": 2,`) || seen != "1" {
			t.Errorf("t1 %s: exit %d, marker of t2 seen: %s, %s\n%s", how, code, seen, stderr, stdout)
		}
	}
	b.machine.setAway(b.mounts[0], true)
	rebuilt("away")
	b.machine.setAway(b.mounts[0], false)
	b.reconfigured("id = \"t1\"\n", "id = \"t1\"\nstate = \"failed\"\n")
	rebuilt("failed")
}

func TestInitStartsPastWhatTheDisksName(t *testing.T) {
	b := newPoolBench(t, 3, "")
	b.reconfigured("id = \"t1\"\n", "id = \"t1\"\nstate = \"failed\"\n")
	b.inTrash(1, "2026-01-02", 900, "a")
	b.inTrash(2, "2026-01-02", 800, "a")
	b.inTrash(3, "2026-01-02", 7, "a")
	b.machine.setAway(b.mounts[1], true)
	b.says(exitOK, "warning: disk t2: ", "init")
	if from := b.opsFrom(); from != 7 {
		t.Errorf("operations from %d", from)
	}
	alone := newPoolBench(t, 0, "")
	newMachine = func() (disks.Machine, error) { return nil, errors.New("no machine") }
	alone.quiet(exitOK, "init")
}

func TestVerifySaysWhatADiskHoldsThatTheCatalogDoesNot(t *testing.T) {
	b := newCopiedPool(t, "", "")
	if got, _ := b.json(exitOK, "catalog", "verify")["disks"].([]any); len(got) != 2 {
		t.Errorf("%v", got)
	}
	b.write(1, "new.mkv", "new")
	b.ok(exitPartial, "catalog", "verify")
}

func TestBalanceSaysWhyItMovesNothing(t *testing.T) {
	b := newCopiedPool(t, "", "tags = [\"usb\"]\n")
	b.quiet(exitOK, "balance", "--yes")
	if out := b.ok(exitOK, "balance"); strings.Contains(out, "user copies") {
		t.Errorf("%s", out)
	}
	b.reconfigured("[view]\n", "[[rule]]\nlabel = \"usb\"\npath = \"**\"\ntags = [\"usb\"]\ntags_mode = \"strict\"\n[view]\n")
	if out := b.ok(exitOK, "balance"); !strings.Contains(out, "\n2 user copies break a strict setting too, ") {
		t.Errorf("%s", out)
	}
	if out := b.ok(exitOK, "balance", "--dry-run", "--move-originals"); strings.Contains(out, "user copies") {
		t.Errorf("%s", out)
	}
	b.machine.advance(-40 * 24 * time.Hour)
	b.says(exitOK, "balance: the clock is behind", "balance", "--yes")
	b.says(exitOK, "repair: the clock is behind", "repair", "Films", "--yes")
	b.machine.advance(50 * 24 * time.Hour)
	b.quiet(exitOK, "repair", "Films", "--yes")
	b.reconfigured("[view]\n", "[replication]\nenabled = false\n[view]\n")
	b.says(exitOK, "balance: replication.enabled is false", "balance")
	if out := b.ok(exitOK, "balance"); strings.Contains(out, "user copies") {
		t.Errorf("%s", out)
	}
}

func TestBalanceSaysWhereACopyGoes(t *testing.T) {
	b := newPoolBench(t, 3, "tags = [\"usb\"]\n")
	b.write(1, "Films/a.mkv", "a film")
	b.ok(exitOK, "init")
	b.ok(exitOK, "scan", "--full")
	b.ok(exitOK, "replicate", "Films", "--now")
	b.reconfigured("[view]\n", "[[rule]]\nlabel = \"usb\"\npath = \"**\"\ntags = [\"usb\"]\ntags_mode = \"strict\"\n[view]\n")
	if out := b.ok(exitOK, "balance", "--dry-run"); !strings.Contains(out, "Films/a.mkv (t2 -> t3): ") {
		t.Errorf("%s", out)
	}
}

func TestARepairSaysWhatIsLeft(t *testing.T) {
	b := newCopiedPool(t, "", "")
	b.verifiedAfter(2, "Films/a.mkv", time.Hour)
	b.unreadable()
	b.atoll("scrub")
	b.ok(exitConfirm, "repair", "Films")
	b.ok(exitOK, "repair", "Films", "--dry-run")
	b.machine.setAway(b.mounts[0], true)
	b.ok(exitPartial, "repair", "Films", "--yes")
}

func TestDuplicatesAreCounted(t *testing.T) {
	b := newPoolBench(t, 1, "")
	for i, text := range []string{"four", "four", "four", "ten bytes!", "ten bytes!", "alone"} {
		b.write(1, fmt.Sprintf("d/%d", i), text)
	}
	b.ok(exitOK, "init")
	b.ok(exitOK, "scan", "--full")
	got := b.json(exitOK, "dupes")
	groups, _ := got["groups"].([]any)
	if len(groups) != 2 || got["files"] != float64(5) || got["wasted"] != float64(18) || groups[0].(map[string]any)["wasted"] != float64(10) || groups[1].(map[string]any)["wasted"] != float64(8) {
		t.Errorf("%v", got)
	}
}

func TestADiskIsShownAsItIs(t *testing.T) {
	b := newPoolBench(t, 2, "domain = \"d\"\ntags = [\"a\", \"b\"]\n")
	b.machine.precision = map[string]int64{b.mounts[0]: 100, b.mounts[1]: 1e9}
	b.write(1, "a", "a film")
	b.ok(exitOK, "init")
	b.ok(exitOK, "scan")
	b.ok(exitOK, "disk", "mark", "t1", "--yes")
	one, two := b.json(exitOK, "disk", "show", "t1"), b.json(exitOK, "disk", "show", "t2")
	first, _ := one["depending_first"].([]any)
	if one["domain"] != nil || one["reason"] != nil || one["time_precision_ns"] != float64(100) || one["marker"] == nil || len(first) != 1 {
		t.Errorf("t1: %v", one)
	}
	if two["domain"] != "d" || two["time_precision_ns"] != float64(1e9) || two["marker"] != nil || two["capacity_bytes"] != float64(1<<30) {
		t.Errorf("t2: %v", two)
	}
	b.rawCatalog("UPDATE disks SET time_precision_ns = NULL WHERE id = 't1'")
	b.machine.setAway(b.mounts[0], true)
	if got := b.json(exitOK, "disk", "show", "t1"); got["reason"] == nil || got["marker"] != nil || got["time_precision_ns"] != nil {
		t.Errorf("t1 away: %v", got)
	}
	b.machine.setAway(b.mounts[0], false)
	b.reconfigured("id = \"t1\"\n", "id = \"t1\"\nstate = \"failed\"\n")
	if got := b.json(exitOK, "disk", "show", "t1"); got["marker"] != nil || got["state"] != "failed" {
		t.Errorf("t1 failed: %v", got)
	}
}

func TestADiskCommandThatIsNotAppliedRecordsNothing(t *testing.T) {
	b := newCopiedPool(t, "", "")
	reached := map[string]bool{}
	b.setAt(func(point string) { reached[point] = true })
	b.write(2, "new.mkv", "new")
	b.says(exitOK, "no daemon runs: ", "disk", "remove", "t2", "--evacuate")
	b.machine.setAway(b.mounts[1], true)
	for _, args := range [][]string{{"disk", "remove", "t1"}, {"disk", "remove", "t1", "--dry-run"}} {
		b.atoll(args...)
		if state := b.recorded("t2"); state == "missing" {
			t.Errorf("atoll %s recorded t2 %s", strings.Join(args, " "), state)
		}
	}
	b.machine.setAway(b.mounts[1], false)
	b.says(exitError, "disk fail: ", "disk", "fail", "t2", "--yes")
	b.ok(exitOK, "scan")
	b.ok(exitOK, "disk", "fail", "t2", "--yes")
	b.ok(exitOK, "disk", "remove", "t2", "--yes")
	if reached["remove-dropped"] || !reached["remove-looked"] {
		t.Errorf("%v", reached)
	}
}

func TestAnAnswerADaemonHeardSaysNoMore(t *testing.T) {
	b := newPoolBench(t, 1, "")
	b.ok(exitOK, "init")
	b.ok(exitOK, "scan")
	guard := func(kind string, at int64) {
		t.Helper()
		db, err := catalog.OpenPool(t.Context(), filepath.Join(b.dir, "catalog.db"), "p")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if kind == "modifications" {
			err = catalog.WriteModifyGuardEvent(t.Context(), db, "t1", "", at)
		} else {
			err = catalog.WriteGuardEvent(t.Context(), db, "t1", at)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	now := b.machine.Now()
	for i, before := range []time.Duration{5 * time.Hour, 2 * time.Hour, time.Second} {
		b.rawCatalog("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'modified', ?)", now-int64(before), fmt.Sprintf(`{"disk":"t1","path":"%d"}`, i))
	}
	guard("modifications", now)
	guard("deletions", now)
	list, _ := b.json(exitOK, "guard", "list")["disks"].([]any)
	for _, g := range list {
		if g := g.(map[string]any); g["tripped"] != true || g["window"] != nil || g["kind"] == "modifications" && g["count"] != float64(1) || g["kind"] == "deletions" && g["count"] != float64(0) {
			t.Errorf("%v", g)
		}
	}
	impostor := startImpostor(t, "", "--config", b.configPath, "daemon")
	b.quiet(exitOK, "guard", "confirm", "--disk", "t1", "--kind", "modifications")
	_ = impostor.Wait()
	guard("modifications", b.machine.Now())
	b.quiet(exitOK, "guard", "reject", "--disk", "t1", "--kind", "modifications")
	if got := b.rawCatalog("SELECT group_concat(kind, ' ') FROM (SELECT kind FROM events WHERE kind LIKE 'modify-guard-%' ORDER BY id)"); got != "modify-guard-confirm modify-guard-reject" {
		t.Errorf("%q", got)
	}
}

func TestTheTrashListsAHashWhenItHasOne(t *testing.T) {
	b := newPoolBench(t, 1, "")
	b.ok(exitOK, "init")
	b.inTrash(1, "2026-01-02", 5, "a")
	b.ok(exitOK, "catalog", "rebuild", "--yes")
	hash := func() any {
		t.Helper()
		list, _ := b.json(exitOK, "trash", "list")["entries"].([]any)
		if len(list) != 1 {
			t.Fatalf("%v", list)
		}
		return list[0].(map[string]any)["blake3"]
	}
	if got := hash(); got != nil {
		t.Errorf("%v", got)
	}
	b.rawCatalog("UPDATE trash SET blake3 = zeroblob(32)")
	if got := hash(); got != strings.Repeat("0", 64) {
		t.Errorf("%v", got)
	}
}

func TestAMarkerIsSeenOnTheDiskThatHasBoth(t *testing.T) {
	b := newMarkBench(t, "", true)
	b.seenAs()
	c, err := load(b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		id, uuid string
		want     bool
	}{{"t2", markUUID, true}, {"t2", "other", false}, {"other", markUUID, false}} {
		if seen, err := markerSeen(t.Context(), c, &config.Disk{ID: d.id, UUID: d.uuid}); err != nil || seen != d.want {
			t.Errorf("%+v: %v, %v", d, seen, err)
		}
	}
}

func TestALockedConfigurationNamesTheCatalogLocked(t *testing.T) {
	_, first := apiPool(t, "")
	path, c := apiPool(t, "")
	var stderr bytes.Buffer
	if _, _, _, err := lockedConfig(t.Context(), path, first, &stderr); err == nil || !strings.Contains(err.Error(), "names another catalog") {
		t.Errorf("%v", err)
	}
	_, got, release, err := lockedConfig(t.Context(), path, c, &stderr)
	if err != nil || catalogPath(got) != catalogPath(c) {
		t.Fatalf("%v", err)
	}
	release()
	if err := os.WriteFile(path, []byte("pool_id = 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := lockedConfig(t.Context(), path, c, &stderr); err == nil || strings.Contains(err.Error(), "names another catalog") {
		t.Errorf("%v", err)
	}
}

type sickDisk struct {
	*fakeDisk
	seen disks.DeviceSeen
}

func (f *sickDisk) Device(names.Filesystem, *disks.MountEntry) disks.DeviceSeen { return f.seen }

func TestADiskIsAddedAsItsDeviceSays(t *testing.T) {
	b := newMarkBench(t, "", true)
	text, c, err := readConfig(b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(t.TempDir(), "new")
	mustMkdir(t, filepath.Join(mount, "media"))
	id := &disks.Identity{ID: "9c8b7a6d-5e4f-4321-8765-0fedcba98765", TimePrecisionNS: 1}
	add := func(options []string, seen disks.DeviceSeen, args *diskAddArgs) (*diskAdding, error) {
		args.mount = mount
		var stderr bytes.Buffer
		return checkDiskAdd(t.Context(), c, &sickDisk{&fakeDisk{mount: mount, fsType: "ext4", options: options}, seen}, text, args, &stderr)
	}
	for _, seen := range []disks.DeviceSeen{{Device: disks.DeviceOK}, {Device: disks.DeviceUnreadable, Identity: id}} {
		if _, err := add([]string{"rw"}, seen, &diskAddArgs{}); err == nil || !strings.Contains(err.Error(), "cannot be read as ext4") {
			t.Errorf("%+v: %v", seen, err)
		}
	}
	good := disks.DeviceSeen{Device: disks.DeviceOK, Identity: id}
	a, err := add([]string{"rw"}, good, &diskAddArgs{})
	if err != nil || a.out.Disk.Domain != nil || a.out.Disk.Reason != nil {
		t.Fatalf("%+v, %v", a, err)
	}
	if a, err = add([]string{"ro"}, good, &diskAddArgs{domain: "d"}); err != nil || a.out.Disk.Domain == nil || *a.out.Disk.Domain != "d" || a.out.Disk.Reason == nil || *a.out.Disk.Reason == "" {
		t.Fatalf("%+v, %v", a, err)
	}
}

func TestADiskIsRefusedPastOnesThatCannotBeLookedAt(t *testing.T) {
	dir := t.TempDir()
	c := &config.Config{Disks: []config.Disk{{ID: "a", UUID: "a", Mount: "/a"}, {ID: "b", UUID: "b", Mount: "/b"}, {ID: "c", UUID: "c", Mount: "/c"}}}
	m := &topoDisk{fakeDisk: &fakeDisk{mount: dir}, others: []string{"/b", "/c"}, immutable: true,
		physical: map[string][]string{"new": {"sdb"}, "a": {"sda"}, "c": {"sdb"}}, physErr: map[string]error{"b": errors.New("no")}}
	a := &diskAdding{disk: &config.Disk{ID: "n", UUID: "new", Mount: dir}, machine: m, stderr: &bytes.Buffer{}}
	if err := a.checkTopology(c, &disks.MountEntry{}); err == nil || !strings.Contains(err.Error(), `disk "c"`) {
		t.Errorf("%v", err)
	}
}

func TestTheAPIsServersStopOnceTheyAnswered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	_, c := apiPool(t, "[api]\nsocket = "+strconv.Quote(path)+"\n")
	a := newTestAPI(t, c)
	m := &slowMounts{Machine: a.machine, entered: make(chan struct{}, 8), release: make(chan struct{})}
	a.machine = m
	var log syncLog
	a.log = slog.New(slog.NewTextHandler(&log, nil))
	stop := a.start(t.Context(), c)
	var answered atomic.Bool
	go func() {
		client := socketClient(path)
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://atoll/v1/disks", http.NoBody)
		if resp, err := client.Do(req); err == nil {
			_ = resp.Body.Close()
			answered.Store(resp.StatusCode == http.StatusOK)
		}
	}()
	<-m.entered
	go func() {
		time.Sleep(200 * time.Millisecond)
		close(m.release)
	}()
	began := time.Now()
	stop()
	if waited := time.Since(began); waited < 150*time.Millisecond {
		t.Errorf("stopped in %v, a request under way", waited)
	}
	for range 100 {
		if answered.Load() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !answered.Load() || strings.Contains(log.String(), "level=WARN") {
		t.Errorf("answered %v:\n%s", answered.Load(), log.String())
	}
}

func TestAStatusOfAnotherExecutableIsNotTold(t *testing.T) {
	conf := configFile(t, t.TempDir(), "atoll.toml")
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(other, self, 0o700); err != nil { //nolint:gosec // an executable
		t.Fatal(err)
	}
	was := os.Args[0]
	os.Args[0] = other
	p := startImpostor(t, "", "--config", conf, "daemon")
	os.Args[0] = was
	if told, err := tellDaemonsOf(conf, []uint32{uint32(os.Geteuid())}); told != 0 || err != nil { //nolint:gosec // an account's number, never negative
		t.Errorf("%d told, %v", told, err)
	}
	_ = p.Process.Kill()
}
