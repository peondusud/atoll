package catalog

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/schema"
)

// oneBehind makes the catalog of the pool "p" as the release before the last migration left it: every migration but
// the last, and the meta rows atoll init writes. It gives the file and the version this one has.
func oneBehind(t *testing.T) (file string, latest int) {
	t.Helper()
	file = filepath.Join(t.TempDir(), "catalog.db")
	db, err := connect(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	list, err := schema.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(t.Context(), db, list[:len(list)-1]); err != nil {
		t.Fatal(err)
	}
	if err := writeMeta(t.Context(), db, "p"); err != nil {
		t.Fatal(err)
	}
	return file, list[len(list)-1].Version
}

// versionOf reads a catalog's schema version as SQLite alone does.
func versionOf(t *testing.T, file string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	return countOf(t, db, "PRAGMA user_version")
}

// openedAsItIs opens a catalog without the lock, closes it, and gives the error.
func openedAsItIs(t *testing.T, file, pool string) error {
	t.Helper()
	db, err := OpenPoolAsItIs(t.Context(), file, pool)
	if err == nil {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return err
}

// A process that holds no lock applies no migration: a catalog one migration behind is refused with ErrBehind, and
// stays at its version; opened under the lock it is brought up to date, and opens without it from then on (specs.md
// §9, §25; the maintainer, 2026-12-10).
func TestACatalogOneMigrationBehindIsLeftWithoutTheLock(t *testing.T) {
	file, latest := oneBehind(t)
	err := openedAsItIs(t, file, "p")
	if !errors.Is(err, ErrBehind) || !strings.Contains(err.Error(), file) {
		t.Fatalf("without the lock: %v, want ErrBehind and the file", err)
	}
	if got := versionOf(t, file); got != latest-1 {
		t.Fatalf("schema version %d once opened without the lock, want %d", got, latest-1)
	}
	// atoll init run again holds no lock either, and leaves it.
	if created, err := Create(t.Context(), file, "p"); !errors.Is(err, ErrBehind) || created {
		t.Errorf("init again: %v, %v, want ErrBehind", created, err)
	}
	if got := versionOf(t, file); got != latest-1 {
		t.Fatalf("schema version %d once init ran again, want %d", got, latest-1)
	}
	// The pool is said before the version, and nothing is applied to another pool's catalog either.
	if err := openedAsItIs(t, file, "other"); err == nil || errors.Is(err, ErrBehind) || !strings.Contains(err.Error(), "other") {
		t.Errorf("another pool's, without the lock: %v", err)
	}
	if created, err := Create(t.Context(), file, "other"); err == nil || errors.Is(err, ErrBehind) || created || !strings.Contains(err.Error(), "other") {
		t.Errorf("init for another pool: %v, %v", created, err)
	}
	if got := versionOf(t, file); got != latest-1 {
		t.Fatalf("schema version %d once another pool looked, want %d", got, latest-1)
	}
	db, err := OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatalf("under the lock: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if got := versionOf(t, file); got != latest {
		t.Errorf("schema version %d once opened under the lock, want %d", got, latest)
	}
	if err := openedAsItIs(t, file, "p"); err != nil {
		t.Errorf("without the lock, once up to date: %v", err)
	}
	if created, err := Create(t.Context(), file, "p"); err != nil || created {
		t.Errorf("init again, once up to date: %v, %v", created, err)
	}
}

// Keys another version computed are computed again under the lock alone. Without it the catalog is refused with
// ErrBehind and nothing is written: not a key computed again, and not the key of the view's inode numbers, which a
// catalog that is refused is not given (specs.md §9, §15.8).
func TestKeysOfAnotherVersionAreLeftWithoutTheLock(t *testing.T) {
	for _, c := range []struct{ name, put, said string }{
		{"keys of another version", "UPDATE meta SET value = 'rust something' WHERE key = 'lpath_key_version'", "computed the keys"},
		{"no version of the keys", "DELETE FROM meta WHERE key = 'lpath_key_version'", "computed the keys"},
		{"keys of another version, and no key of the view", "UPDATE meta SET value = 'rust something' WHERE key = 'lpath_key_version'; DELETE FROM meta WHERE key = 'view_number_key'", "computed the keys"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, file := newPool(t)
			if err := SyncDisks(t.Context(), db, []Disk{oneDisk("t1", "u1", 0)}); err != nil {
				t.Fatal(err)
			}
			exec(t, db, `INSERT INTO files(lpath, lpath_key, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
				VALUES (?, 'stale', 1, 1, 1, 'deferred', 'ok', 1, 1)`, []byte("Film"))
			exec(t, db, c.put)
			if got := countOf(t, db, "SELECT count(*) FROM meta WHERE key = 'view_number_key'"); (got == 0) != strings.Contains(c.name, "no key of the view") {
				t.Fatalf("%d keys of the view once the catalog is put behind", got)
			}
			meta := func() string {
				return textOf(t, db, "SELECT group_concat(key || '=' || value, ';') FROM (SELECT key, value FROM meta ORDER BY key)") +
					" " + textOf(t, db, "SELECT lpath_key FROM files")
			}
			before := meta()
			for range 2 {
				err := openedAsItIs(t, file, "p")
				if !errors.Is(err, ErrBehind) || !strings.Contains(err.Error(), c.said) {
					t.Fatalf("without the lock: %v, want ErrBehind and %q", err, c.said)
				}
				if created, err := Create(t.Context(), file, "p"); !errors.Is(err, ErrBehind) || created {
					t.Fatalf("init again: %v, %v, want ErrBehind", created, err)
				}
			}
			if after := meta(); after != before {
				t.Fatalf("the catalog is %s, and was %s", after, before)
			}
			locked, err := OpenPool(t.Context(), file, "p")
			if err != nil {
				t.Fatalf("under the lock: %v", err)
			}
			if err := locked.Close(); err != nil {
				t.Fatal(err)
			}
			if err := openedAsItIs(t, file, "p"); err != nil {
				t.Errorf("without the lock, once up to date: %v", err)
			}
			if got := textOf(t, db, "SELECT value FROM meta WHERE key = 'lpath_key_version'"); got != names.CollisionKeyVersion {
				t.Errorf("the keys' version is %q", got)
			}
			if got := textOf(t, db, "SELECT lpath_key FROM files"); got == "stale" {
				t.Errorf("the file's key is %q", got)
			}
			if _, err := ViewNumberKey(t.Context(), db); err != nil {
				t.Errorf("the view's key: %v", err)
			}
		})
	}
}

func textOf(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	var text sql.NullString
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&text); err != nil {
		t.Fatal(err)
	}
	return text.String
}

