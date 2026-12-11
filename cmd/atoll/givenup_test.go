package main

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/layout"
)

// The maintainer's remedy (a) of 2026-12-10 (specs.md §17.2, §21.2, §25): a replacement through Atoll's own view whose
// rename is on one disk, t2, and whose copy went to the trash of another, t1, is left planned by a view that stopped;
// t2 then fails and is taken out. Before, the replacement stayed planned for good: its names held the folders' gate
// closed, and the copy stayed in the trash of t1, the view presenting nothing at its name. Now the removal gives the
// replacement up, and the next pass puts the copy back from the trash: the name holds again what it held.
func TestARemovalGivesUpAReplacementOfTheViewAndItsCopyGoesBack(t *testing.T) {
	const held = "what it held"
	b := newPoolBench(t, 2, "[defaults]\nreplicas = 0\n")
	b.write(1, "Films/a.nfo", held)
	b.write(2, "Films/new", "what replaces it")
	b.ok(exitOK, "init")
	b.ok(exitOK, "daemon", "--until-idle")
	const keySQL = "SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = ? AND c.disk_id = ?"
	key, newKey := b.rawCatalog(keySQL, "Films/a.nfo", "t1"), b.rawCatalog(keySQL, "Films/new", "t2")
	if key == "" || newKey == "" {
		t.Fatalf("the copies' inodes as recorded: %q, %q", key, newKey)
	}

	// The replacement as the view journals it, and the move of the copy to the trash as it made it before it stopped.
	c, err := load(b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	db, err := catalog.OpenPool(t.Context(), catalogPath(c), c.PoolID)
	if err != nil {
		t.Fatal(err)
	}
	now := b.machine.Now()
	v := &catalog.ViewOp{Kind: catalog.ViewReplace, Disk: "t2", Path: "Films/new", Path2: "Films/a.nfo", FileKey: newKey, AtNS: now}
	op, err := catalog.BeginViewTrash(t.Context(), db, v, &catalog.TrashStart{Disk: "t1", Path: "Films/a.nfo", FileKey: key,
		Size: sql.NullInt64{Int64: int64(len(held)), Valid: true}, Reason: "overwritten", NowNS: now, ExpiresNS: now + int64(30*24*time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	place := filepath.Join(b.mounts[0], c.Disks[0].Workdir, layout.TrashFolder, filepath.FromSlash(op.Path2))
	mustMkdir(t, filepath.Dir(place))
	if err := os.Rename(filepath.Join(b.mounts[0], "media", "Films", "a.nfo"), place); err != nil {
		t.Fatal(err)
	}

	// The view's operation waits on both its disks, and no pass ends it.
	for _, id := range []string{"t1", "t2"} {
		if shown := b.json(exitOK, "disk", "show", id); shown["planned_operations"] != float64(1) {
			t.Fatalf("operations that wait on %s: %v, want the view's replacement", id, shown["planned_operations"])
		}
	}
	b.machine.advance(time.Hour)
	b.atoll("daemon", "--until-idle")
	if got := b.read(1, "Films/a.nfo"); got != "absent" {
		t.Fatalf("a pass resolved the view's operation: Films/a.nfo on t1 holds %q", got)
	}
	// A disk not failed is refused while it waits, and told who ends it.
	if code, _, stderr := b.atoll("disk", "remove", "t2", "--yes"); code != exitError || !strings.Contains(stderr, "atoll mount") {
		t.Fatalf("disk remove of t2, not failed, with the view's operation planned: exit %d\n%s", code, stderr)
	}

	b.json(exitOK, "disk", "fail", "t2", "--yes")
	out := b.json(exitOK, "disk", "remove", "t2", "--yes")
	if out["done"] != true || out["planned_operations"] != float64(1) || b.configured("t2") {
		t.Fatalf("disk remove of the failed disk: %v", out)
	}
	// The removal wrote to no disk: the copy is in the trash still, for the reprise.
	if _, err := os.Lstat(place); err != nil || b.read(1, "Films/a.nfo") != "absent" {
		t.Fatalf("after the removal, before any reprise: %v, Films/a.nfo on t1 holds %q", err, b.read(1, "Films/a.nfo"))
	}
	if state := b.rawCatalog("SELECT v.state || ' ' || o.state FROM view_ops v JOIN ops o ON o.id = v.op_id"); state != "undone planned" {
		t.Errorf("the view's row and its operation after the removal: %q, want the row undone and the move planned", state)
	}

	b.machine.advance(time.Hour)
	if code, stdout, stderr := b.atoll("daemon", "--until-idle"); code != exitOK {
		t.Errorf("a pass once the failed disk is out: exit %d\n%s%s", code, stdout, stderr)
	}
	if got := b.read(1, "Films/a.nfo"); got != held {
		t.Errorf("Films/a.nfo on t1 holds %q, want what it held", got)
	}
	if _, err := os.Lstat(place); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the entry of the trash: %v, want it gone", err)
	}
	if shown := b.json(exitOK, "disk", "show", "t1"); shown["planned_operations"] != float64(0) {
		t.Errorf("operations that wait on t1 after the pass: %v", shown["planned_operations"])
	}
	if state := b.rawCatalog("SELECT c.state || ' ' || c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = 'Films/a.nfo' AND c.disk_id = 't1'"); state != "ok "+key {
		t.Errorf("the copy's row once back: %q, want it ok, inode %s", state, key)
	}
	if n := b.rawCatalog("SELECT count(*) FROM trash"); n != "0" {
		t.Errorf("%s rows of the trash left", n)
	}
	if n := b.rawCatalog("SELECT count(*) FROM events WHERE kind = 'op-undone'"); n != "1" {
		t.Errorf("%s op-undone events, want the one of the copy put back", n)
	}
	// A second pass finds nothing to do.
	b.machine.advance(time.Hour)
	if code, stdout, stderr := b.atoll("daemon", "--until-idle"); code != exitOK || b.read(1, "Films/a.nfo") != held {
		t.Errorf("a second pass: exit %d\n%s%s", code, stdout, stderr)
	}
}
