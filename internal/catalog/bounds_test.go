package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/peondusud/atoll/schema"
)

func TestAPathIsAtOrBelowAFolderByWholeComponents(t *testing.T) {
	for _, c := range []struct {
		path, folder string
		want         bool
	}{{"a", "a", true}, {"a/b", "a", true}, {"ab", "a", false}, {"a", "a/b", false}, {"b", "a", false}} {
		if got := pathAtOrBelow(c.path, c.folder); got != c.want {
			t.Errorf("%q in %q: %v", c.path, c.folder, got)
		}
	}
	if got := TopNames([]string{"b/c", "a/x", "a", "a", "a0", "b/c/d", "ab"}); !slices.Equal(got, []string{"a", "a0", "ab", "b/c"}) {
		t.Errorf("the names on top: %q", got)
	}
}

func TestCopiesAtSomeNamesComeInTheOrderOfTheirNames(t *testing.T) {
	b := newPropagationDB(t)
	for i, name := range []string{"d/c", "d/b", "e", "d/x", "f/a", "z"} {
		b.exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, ?, 1, 1, 1, 'deferred', 'ok', 1, 1)", i+10, []byte(name))
	}
	for id, behind := range map[int]string{10: "", 11: "", 12: "d/bb", 13: "d/c", 14: "dd", 15: "d/a"} {
		b.exec("INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (?, 'u1', ?, 1, 1, 1, 1, 'user', 1, 'ok')", id, fmt.Sprint(id))
		if behind != "" {
			b.exec("UPDATE copies SET old_lpath = ?, old_lpath_key = ? WHERE file_id = ?", []byte(behind), keyOf(behind), id)
		}
	}
	list := func(each func(fn func(*KnownCopy)) error) (out []string) {
		t.Helper()
		if err := each(func(k *KnownCopy) { out = append(out, k.Path+"="+k.FilePath) }); err != nil {
			t.Fatal(err)
		}
		return out
	}
	below := []string{"d/a=z", "d/b=d/b", "d/bb=e", "d/c=d/c", "d/c=d/x"}
	if got := list(func(fn func(*KnownCopy)) error { return EachKnownCopyAt(t.Context(), b.sql(), "u1", []string{"d"}, fn) }); !slices.Equal(got, below) {
		t.Errorf("below d: %q", got)
	}
	if got := list(func(fn func(*KnownCopy)) error { return EachKnownCopy(t.Context(), b.sql(), "u1", fn) }); !slices.Equal(got, append(slices.Clone(below), "dd=f/a")) {
		t.Errorf("all of them: %q", got)
	}
}

