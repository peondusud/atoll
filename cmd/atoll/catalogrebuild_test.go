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
// rebuild run while a disk was missing leaves once that disk is back and Atoll gave that id again: the second is no
// entry, stays as it is, and is told of on standard error, and the rest is listed (specs.md §9; the review of
// 2026-12-09 of scrutineer's fixes). Before, the rebuild failed, and every one after it.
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
	if err := os.WriteFile(filepath.Join(again, "b.mkv"), []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := b.atoll("catalog", "rebuild", "--yes", "--json")
	if code != exitOK || !strings.Contains(stdout, `"trash_listed": 1,`) {
		t.Fatalf("rebuild: exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "2099-01-01/"+filepath.Base(folders[0])) || !strings.Contains(stderr, "is no entry") {
		t.Errorf("the second folder of that id is not told of:\n%s", stderr)
	}
	if entries, _ := b.json(exitOK, "trash", "list")["entries"].([]any); len(entries) != 1 {
		t.Errorf("trash once rebuilt: %v", entries)
	}
	if data, err := os.ReadFile(filepath.Join(again, "b.mkv")); err != nil || string(data) != "another" {
		t.Errorf("the second folder of that id: %q, %v", data, err)
	}
}