// What OpenPool refuses, the opening without the lock refuses: no catalog, another pool's, one from a newer version,
// and one atoll init did not finish, whether it has its tables or not one. The last two are atoll init's to end,
// which makes them whole.
func TestOpeningAsItIsRefuses(t *testing.T) {
	err := openedAsItIs(t, filepath.Join(t.TempDir(), "none.db"), "p")
	if err == nil || !strings.Contains(err.Error(), "it does not exist: run atoll init") {
		t.Errorf("no catalog: %v", err)
	}
	_, file := newPool(t)
	if err := openedAsItIs(t, file, "other"); err == nil || errors.Is(err, ErrBehind) || !strings.Contains(err.Error(), `belongs to the pool "p"`) {
		t.Errorf("another pool's: %v", err)
	}
	if err := openedAsItIs(t, "relative.db", "p"); err == nil {
		t.Error("a relative path, and no error")
	}

	_, newer := newPool(t)
	raw, err := sql.Open("sqlite", "file:"+newer)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, raw, "PRAGMA user_version = 9999")
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := openedAsItIs(t, newer, "p"); err == nil || errors.Is(err, ErrBehind) || !strings.Contains(err.Error(), "newer than this version") {
		t.Errorf("a newer catalog: %v", err)
	}
	if created, err := Create(t.Context(), newer, "p"); err == nil || created || !strings.Contains(err.Error(), "newer than this version") {
		t.Errorf("init on a newer catalog: %v, %v", created, err)
	}

	// Tables and no pool: init stopped between its migrations and its rows.
	tables := filepath.Join(t.TempDir(), "tables.db")
	db, err := Open(t.Context(), tables)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Not one table: init stopped once the file was made.
	empty := filepath.Join(t.TempDir(), "empty.db")
	if err := os.WriteFile(empty, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	for _, unfinished := range []string{tables, empty} {
		if err := openedAsItIs(t, unfinished, "p"); err == nil || errors.Is(err, ErrBehind) || !strings.Contains(err.Error(), "it has no pool: run atoll init") {
			t.Errorf("%s, not finished: %v", filepath.Base(unfinished), err)
		}
		if created, err := Create(t.Context(), unfinished, "p"); err != nil || created {
			t.Errorf("init on %s: %v, %v", filepath.Base(unfinished), created, err)
		}
		if err := openedAsItIs(t, unfinished, "p"); err != nil {
			t.Errorf("%s, once init ended it: %v", filepath.Base(unfinished), err)
		}
	}
}

// A catalog up to date that holds no key of the view's inode numbers, or what is no key, is given one by the first
// command that opens it, with the lock or without, and keeps it: the rule of 2026-12-09, which the opening without
// the lock leaves as it was (specs.md §9).
func TestTheOpeningWithoutTheLockDrawsTheViewsKey(t *testing.T) {
	for _, put := range []string{"DELETE FROM meta WHERE key = 'view_number_key'", "UPDATE meta SET value = 'ABCD' WHERE key = 'view_number_key'"} {
		db, file := newPool(t)
		exec(t, db, put)
		if err := openedAsItIs(t, file, "p"); err != nil {
			t.Fatalf("%s, without the lock: %v", put, err)
		}
		key, err := ViewNumberKey(t.Context(), db)
		if err != nil {
			t.Fatalf("%s: %v", put, err)
		}
		if err := openedAsItIs(t, file, "p"); err != nil {
			t.Fatal(err)
		}
		if again, err := ViewNumberKey(t.Context(), db); err != nil || again != key {
			t.Errorf("%s: another key at the next opening (%v)", put, err)
		}
	}
}

// The opening without the lock begins no transaction, which would take the catalog's write lock: it answers while
// another connection writes, where the opening under the lock waits for it. atoll init run again answers the same way.
func TestOpeningAsItIsTakesNoWriteLock(t *testing.T) {
	db, file := newPool(t)
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(t.Context(), "INSERT INTO meta(key, value) VALUES ('held', '1')"); err != nil {
		t.Fatal(err)
	}
	if err := openedAsItIs(t, file, "p"); err != nil {
		t.Errorf("while another connection writes: %v", err)
	}
	if created, err := Create(t.Context(), file, "p"); err != nil || created {
		t.Errorf("init again while another connection writes: %v, %v", created, err)
	}
}
