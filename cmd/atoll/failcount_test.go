package main

import (
	"testing"
	"time"
)

// The maintainer's decision of 2026-12-09 (specs.md §25; DONE.md): what atoll disk fail says depends on the disk it
// marks is counted as disk remove counts it, from a confirmation of every disk but a failed one, where it was counted
// from the states the last pass left in the catalog. The file x1 is on t1 and t2: while t1 is unplugged, or its device
// fails every read behind a mount that answers, with no pass since, the file depends on t2, and disk fail says so
// before --yes, which is what the user reads to decide. What it says has no copy elsewhere is, as the schema of its
// output has it, the files with no copy ok or surplus on another disk, there or not: t1 still holds one. The check
// records nothing, and refuses nothing more.
func TestAFailCountsFromWhatTheDisksHoldNow(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lose  func(b *poolBench, lost bool)
		reads int
	}{
		// Nothing is mounted there: the confirmation stops at its mount check.
		{"unplugged", func(b *poolBench, lost bool) { b.machine.setAway(b.mounts[0], lost) }, 0},
		{"its reads failing", func(b *poolBench, lost bool) { b.machine.setUnread(b.mounts[0], lost) }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newPoolBench(t, 2, "[defaults]\nreplicas = 0\n")
			b.write(1, "Films/a.mkv", "a film")
			b.write(2, "Films/a.mkv", "a film")
			b.ok(exitOK, "init")
			b.ok(exitOK, "daemon", "--until-idle")
			b.machine.advance(time.Hour)
			b.ok(exitOK, "daemon", "--until-idle")
			counts := func(out map[string]any) [2]float64 {
				depending, _ := out["depending"].(float64)
				only, _ := out["only_there"].(float64)
				return [2]float64{depending, only}
			}
			// Every disk there: t2's copy is the surplus one, and nothing depends on it.
			if got := counts(b.json(exitOK, "disk", "fail", "t2", "--dry-run")); got != [2]float64{0, 0} {
				t.Fatalf("every disk there, depending and only there: %v", got)
			}
			tc.lose(b, true)
			before := b.machine.readsOf(b.mounts[0])
			if got := counts(b.json(exitOK, "disk", "fail", "t2", "--dry-run")); got != [2]float64{1, 0} {
				t.Errorf("t1 %s, the dry run says depending and only there %v, want 1 and 0", tc.name, got)
			}
			if got := b.machine.readsOf(b.mounts[0]) - before; got != tc.reads {
				t.Errorf("the dry run read t1 past the cache %d times, want %d", got, tc.reads)
			}
			if got := b.recorded("t1"); got != "online" {
				t.Errorf("the dry run recorded t1 %s", got)
			}
			// Without --yes it asks, with the same counts.
			if got := counts(b.json(exitConfirm, "disk", "fail", "t2")); got != [2]float64{1, 0} {
				t.Errorf("t1 %s, asking, it says depending and only there %v, want 1 and 0", tc.name, got)
			}
			if b.failedInConfig("t2") {
				t.Fatal("t2 marked failed without --yes")
			}
			// It gives up what depends on the disk whatever does: nothing more is refused.
			out := b.json(exitOK, "disk", "fail", "t2", "--yes")
			if got := counts(out); got != [2]float64{1, 0} || out["done"] != true {
				t.Errorf("t1 %s, with --yes: %v", tc.name, out)
			}
			if !b.failedInConfig("t2") {
				t.Error("t2 is not marked failed")
			}
		})
	}
}

// A failed disk counts for nothing and is never read by the count of another's disk fail.
func TestAFailCountReadsNoFailedDisk(t *testing.T) {
	b := threeCopies(t)
	b.json(exitOK, "disk", "fail", "t3", "--yes")
	before := b.machine.readsOf(b.mounts[2])
	out := b.json(exitOK, "disk", "fail", "t2", "--dry-run")
	if got := b.machine.readsOf(b.mounts[2]) - before; got != 0 {
		t.Errorf("t3, failed, was read past the cache %d times", got)
	}
	// x2 on t1 and t2 once t3 counts for nothing: the file depends on t2, and t1 holds a copy.
	if out["depending"] != float64(1) || out["only_there"] != float64(0) {
		t.Errorf("depending %v, only there %v, want 1 and 0", out["depending"], out["only_there"])
	}
}
