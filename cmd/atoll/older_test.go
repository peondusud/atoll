package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A command stopped because the catalog is older than what a disk holds says which disk, which id and the catalog's,
// and what to do, atoll catalog rebuild, after which the commands write again and the trash's entry is listed
// (specs.md §9). Nothing told someone who had put a backup back that its operations would meet those of the disks.
func TestACommandSaysThatTheCatalogIsOlderThanADisk(t *testing.T) {
	b := newCopiedPool(t, "", "")
	old := filepath.Join(b.mounts[1], "Atoll", "trash", "2026-01-01", "70000", "Films", "old.mkv")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("gone"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"daemon", "--until-idle"}, {"scan"}, {"scrub", "--yes"}} {
		code, _, stderr := b.atoll(args...)
		if code != exitError || !strings.Contains(stderr, "its trash names the operation 70000, and the catalog gave none past ") ||
			strings.Count(stderr, "atoll catalog rebuild makes a new catalog from the disks") != 2 {
			t.Fatalf("%v: exit %d, standard error %q", args, code, stderr)
		}
	}
	if code, _, stderr := b.atoll("daemon", "--until-idle", "--dry-run"); code != exitOK || strings.Contains(stderr, "rebuild") {
		t.Fatalf("a dry run: exit %d, standard error %q", code, stderr)
	}
	b.ok(exitOK, "catalog", "rebuild", "--yes")
	b.ok(exitOK, "daemon", "--until-idle")
	if out := b.ok(exitOK, "trash", "list"); !strings.Contains(out, "Films/old.mkv") {
		t.Errorf("the trash lists %q", out)
	}
}

// madeBy gives who the catalog says made each copy of a path, by disk.
func (b *poolBench) madeBy(path string) string {
	b.t.Helper()
	db, err := catalog.OpenPool(b.t.Context(), filepath.Join(b.dir, "catalog.db"), "p")
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var all string
	err = db.QueryRowContext(b.t.Context(), `
		SELECT coalesce(group_concat(disk_id || ':' || created_by || ':' || state, ' '), '') FROM
			(SELECT c.disk_id, c.created_by, c.state FROM copies c JOIN files f ON f.id = c.file_id
			 WHERE f.lpath = CAST(? AS BLOB) ORDER BY c.disk_id)`, path).Scan(&all)
	if err != nil {
		b.t.Fatal(err)
	}
	return all
}

// A backup put back that no disk names an id past is not seen, as its ids meet nothing: the scan takes what happened
// since as any change made while Atoll did not run, and a copy Atoll made since as one it finds, a user's, which
// nothing removes without a command (specs.md §9, invariant 2).
func TestABackupPutBackThatNoDiskIsPast(t *testing.T) {
	b := newCopiedPool(t, "", "")
	backup, _ := b.json(exitOK, "catalog", "backup")["backup"].(string)
	b.write(1, "Films/c.mkv", "a third film")
	b.ok(exitOK, "scan")
	b.ok(exitOK, "replicate", "Films", "--now")
	if got := b.madeBy("Films/c.mkv"); got != "t1:user:ok t2:atoll:ok" {
		t.Fatalf("before the backup is put back: %q", got)
	}
	saved, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(b.dir, "catalog.db")
	if err := os.WriteFile(at, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, left := range []string{at + "-wal", at + "-shm"} {
		if err := os.Remove(left); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if got := b.madeBy("Films/c.mkv"); got != "" {
		t.Fatalf("the backup knows the file: %q", got)
	}
	b.ok(exitOK, "scan")
	b.ok(exitOK, "daemon", "--until-idle")
	if got := b.madeBy("Films/c.mkv"); got != "t1:user:ok t2:user:ok" {
		t.Errorf("after the backup is put back: %q", got)
	}
	if got := b.read(2, "Films/c.mkv"); got != "a third film" {
		t.Errorf("t2 holds %q", got)
	}
}
