package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/disks"
)

// A command that opens the catalog under its lock says on standard error, once, that the clock guard stands, with the
// clock's time and the newest time the catalog saw; with the clock at that time, it says nothing (specs.md §15.6).
// Nothing else told someone at a terminal why a pass decided nothing and a purge took nothing.
func TestACommandSaysThatTheClockIsBehind(t *testing.T) {
	p := newGuardedPool(t, clockBase())
	was := newMachine
	newMachine = func() (disks.Machine, error) { return p.m, nil }
	t.Cleanup(func() { newMachine = was })
	newest := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	db := p.open(t)
	if _, err := db.ExecContext(t.Context(), "INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", newest.UnixNano()); err != nil {
		t.Fatal(err)
	}
	p.close(t, db)
	purge := func() (code int, stderr string) {
		t.Helper()
		var out, errs bytes.Buffer
		code = run([]string{"--config", p.configPath, "trash", "purge", "--yes", "--json"}, &out, &errs)
		return code, errs.String()
	}
	const said = "atoll: warning: the clock ("
	p.m.now.Store(newest.Add(-90 * time.Minute).UnixNano())
	code, stderr := purge()
	if code != exitOK || strings.Count(stderr, said) != 1 ||
		!strings.Contains(stderr, "the clock (2031-01-02T01:34:05Z) is behind the newest time the catalog saw (2031-01-02T03:04:05Z)") ||
		!strings.Contains(stderr, "timedatectl") {
		t.Fatalf("the clock behind: exit %d, standard error %q", code, stderr)
	}
	p.m.now.Store(newest.UnixNano())
	if code, stderr := purge(); code != exitOK || strings.Contains(stderr, said) {
		t.Fatalf("the clock at the newest time: exit %d, standard error %q", code, stderr)
	}
}

// A clock once ahead left events dated ahead: set right, it is behind them, and the clock guard stands until it gets
// there, a year later here. atoll catalog rebuild keeps that time, as nothing tells a clock that was ahead from one set
// back, and the guard stands after it (flaw 95 of conformance/models/README.md); with --clock-was-ahead, the user's
// word, it makes a catalog that holds no such time, the only way out but to wait (specs.md §15.6): the commands no
// longer say that the clock is behind, and what the trash held is still there, dated as its folder says.
func TestARebuildEndsTheGuardOfAClockOnceAhead(t *testing.T) {
	b := newCopiedPool(t, "", "[deletes.mass_guard]\npercent = \"100%\"\n")
	const year = 365 * 24 * time.Hour
	// A deletion decided while the clock was a year ahead.
	b.machine.advance(year)
	if err := os.Remove(filepath.Join(b.mounts[0], "media", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	b.json(exitOK, "daemon", "--until-idle")
	b.machine.advance(time.Minute)
	b.json(exitOK, "daemon", "--until-idle")
	if entries, _ := b.json(exitOK, "trash", "list")["entries"].([]any); len(entries) != 1 {
		t.Fatalf("trash before the clock is set right: %v", entries)
	}
	// The clock set right.
	b.machine.advance(-year)
	const said = "atoll: warning: the clock ("
	code, _, stderr := b.atoll("trash", "purge", "--yes", "--json")
	if code != exitOK || strings.Count(stderr, said) != 1 {
		t.Fatalf("the clock set right, behind what the catalog saw: exit %d, standard error %q", code, stderr)
	}
	if out := b.json(exitOK, "catalog", "rebuild", "--yes"); out["done"] != true || out["trash_listed"] != float64(1) {
		t.Fatalf("rebuild: %v", out)
	}
	if code, _, stderr := b.atoll("trash", "purge", "--yes", "--json"); code != exitOK || strings.Count(stderr, said) != 1 {
		t.Fatalf("rebuilt without --clock-was-ahead: exit %d, standard error %q", code, stderr)
	}
	if out := b.json(exitOK, "catalog", "rebuild", "--yes", "--clock-was-ahead"); out["done"] != true || out["trash_listed"] != float64(1) {
		t.Fatalf("rebuild --clock-was-ahead: %v", out)
	}
	code, stdout, stderr := b.atoll("trash", "purge", "--yes", "--json")
	if code != exitOK || strings.Contains(stderr, said) || !strings.Contains(stdout, `"entries": []`) {
		t.Fatalf("once rebuilt: exit %d, %s, standard error %q", code, stdout, stderr)
	}
	// The entry keeps the date its folder gives it, of the clock that was ahead: nothing purges it before its time.
	if entries, _ := b.json(exitOK, "trash", "list")["entries"].([]any); len(entries) != 1 {
		t.Errorf("trash once rebuilt: %v", entries)
	}
}
