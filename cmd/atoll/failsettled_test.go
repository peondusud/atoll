package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
)

// failedInConfig says whether the configuration marks a disk failed.
func (b *poolBench) failedInConfig(id string) bool {
	b.t.Helper()
	text, err := os.ReadFile(b.configPath)
	if err != nil {
		b.t.Fatal(err)
	}
	c, err := config.Parse(text)
	if err != nil {
		b.t.Fatal(err)
	}
	for i := range c.Disks {
		if c.Disks[i].ID == id {
			return c.Disks[i].State == config.DiskFailed
		}
	}
	b.t.Fatalf("the configuration has no disk %s", id)
	return false
}

// settledPair makes the file a.mkv on t1 and its replica on t2, in sync, the guards letting the pool's only file
// change or go (specs.md §15.6).
func settledPair(t *testing.T) *poolBench {
	t.Helper()
	b := newPoolBench(t, 2, "[defaults]\nreplicas = 1\n[deletes.mass_guard]\npercent = \"100%\"\n"+
		"[modifies.mass_guard]\npercent = \"100%\"\n[modifies.day_guard]\npercent = \"100%\"\n")
	b.write(1, "Films/a.mkv", "a film")
	b.ok(exitOK, "init")
	b.ok(exitOK, "daemon", "--until-idle")
	b.machine.advance(time.Hour)
	b.ok(exitOK, "daemon", "--until-idle")
	if got := b.read(2, "Films/a.mkv"); got != "a film" {
		t.Fatalf("t2 holds %q, not the replica", got)
	}
	return b
}

// pastTheWrites moves the bench's clock past the modification times the tests' writes got, the machine's own, so that
// a change there is settle old, and lets the daemon decide what waits.
func (b *poolBench) pastTheWrites() {
	b.t.Helper()
	b.machine.mu.Lock()
	b.machine.now = time.Now().Add(time.Hour).UnixNano()
	b.machine.mu.Unlock()
	for range 3 {
		b.machine.advance(time.Hour)
		b.atoll("daemon", "--until-idle")
	}
}

// refusedFail runs disk fail of a disk whose look finds what waits for a decision, with --yes, --dry-run and alone:
// each refuses, with exit 1, and the disk stays as it was.
func (b *poolBench) refusedFail(id, why string) {
	b.t.Helper()
	for _, extra := range [][]string{{"--yes"}, {"--dry-run"}, nil} {
		args := append([]string{"disk", "fail", id}, extra...)
		code, stdout, stderr := b.atoll(args...)
		if code != exitError || b.failedInConfig(id) || !strings.Contains(stderr, why) {
			b.t.Fatalf("atoll %s: exit %d, %s failed %v, want a refusal saying %q\n%s%s", strings.Join(args, " "), code, id,
				b.failedInConfig(id), why, stdout, stderr)
		}
	}
}

// Flaw 66 of the TLA+ models, fixed with fail-settled, the maintainer's remedy of 2026-12-08 (conformance/models/
// README.md, specs.md §18, §25): a change the user made on a disk, directly or through mergerfs, whose first branch is
// that disk's, and that no pass decided yet, keeps disk fail from marking the disk failed; the daemon decides it with
// the disk in service, the new version copied to the other disk, and disk fail then goes through.
func TestAFailWaitsForAChangeMadeThereToBeDecided(t *testing.T) {
	b := settledPair(t)
	b.write(1, "Films/a.mkv", "the user's edit")
	b.refusedFail("t1", "1 copies changed, moved, absent or unread")
	b.pastTheWrites()
	if got := b.read(2, "Films/a.mkv"); got != "the user's edit" {
		t.Fatalf("t2 holds %q once the change is decided", got)
	}
	b.json(exitOK, "disk", "fail", "t1", "--yes")
	if !b.failedInConfig("t1") {
		t.Error("t1 not failed once nothing waits there")
	}
}

