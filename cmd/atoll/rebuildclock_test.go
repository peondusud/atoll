package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Flaw 95 of conformance/models/README.md, the maintainer's remedy "keep the time" (2026-12-15): `atoll catalog
// rebuild` keeps the newest time the old catalog saw, in its event `rebuild`, dated that time when later than the
// clock, so that the clock guard stands as before the rebuild (specs.md §9, §15.6): a new file's copy waits, and
// `atoll replicate --now` queues it and exits with 3. Before, the rebuilt catalog had no event of before, and so no
// guard: the copy was made with a change time stamped by a clock behind. With --clock-was-ahead, the user's word that
// the old catalog's time came from a clock that was ahead, it keeps nothing of it, and the copy is made.
func TestARebuildWhileTheClockIsBehindKeepsTheGuard(t *testing.T) {
	for _, ahead := range []bool{false, true} {
		b := newCopiedPool(t, "", "")
		newest, err := strconv.ParseInt(b.rawCatalog("SELECT MAX(ts_ns) FROM events"), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		// The clock set back a day behind the newest time the catalog saw, that of the copies made.
		b.machine.advance(-32 * 24 * time.Hour)
		args := []string{"catalog", "rebuild", "--yes"}
		if ahead {
			args = append(args, "--clock-was-ahead")
		}
		b.json(exitOK, args...)
		kept := b.rawCatalog("SELECT count(*) FROM events WHERE kind = 'rebuild' AND ts_ns = ?", newest)
		if want := map[bool]string{false: "1", true: "0"}[ahead]; kept != want {
			t.Errorf("clock was ahead %v: %s events rebuild at the old catalog's newest time, want %s", ahead, kept, want)
		}
		b.write(1, "Films/c.mkv", "a new film")
		b.atoll("scan", "--full")
		code, _, _ := b.atoll("replicate", "Films/c.mkv", "--now")
		_, err = os.Stat(filepath.Join(b.mounts[1], "media", "Films", "c.mkv"))
		if made := err == nil; made != ahead || code != map[bool]int{false: exitConfirm, true: exitOK}[ahead] {
			t.Errorf("clock was ahead %v: the copy made %v, replicate exited with %d", ahead, made, code)
		}
	}
}
