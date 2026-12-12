package main

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/names"
)

// behindSaid is what a command says, in English, of a catalog it leaves as it is.
const behindSaid = "this command, which takes no lock, leaves it so"

// rawCatalog runs a statement on the bench's catalog as SQLite alone does, with none of Atoll's checks, and gives the
// first column of its first row, "" when it gives none.
func (b *poolBench) rawCatalog(statement string, args ...any) string {
	b.t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(b.dir, "catalog.db"))
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(b.t.Context(), statement, args...)
	if err != nil {
		b.t.Fatalf("%s: %v", statement, err)
	}
	defer func() { _ = rows.Close() }()
	var got sql.NullString
	if rows.Next() {
		if err := rows.Scan(&got); err != nil {
			b.t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := rows.Err(); err != nil {
		b.t.Fatalf("%s: %v", statement, err)
	}
	return got.String
}

// behind puts the catalog behind this version of Atoll, as a release before left it, and gives what puts it back as
// it was. "keys" has another version have computed the keys of its names, as a release with another normalization
// library leaves them; "schema" lowers the schema's version by one, which no test can bring up to date again, where
// the last migration would run on what already has it: what must leave the catalog is tested with both, and what
// must bring it up to date with the first.
func (b *poolBench) behind(how string) (back func()) {
	b.t.Helper()
	switch how {
	case "keys":
		b.rawCatalog("UPDATE meta SET value = 'another version' WHERE key = 'lpath_key_version'")
		return func() {
			b.rawCatalog("UPDATE meta SET value = ? WHERE key = 'lpath_key_version'", names.CollisionKeyVersion)
		}
	case "schema":
		version, err := strconv.Atoi(b.rawCatalog("PRAGMA user_version"))
		if err != nil || version < 2 {
			b.t.Fatalf("the schema's version: %d, %v", version, err)
		}
		b.rawCatalog("PRAGMA user_version = " + strconv.Itoa(version-1))
		return func() { b.rawCatalog("PRAGMA user_version = " + strconv.Itoa(version)) }
	}
	b.t.Fatalf("behind %q", how)
	return nil
}

// catalogState gives what tells a catalog brought up to date from one left as it was: its schema's version, and
// what computed its keys.
func (b *poolBench) catalogState() string {
	b.t.Helper()
	return fmt.Sprintf("schema %s, keys by %q", b.rawCatalog("PRAGMA user_version"), b.rawCatalog("SELECT value FROM meta WHERE key = 'lpath_key_version'"))
}

// A command that takes no lock brings nothing up to date: a catalog a release before this one left is refused, with
// what brings it up to date, and stays as it was, its schema and the keys of its names (specs.md §9, §25; the
// maintainer, 2026-12-10). Before, the first atoll status after an upgrade of the
// package migrated the catalog under the daemon of the release before, whose passes then all failed on a catalog
// newer than its binary. atoll rules check and atoll disk list answer without a catalog they cannot open, as they
// did (specs.md §25): the first says nothing of it, the second warns.
func TestACommandWithNoLockLeavesACatalogBehind(t *testing.T) {
	b := newPoolBench(t, 2, "")
	b.ok(exitOK, "init")
	b.write(1, "a/x.mkv", "x")
	if code, _, stderr := b.atoll("scan"); code == exitError || code == exitUsage {
		t.Fatalf("scan: exit %d, %q", code, stderr)
	}
	// A disk the pool does not have yet, for atoll disk add.
	third := filepath.Join(b.dir, "disks", "t3")
	mustMkdir(t, filepath.Join(third, "media"))
	b.machine.uuid[third] = poolUUIDs[2]
	for _, how := range []string{"keys", "schema"} {
		for _, args := range [][]string{{"status"}, {"capacity"}, {"conflicts", "list"}, {"guard", "list"}, {"disk", "list"},
			{"disk", "show", "t1"}, {"dupes"}, {"mergerfs-config"}, {"names", "check"}, {"rules", "check"}, {"trash", "list"},
			{"catalog", "verify"}, {"scrub", "--dry-run"}, {"disk", "mark", "t1", "--dry-run"}, {"disk", "fail", "t1", "--dry-run"},
			{"disk", "remove", "t1", "--dry-run"}, {"disk", "remove", "t1", "--evacuate", "--dry-run"}, {"disk", "add", third, "--id", "t3", "--dry-run"}, {"init"}} {
			back := b.behind(how)
			before := b.catalogState()
			code, stdout, stderr := b.atoll(args...)
			switch strings.Join(args, " ") {
			case "rules check":
				if code != exitOK || stderr != "" {
					t.Errorf("%s behind, atoll rules check: exit %d, %q", how, code, stderr)
				}
			case "disk list":
				if code != exitOK || !strings.Contains(stderr, "only under its lock") {
					t.Errorf("%s behind, atoll disk list: exit %d, %q", how, code, stderr)
				}
			default:
				if code != exitError || !strings.Contains(stderr, behindSaid) {
					t.Errorf("%s behind, atoll %s: exit %d\nstdout: %s\nstderr: %s", how, strings.Join(args, " "), code, stdout, stderr)
				}
			}
			if after := b.catalogState(); after != before {
				t.Errorf("%s behind, atoll %s: the catalog is %s, and was %s", how, strings.Join(args, " "), after, before)
			}
			back()
		}
	}
	// As it was again, every one of them answers.
	if code, _, stderr := b.atoll("status"); code != exitOK {
		t.Errorf("status of the catalog put back: exit %d, %q", code, stderr)
	}
}

// The view takes no lock of the catalog either, and leaves a catalog behind as it is: it is refused there until the
// daemon, or a command that takes the lock, brought it up to date (specs.md §21.2).
func TestTheViewLeavesACatalogBehind(t *testing.T) {
	b := newPoolBench(t, 1, "")
	b.ok(exitOK, "init")
	c, err := load(b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"keys", "schema"} {
		back := b.behind(how)
		before := b.catalogState()
		db, release, err := openView(t.Context(), c)
		if err == nil {
			_ = db.Close()
			release()
		}
		if err == nil || !strings.Contains(err.Error(), "only under its lock") {
			t.Errorf("%s behind, the view's opening: %v", how, err)
		}
		if after := b.catalogState(); after != before {
			t.Errorf("%s behind, the view's opening: the catalog is %s, and was %s", how, after, before)
		}
		back()
	}
	db, release, err := openView(t.Context(), c)
	if err != nil {
		t.Fatalf("the view's opening of the catalog put back: %v", err)
	}
	_ = db.Close()
	release()
}

// A command that takes the catalog's lock brings the catalog up to date under it, and the commands that take none
// answer from then on: those that open the catalog once they have the lock, and the disk commands, which take the
// lock for the configuration and look at the catalog after (specs.md §9, §25).
func TestACommandWithTheLockBringsTheCatalogUpToDate(t *testing.T) {
	for _, args := range [][]string{{"scan"}, {"scrub"}, {"repair", "a/x.mkv"}, {"balance"}, {"prune"}, {"disk", "mark", "t1"}, {"disk", "fail", "t1"},
		{"disk", "remove", "t1"}} {
		for _, how := range []string{"keys"} {
			t.Run(strings.Join(args, " ")+", "+how+" behind", func(t *testing.T) {
				b := newPoolBench(t, 2, "")
				b.ok(exitOK, "init")
				b.write(1, "a/x.mkv", "x")
				if code, _, stderr := b.atoll("scan"); code == exitError || code == exitUsage {
					t.Fatalf("scan: exit %d, %q", code, stderr)
				}
				want := b.catalogState()
				b.behind(how)
				code, stdout, stderr := b.atoll(args...)
				// What the command then answers is its own: atoll disk remove refuses a disk a file depends on.
				if code == exitUsage || strings.Contains(stderr, behindSaid) || strings.Contains(stderr, "only under its lock") {
					t.Errorf("exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
				}
				if got := b.catalogState(); got != want {
					t.Errorf("the catalog is %s, want %s", got, want)
				}
				if code, _, stderr := b.atoll("status"); code != exitOK {
					t.Errorf("status after it: exit %d, %q", code, stderr)
				}
			})
		}
	}
}
