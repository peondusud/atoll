package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A rebuild of the catalog lists the disks' trash again, so that what a deletion sent there can still come back; the
// backup of the catalog says which disks took a copy (specs.md §9, §17).
func TestARebuildListsTheTrashAgain(t *testing.T) {
	b := newCopiedPool(t, "", "[deletes.mass_guard]\npercent = \"100%\"\n[maintenance]\ncatalog_on_disks = true\n")
	if err := os.Remove(filepath.Join(b.mounts[0], "media", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	b.json(exitOK, "daemon", "--until-idle")
	b.machine.advance(time.Minute)
	b.json(exitOK, "daemon", "--until-idle")
	if entries, _ := b.json(exitOK, "trash", "list")["entries"].([]any); len(entries) != 1 {
		t.Fatalf("trash before the rebuild: %v", entries)
	}
	if out := b.ok(exitOK, "catalog", "backup"); !strings.Contains(out, "disk t1: copied") || !strings.Contains(out, "disk t2: copied") {
		t.Errorf("catalog backup:\n%s", out)
	}
	out := b.json(exitOK, "catalog", "rebuild", "--yes")
	if out["done"] != true || out["trash_listed"] != float64(1) {
		t.Errorf("rebuild: %v", out)
	}
	if entries, _ := b.json(exitOK, "trash", "list")["entries"].([]any); len(entries) != 1 {
		t.Errorf("trash once rebuilt: %v", entries)
	}
	b.json(exitOK, "trash", "restore", "Films/a.mkv", "--yes")
	if got := b.read(2, "Films/a.mkv"); got != "a film, long enough to be read whole" {
		t.Errorf("t2 holds %q once restored", got)
	}
}
