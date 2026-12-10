package jobs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A folder Atoll made goes once a reprise finished the rename that emptied it: the pass that left that rename planned,
// its disk lost at the sync after it, records the folders as looked at below it only, and the pass whose reprise
// finishes it reads it from the journal (specs.md §17.5; the maintainer's remedy of 2026-12-10, flaw 74 of
// conformance/models/README.md, in its form of a rename: before, the folder stayed for good, empty).
func TestAFolderGoesOnceAReprisFinishedTheRenameThatEmptiedIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "D/x", "x")
		b.write(id, "k", "k")
	}
	b.scan(true)
	b.exec("UPDATE entries SET created_by = 'atoll' WHERE disk_id = 't2' AND lpath = CAST('D' AS BLOB)")
	there := func(id, path string) bool {
		_, err := os.Lstat(filepath.Join(b.dirs[id], "media", filepath.FromSlash(path)))
		return err == nil
	}
	journal := func(kind string) string {
		t.Helper()
		return b.text("SELECT coalesce(group_concat(disk_id || ' ' || CAST(path AS TEXT) || ' ' || state, ', '), '') FROM (SELECT disk_id, path, state FROM ops WHERE kind = '" + kind + "' ORDER BY id)")
	}
	// A user moves the file to another folder on t1. The pass renames t2's copy after it, and every sync of t2 fails
	// once that rename is made: the operation stays planned, of a disk lost.
	if err := os.Mkdir(filepath.Join(b.dirs["t1"], "media", "E"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(b.dirs["t1"], "media", "D", "x"), filepath.Join(b.dirs["t1"], "media", "E", "x")); err != nil {
		t.Fatal(err)
	}
	moved := false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		moved = moved || (call == "rename" && name == "x")
		if moved && call == "sync" {
			return syscall.EIO
		}
		return nil
	}
	const minute = 60_000_000_000
	for i := 0; i < 3 && journal("rename") == ""; i++ {
		b.pass()
		b.now += minute
	}
	if got := journal("rename"); got != "t2 D/x planned" || there("t2", "D/x") || !there("t2", "E/x") {
		t.Fatalf("the renames journaled: %q, t2's copy at D/x: %v, at E/x: %v; want its rename made and left planned", got, there("t2", "D/x"), there("t2", "E/x"))
	}
	// The disk is back: the reprise finishes the rename, and that pass looks at the folder it left.
	b.fail[b.dirs["t2"]] = nil
	b.pass()
	if got := journal("rename"); got != "t2 D/x done" {
		t.Fatalf("after the reprise, the renames journaled: %q", got)
	}
	if got := journal("rmdir"); there("t2", "D") || got != "t2 D done" {
		t.Errorf("the folder Atoll made on t2 is there: %v, the removals journaled: %q; want it gone once the reprise finished the rename that emptied it",
			there("t2", "D"), got)
	}
	if !there("t1", "D") {
		t.Error("the user's own folder on t1, which they emptied, is gone")
	}
}
