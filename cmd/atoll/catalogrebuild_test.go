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

// A rebuild lists the trash again where two operation folders of a disk's trash, or of two disks', give one id, as a
// rebuild run while a disk was missing leaves once that disk is back and Atoll gave that id again: the second under an
// id the catalog gives, renumbered, told of on standard error with the id it took, and a restore puts it back, the one
// entry of its path (specs.md §9, §17.4; the review of 2026-12-09 of scrutineer's fixes; the maintainer's remedy (c)
// of 2026-12-09). Before, the rebuild failed, and every one after it; then the second was no entry, which no restore
// or purge reached.
func TestARebuildListsTheTrashWhereAnIDComesTwice(t *testing.T) {
	b := newCopiedPool(t, "", "[deletes.mass_guard]\npercent = \"100%\"\n")
	if err := os.Remove(filepath.Join(b.mounts[0], "media", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	b.json(exitOK, "daemon", "--until-idle")
	b.machine.advance(time.Minute)
	b.json(exitOK, "daemon", "--until-idle")
	var folders []string
	for _, mount := range b.mounts {
		found, err := filepath.Glob(filepath.Join(mount, "Atoll", "trash", "*", "*"))
		if err != nil {
			t.Fatal(err)
		}
		folders = append(folders, found...)
	}
	if len(folders) != 1 {
		t.Fatalf("the trash's operation folders: %v", folders)
	}
	day := filepath.Dir(folders[0])
	again := filepath.Join(filepath.Dir(day), "2099-01-01", filepath.Base(folders[0]), "Films")
	if err := os.MkdirAll(again, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(again, "z.mkv"), []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := b.atoll("catalog", "rebuild", "--yes", "--json")
	if code != exitOK || !strings.Contains(stdout, `"trash_listed": 2,`) {
		t.Fatalf("rebuild: exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "2099-01-01/"+filepath.Base(folders[0])+"/Films/z.mkv in its trash is listed again as operation") ||
		!strings.Contains(stderr, "another entry has already") {
		t.Errorf("the second folder of that id is not told of:\n%s", stderr)
	}
	if entries, _ := b.json(exitOK, "trash", "list")["entries"].([]any); len(entries) != 2 {
		t.Errorf("trash once rebuilt: %v", entries)
	}
	if data, err := os.ReadFile(filepath.Join(again, "z.mkv")); err != nil || string(data) != "another" {
		t.Errorf("the second folder of that id: %q, %v", data, err)
	}
	disk := 0
	for i, mount := range b.mounts {
		if strings.HasPrefix(folders[0], mount+string(filepath.Separator)) {
			disk = i + 1
		}
	}
	b.json(exitOK, "trash", "restore", "Films/z.mkv", "--yes")
	if disk == 0 || b.read(disk, "Films/z.mkv") != "another" {
		t.Errorf("the renumbered entry, the one of its path, is not back on disk %d", disk)
	}
}