// fail-settled: a deletion the user made on the disk, as mergerfs's epall makes it there while the other disk is
// away, waits for its decision; once the daemon propagated it, the disk goes failed.
func TestAFailWaitsForADeletionMadeThereToBeDecided(t *testing.T) {
	b := settledPair(t)
	if err := os.Remove(filepath.Join(b.mounts[0], "media", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	b.refusedFail("t1", "1 copies changed, moved, absent or unread")
	b.pastTheWrites()
	if got := b.read(2, "Films/a.mkv"); got != "absent" {
		t.Fatalf("t2 holds %q once the deletion is decided", got)
	}
	b.json(exitOK, "disk", "fail", "t1", "--yes")
	if !b.failedInConfig("t1") {
		t.Error("t1 not failed once nothing waits there")
	}
}

// fail-settled: a file new to the catalog, as one saved through mergerfs onto the disk, waits for a pass to take it in,
// so that disk fail counts it among what only that disk holds, or a replica made elsewhere first.
func TestAFailWaitsForAFileNewThere(t *testing.T) {
	b := settledPair(t)
	b.write(1, "Films/b.mkv", "a new film")
	b.refusedFail("t1", "1 files new to the catalog")
	b.pastTheWrites()
	if got := b.read(2, "Films/b.mkv"); got != "a new film" {
		t.Fatalf("t2 holds %q once the new file is taken in", got)
	}
	b.json(exitOK, "disk", "fail", "t1", "--yes")
}

// fail-settled: a deletion a pass found, whose clock runs for deletes.debounce, waits for its decision as one no pass
// looked at does: the look finds the copy absent, and counts its clock; the disk stays in service until the daemon
// decides.
func TestAFailWaitsForACopyWhoseClockRuns(t *testing.T) {
	b := settledPair(t)
	if err := os.Remove(filepath.Join(b.mounts[0], "media", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	b.ok(exitOK, "daemon", "--until-idle")
	if got := b.read(2, "Films/a.mkv"); got != "a film" {
		t.Fatalf("t2 holds %q, the deletion decided before its debounce", got)
	}
	b.refusedFail("t1", "0 files new to the catalog, 1 copies changed, moved, absent or unread, and 1 copies whose clock runs")
	b.machine.advance(time.Hour)
	b.ok(exitOK, "daemon", "--until-idle")
	if got := b.read(2, "Films/a.mkv"); got != "absent" {
		t.Fatalf("t2 holds %q once the deletion is decided", got)
	}
	b.json(exitOK, "disk", "fail", "t1", "--yes")
}

// fail-settled: a look at the disk that fails with EIO says nothing of what waits there (invariant 4): the disk stays
// in service, as disk remove keeps one; once it reads, disk fail goes through.
func TestAFailWhoseLookFailsIsRefused(t *testing.T) {
	b := settledPair(t)
	b.machine.mu.Lock()
	b.machine.fail = func(mount, call, _ string) error {
		if mount == b.mounts[0] && (call == "names" || call == "stat") {
			return syscall.EIO
		}
		return nil
	}
	b.machine.mu.Unlock()
	b.refusedFail("t1", "could not be looked at")
	b.machine.mu.Lock()
	b.machine.fail = nil
	b.machine.mu.Unlock()
	b.json(exitOK, "disk", "fail", "t1", "--yes")
}

// fail-settled, its limit: a disk missing cannot be looked at, and disk fail gives up what waits there (specs.md §18):
// the change made there before it went stays on it, and the other copy keeps the version it held.
func TestAFailOfADiskMissingGivesUpWhatWaitsThere(t *testing.T) {
	b := settledPair(t)
	b.write(1, "Films/a.mkv", "the user's edit")
	b.machine.setAway(b.mounts[0], true)
	b.json(exitOK, "disk", "fail", "t1", "--yes")
	if !b.failedInConfig("t1") {
		t.Fatal("t1 missing not failed")
	}
	b.pastTheWrites()
	if got := b.read(2, "Films/a.mkv"); got != "a film" {
		t.Errorf("t2 holds %q, the change of a failed disk taken in", got)
	}
	if got := b.read(1, "Films/a.mkv"); got != "the user's edit" {
		t.Errorf("t1 holds %q, its change lost", got)
	}
}