func busyError(t *testing.T) error {
	t.Helper()
	file := filepath.Join(t.TempDir(), "busy.db")
	var dbs [2]*sql.Conn
	for i := range dbs {
		db, err := sql.Open("sqlite", file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if dbs[i], err = db.Conn(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := dbs[0].ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	_, err := dbs[1].ExecContext(t.Context(), "BEGIN IMMEDIATE")
	if err == nil {
		t.Fatal("two writers at once")
	}
	return err
}

func TestAnOpeningWaitsForABusyCatalogAlone(t *testing.T) {
	busy, plain := busyError(t), errors.New("another")
	_, broken := newPropagationDB(t).db.ExecContext(t.Context(), "SELECT * FROM nothing")
	if broken == nil {
		t.Fatal("a table that is not there was read")
	}
	synctest.Test(t, func(t *testing.T) {
		for _, c := range []struct {
			name  string
			fails error
			times int
			want  error
			steps int
		}{
			{"it answers", nil, 0, nil, 1},
			{"busy, then free", busy, 3, nil, 4},
			{"busy for good", busy, 1000, busy, 101},
			{"another failure", plain, 1000, plain, 1},
			{"another failure of SQLite", broken, 1000, broken, 1},
		} {
			steps := 0
			err := whileBusy(t.Context(), func() error {
				if steps++; steps > c.times {
					return nil
				}
				return c.fails
			})
			if !errors.Is(err, c.want) || (err == nil) != (c.want == nil) || steps != c.steps {
				t.Errorf("%s: %v after %d steps, want %v after %d", c.name, err, steps, c.want, c.steps)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
		defer cancel()
		if err := whileBusy(ctx, func() error { return busy }); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a wait cut short: %v", err)
		}
	})
}

func TestOnlyTheMigrationsPastTheCatalogAreApplied(t *testing.T) {
	b := newPropagationDB(t)
	current := b.count("PRAGMA user_version")
	list := []schema.Migration{
		{Version: current - 1, Name: "before", SQL: "CREATE TABLE zz_before(a)"},
		{Version: current, Name: "its own", SQL: "CREATE TABLE zz_own(a)"},
		{Version: current + 1, Name: "after", SQL: "CREATE TABLE zz_after(a)"},
	}
	if err := migrate(t.Context(), b.sql(), list); err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT group_concat(name) FROM sqlite_schema WHERE name LIKE 'zz%'"); got != "zz_after" || b.count("PRAGMA user_version") != current+1 {
		t.Errorf("made %q, at version %d", got, b.count("PRAGMA user_version"))
	}
	if _, _, err := versions(t.Context(), b.sql(), nil); err == nil {
		t.Error("a catalog of a version, with no migration known")
	}
}

func TestALookAtTheNewestTimeKeepsItsOwn(t *testing.T) {
	b := newPropagationDB(t)
	b.exec("DELETE FROM events")
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (1000, 'info', 'scan', '{}')")
	for _, c := range []struct{ now, stamp, want int64 }{{1000, 900, 900}, {999, 900, 1000}, {999, 1100, 1100}, {1001, 900, 900}} {
		got, err := lookedTime(t.Context(), b.sql(), c.now, c.stamp)
		if err != nil || !got.Valid || got.Int64 != c.want {
			t.Errorf("at %d, stamped %d: %v, %v; want %d", c.now, c.stamp, got, err, c.want)
		}
	}
}

func TestAnEntryHeldGetsItsRetentionUpToTheLargestTime(t *testing.T) {
	b := newPropagationDB(t)
	b.exec("INSERT INTO ops(id, disk_id, kind, path, started_ns, state) VALUES (1, 'u1', 'trash', ?, 1, 'done')", []byte("a"))
	b.exec("INSERT INTO trash(op_id, disk_id, lpath, trash_path, deleted_ns, expires_ns, size, reason) VALUES (1, 'u1', ?, ?, 5, ?, 1, 'deleted')", []byte("a"), []byte("t/a"), int64(math.MaxInt64))
	for _, c := range []struct{ now, retention, want int64 }{
		{100, 7, 107},
		{math.MaxInt64 - 6, 7, math.MaxInt64},
	} {
		b.exec("UPDATE trash SET expires_ns = ?", int64(math.MaxInt64))
		if n, err := RestartHeld(t.Context(), b.sql(), c.now, time.Duration(c.retention)); err != nil || n != 1 || b.text("SELECT expires_ns FROM trash") != fmt.Sprint(c.want) {
			t.Errorf("at %d: %d entries, %v, until %s, want %d", c.now, n, err, b.text("SELECT expires_ns FROM trash"), c.want)
		}
	}
}

func TestAConflictEndsOnlyOnACopyWhoseSizeAndTimeAreKnown(t *testing.T) {
	b := newPropagationDB(t)
	b.exec("INSERT INTO copies(file_id, disk_id, file_key, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (1, 'u1', '7', 3, 4, 1, 'user', 1, 'ok')")
	b.exec("INSERT INTO file_chunks(file_id, chunks) VALUES (1, ?)", make([]byte, 32))
	if err := ResolveConflict(t.Context(), b.sql(), 1, "u1", 9); err != nil || b.count("SELECT count(*) FROM file_chunks") != 1 {
		t.Errorf("no conflict to end: %v, %d chunks", err, b.count("SELECT count(*) FROM file_chunks"))
	}
	b.exec("UPDATE files SET state = 'conflict'")
	for _, missing := range []string{"size", "mtime_ns"} {
		b.exec("UPDATE copies SET size = 3, mtime_ns = 4")
		b.exec("UPDATE copies SET " + missing + " = NULL")
		if err := ResolveConflict(t.Context(), b.sql(), 1, "u1", 9); err == nil || !strings.Contains(err.Error(), "no size or time") {
			t.Errorf("no %s: %v", missing, err)
		}
	}
	b.exec("UPDATE copies SET size = 3, mtime_ns = 4")
	if err := ResolveConflict(t.Context(), b.sql(), 1, "u1", 9); err != nil || b.text("SELECT state || size || mtime_ns FROM files") != "pending34" || b.count("SELECT count(*) FROM file_chunks") != 0 {
		t.Errorf("%v, %s", err, b.text("SELECT state || size || mtime_ns FROM files"))
	}
}

func TestIDsAreAskedForInSlicesEachOnce(t *testing.T) {
	for _, n := range []int{0, 1, idsPerQuery, idsPerQuery + 1, 2*idsPerQuery + 3} {
		var ids, got []int64
		for i := range n {
			ids = append(ids, int64(i))
		}
		queries := 0
		err := eachIDs(ids, func(marks string, args []any) error {
			if queries++; queries > 5 {
				return errors.New("asked for good")
			}
			if strings.Count(marks, "?") != len(args) || len(args) == 0 || len(args) > idsPerQuery {
				t.Errorf("%d ids: %q for %d", n, marks, len(args))
			}
			for _, a := range args {
				got = append(got, a.(int64)) //nolint:forcetypeassert // eachIDs gives them so
			}
			return nil
		})
		if err != nil || !slices.Equal(got, ids) || queries != (n+idsPerQuery-1)/idsPerQuery {
			t.Errorf("%d ids: %d queries, %d given, %v", n, queries, len(got), err)
		}
	}
}

func TestALinkIsJournaledAndEndedByItself(t *testing.T) {
	b := newPropagationDB(t)
	one := []LinkStart{{FileID: 1, Path: "a", FileKey: "7"}}
	if _, err := BeginLinks(t.Context(), b.sql(), "u1", OpTrash, one, 1); err == nil {
		t.Error("a trash journaled as a link")
	}
	if _, err := BeginLinks(t.Context(), b.sql(), "u1", OpLink, []LinkStart{{Path: "a"}}, 1); err == nil || !strings.Contains(err.Error(), "a link of file 0") {
		t.Errorf("a link of no file: %v", err)
	}
	var ids []int64
	for _, kind := range []string{OpLink, OpUnlink} {
		ops, err := BeginLinks(t.Context(), b.sql(), "u1", kind, one, 1)
		if err != nil || len(ops) != 1 {
			t.Fatalf("%s: %+v, %v", kind, ops, err)
		}
		ids = append(ids, ops[0].ID)
	}
	if err := EndLinks(t.Context(), b.sql(), "u1", []LinkEnd{{ID: ids[0]}}, nil); err != nil || b.opState(ids[0]) != "done" {
		t.Errorf("done: %v, %s", err, b.opState(ids[0]))
	}
	if err := EndLinks(t.Context(), b.sql(), "u1", nil, ids[1:]); err != nil || b.opState(ids[1]) != "undone" {
		t.Errorf("undone: %v, %s", err, b.opState(ids[1]))
	}
}

func TestAnAlertIsDroppedAlone(t *testing.T) {
	b := newPropagationDB(t)
	if err := WriteAlerts(t.Context(), b.sql(), []AlertRow{{"pool-full", 5, 5, 1}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := WriteAlerts(t.Context(), b.sql(), nil, []string{"pool-full"}); err != nil || b.count("SELECT count(*) FROM alerts") != 0 {
		t.Errorf("%v, %d rows left", err, b.count("SELECT count(*) FROM alerts"))
	}
}

func TestABackupLeavesWhatIsNotOneInItsFolder(t *testing.T) {
	file := filepath.Join(t.TempDir(), "catalog.db")
	if _, err := Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	db, err := OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	dir := filepath.Join(filepath.Dir(file), BackupFolder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	others := []string{"a.txt", "aaa.db", "catalog-notes.txt", "catalog-x.part", "other.db.part"}
	for _, name := range append([]string{"catalog-20200101T000000Z.db.part"}, others...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var want []string
	for i := range BackupKeep + 2 {
		at := int64(i+1) * 1e9
		if _, _, err := Backup(t.Context(), db, file, "p", at); err != nil {
			t.Fatal(err)
		}
		want = append(want, BackupName(at))
	}
	want = append(want[2:], others...)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, path.Base(e.Name()))
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestAnAnswerOfTheModificationGuardLapsesPastItsWindow(t *testing.T) {
	b := newPropagationDB(t)
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (100, 'info', ?, '{\"disk\":\"u1\",\"up_to\":0}')", EventModifyGuardConfirm)
	for now, want := range map[int64]bool{149: false, 150: false, 151: true} {
		g, err := ReadModifyGuard(t.Context(), b.sql(), "u1", now, 50, 500)
		if err != nil || g.Lapsed != want {
			t.Errorf("at %d: %+v, %v", now, g, err)
		}
	}
}

func TestWhatAModificationRecords(t *testing.T) {
	b := newPropagationDB(t)
	for i, id := range []string{"u1", "u2"} {
		b.exec("INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state, verified_ns) VALUES (1, ?, ?, 1, 1, 1, 1, 'atoll', 1, 'ok', 3)", id, fmt.Sprint(i))
	}
	b.exec("DELETE FROM events")
	changed := func(id, key string) ChangedCopy {
		return ChangedCopy{Disk: id, FileKey: key, Nlink: 1, Size: 2, MtimeNS: 2, CtimeNS: 2}
	}
	apply := func(m Modification) {
		t.Helper()
		m.FileID, m.Path = 1, "a"
		if err := ApplyModification(t.Context(), b.sql(), 50, &m); err != nil {
			t.Fatal(err)
		}
	}
	verified := func(id string) string {
		return b.text("SELECT coalesce(verified_ns, 'none') FROM copies WHERE disk_id = ?", id)
	}
	apply(Modification{Kind: ModModified, Src: "u1", Changed: []ChangedCopy{changed("u1", "8")}})
	if b.count("SELECT count(*) FROM events") != 0 || verified("u1") != "none" {
		t.Errorf("nothing stale, unread: %d events, verified %s", b.count("SELECT count(*) FROM events"), verified("u1"))
	}
	hash := make([]byte, 32)
	hash[0] = 1
	apply(Modification{Kind: ModModified, Src: "u1", Changed: []ChangedCopy{changed("u1", "9")}, Stale: []string{"u2"}, Hash: hash})
	if b.count("SELECT count(*) FROM events WHERE kind = ?", EventModified) != 1 || verified("u1") != "50" || b.text("SELECT state FROM copies WHERE disk_id = 'u2'") != "stale" {
		t.Errorf("one stale, read: %d events, verified %s", b.count("SELECT count(*) FROM events"), verified("u1"))
	}
	b.exec("UPDATE copies SET verified_ns = 3, state = 'ok'")
	b.exec("UPDATE files SET blake3 = NULL")
	apply(Modification{Kind: ModMetadata, Unread: true, Changed: []ChangedCopy{changed("u1", "10"), changed("u2", "11")}})
	if got := b.text("SELECT group_concat(file_key, ' ') FROM (SELECT file_key FROM copies ORDER BY disk_id)"); got != "10 11" || verified("u2") != "3" || b.count("SELECT count(*) FROM files WHERE blake3 IS NULL") != 1 {
		t.Errorf("touched through the view: keys %q, verified %s", got, verified("u2"))
	}
	apply(Modification{Kind: ModMetadata, Changed: []ChangedCopy{changed("u1", "12")}, Reference: "u2", Hash: hash})
	if b.count("SELECT count(*) FROM files WHERE blake3 = ?", hash) != 1 || verified("u1") != "50" || verified("u2") != "50" {
		t.Errorf("read beside another: verified %s and %s", verified("u1"), verified("u2"))
	}
}
