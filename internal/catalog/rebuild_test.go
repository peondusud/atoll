package catalog

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// A rebuilt catalog's operations start past an id, and never go back below what they reached.
func TestStartOpsAfter(t *testing.T) {
	db, _ := newPool(t)
	ctx := t.Context()
	newOp := func() int64 {
		t.Helper()
		res, err := db.ExecContext(ctx, "INSERT INTO ops(disk_id, kind, path, started_ns, state) VALUES ('d', 'trash', x'61', 0, 'done')")
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	if err := StartOpsAfter(ctx, db, 9); err != nil {
		t.Fatal(err)
	}
	if id := newOp(); id != 10 {
		t.Errorf("first operation %d", id)
	}
	if err := StartOpsAfter(ctx, db, 3); err != nil {
		t.Fatal(err)
	}
	if id := newOp(); id != 11 {
		t.Errorf("an operation after going back: %d", id)
	}
}

// A counter is never moved past the ids a catalog gives, MaxID, nor an entry of the trash listed at one: at the largest
// id, SQLite gives no other, and the catalog could record no other operation or file (scrutineer F020, 2026-11-22). Nor
// does a name move one past MaxNamedID, MaxID itself included, so that the catalog still gives 2^32 ids before MaxID,
// up to which a rebuild lists the entries of the trash again: past MaxNamedID, one is Atoll's own once a name moved the
// counter there (scrutineer's finding 13, 2026-12-09).
func TestNoCounterPastTheIDsACatalogGives(t *testing.T) {
	db, _ := newPool(t)
	ctx := t.Context()
	seq := func(table string) int64 {
		t.Helper()
		var n int64
		if err := db.QueryRowContext(ctx, "SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name = ?), 0)", table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := StartOpsAfter(ctx, db, MaxID+1); err == nil {
		t.Error("the operations' counter past MaxID")
	}
	if err := StartFilesAfter(ctx, db, 9223372036854775807); err == nil {
		t.Error("the files' counter at the largest id")
	}
	if seq("ops") != 0 || seq("files") != 0 {
		t.Errorf("the counters moved: %d, %d", seq("ops"), seq("files"))
	}
	past := []FoundTrash{{OpID: MaxID + 1, Path: "a.mkv", TrashPath: "2026-01-02/9007199254740992/a.mkv", Size: 1}}
	if _, err := ListTrashAgain(ctx, db, "t1", past); err == nil {
		t.Error("an entry of the trash past MaxID")
	}
	if seq("ops") != 0 {
		t.Errorf("the operations' counter moved: %d", seq("ops"))
	}
	for _, id := range []int64{MaxID, MaxNamedID + 1} {
		if err := StartOpsAfter(ctx, db, id); err == nil {
			t.Errorf("the operations' counter moved to %d", id)
		}
		if err := StartFilesAfter(ctx, db, id); err == nil {
			t.Errorf("the files' counter moved to %d", id)
		}
	}
	if seq("ops") != 0 || seq("files") != 0 {
		t.Errorf("the counters moved: %d, %d", seq("ops"), seq("files"))
	}
	if err := StartOpsAfter(ctx, db, MaxNamedID); err != nil {
		t.Fatal(err)
	}
	result, err := db.ExecContext(ctx, "INSERT INTO ops(disk_id, kind, path, started_ns, state) VALUES ('d', 'trash', x'61', 0, 'done')")
	if err != nil {
		t.Fatalf("no operation after MaxNamedID: %v", err)
	}
	if id, err := result.LastInsertId(); err != nil || id != MaxNamedID+1 {
		t.Errorf("the next operation: %d, %v", id, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state)
		VALUES ('t1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online')`); err != nil {
		t.Fatal(err)
	}
	own := []FoundTrash{
		{OpID: MaxNamedID + 2, Path: "a.mkv", TrashPath: "2026-01-02/" + strconv.FormatInt(MaxNamedID+2, 10) + "/a.mkv", Size: 1},
		{OpID: MaxID, Path: "b.mkv", TrashPath: "2026-01-02/9007199254740991/b.mkv", Size: 1},
	}
	// Up to MaxID, every entry is listed again, but under an id the catalog gives past MaxNamedID: under its own, one
	// moved the counter there, and at MaxID gave every operation after it an id past MaxID (the review of 2026-12-09
	// of scrutineer's fixes, its finding 1). The next id the catalog gives is a.mkv's folder's: it is skipped, so that
	// a.mkv reads as renumbered, as every entry listed so does (the maintainer's remedy (c) of 2026-12-09).
	for _, e := range own {
		if _, err := ListTrashAgain(ctx, db, "t1", []FoundTrash{e}); err == nil {
			t.Errorf("listed again under its own id: %d", e.OpID)
		}
	}
	if seq("ops") != MaxNamedID+1 {
		t.Errorf("the operations' counter moved: %d", seq("ops"))
	}
	given, err := ListTrashRenumbered(ctx, db, []RenumberedTrash{{Disk: "t1", FoundTrash: own[1]}, {Disk: "t1", FoundTrash: own[0]}})
	if err != nil {
		t.Fatalf("the entries of the trash up to MaxID: %v", err)
	}
	if len(given) != 2 || given[0].Path != "a.mkv" || given[0].Given != MaxNamedID+3 || given[1].Path != "b.mkv" || given[1].Given != MaxNamedID+4 {
		t.Errorf("listed again: %+v", given)
	}
	if seq("ops") != MaxNamedID+4 {
		t.Errorf("the operations' counter: %d", seq("ops"))
	}
	if err := EachTrashEntry(ctx, db, func(e *TrashEntry) error {
		if !e.Renumbered() {
			t.Errorf("%s, of operation %d at %s, does not read as renumbered", e.Path, e.OpID, e.TrashPath)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var listed int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM trash WHERE op_id > ?", MaxNamedID).Scan(&listed); err != nil || listed != 2 {
		t.Errorf("listed again past MaxNamedID: %d, %v", listed, err)
	}
}

// The new catalog takes the old one's name, with no moment without one; the old one keeps its log beside it, under
// its new name; with no old one, the new one is only renamed (specs.md §9).
func TestSetAside(t *testing.T) {
	dir := t.TempDir()
	file, fresh := filepath.Join(dir, "catalog.db"), filepath.Join(dir, "catalog.db.rebuild")
	for name, text := range map[string]string{file: "old", file + "-wal": "old log", file + "-shm": "old shm", fresh: "new"} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 11, 12, 6, 30, 0, 0, time.UTC).UnixNano()
	old, err := SetAside(file, fresh, at)
	if err != nil {
		t.Fatal(err)
	}
	if want := file + ".old-20261112T063000Z"; old != want {
		t.Errorf("set aside as %s", old)
	}
	for name, want := range map[string]string{file: "new", old: "old", old + "-wal": "old log", old + "-shm": "old shm"} {
		if data, err := os.ReadFile(name); err != nil || string(data) != want {
			t.Errorf("%s: %q, %v", name, data, err)
		}
	}
	for _, gone := range []string{fresh, file + "-wal", file + "-shm"} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", gone, err)
		}
	}
	// No old catalog: the new one is only renamed.
	other := filepath.Join(dir, "other.db")
	if err := os.WriteFile(fresh, []byte("newer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if old, err := SetAside(other, fresh, at); err != nil || old != "" {
		t.Errorf("%q, %v", old, err)
	}
	if data, _ := os.ReadFile(other); string(data) != "newer" {
		t.Errorf("%q", data)
	}
}

// A set-aside never replaces what holds the name it gives, as a rebuild in the same second, or a clock set back, would
// meet: a log's name taken leaves everything as it was; the catalog's, once the swap went through, leaves the old one
// at fresh, which the error says (specs.md §9).
func TestSetAsideNeverReplaces(t *testing.T) {
	at := time.Date(2026, 11, 21, 6, 30, 0, 0, time.UTC).UnixNano()
	setUp := func(t *testing.T, files map[string]string) (file, fresh, old string) {
		t.Helper()
		dir := t.TempDir()
		file, fresh = filepath.Join(dir, "catalog.db"), filepath.Join(dir, "catalog.db.rebuild")
		old = file + ".old-20261121T063000Z"
		for name, text := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return file, fresh, old
	}
	read := func(t *testing.T, files map[string]string) {
		t.Helper()
		for name, want := range files {
			if data, err := os.ReadFile(name); err != nil || string(data) != want {
				t.Errorf("%s: %q, %v", name, data, err)
			}
		}
	}
	t.Run("its log's name taken", func(t *testing.T) {
		file, fresh, old := setUp(t, map[string]string{"catalog.db": "old", "catalog.db-wal": "old log", "catalog.db.rebuild": "new",
			"catalog.db.old-20261121T063000Z-wal": "earlier log"})
		if _, err := SetAside(file, fresh, at); !errors.Is(err, os.ErrExist) {
			t.Errorf("a name taken: %v", err)
		}
		read(t, map[string]string{file: "old", file + "-wal": "old log", fresh: "new", old + "-wal": "earlier log"})
	})
	t.Run("its name taken", func(t *testing.T) {
		file, fresh, old := setUp(t, map[string]string{"catalog.db": "old", "catalog.db.rebuild": "new",
			"catalog.db.old-20261121T063000Z": "earlier"})
		_, err := SetAside(file, fresh, at)
		var half *OldNotSetAside
		if !errors.As(err, &half) || half.At != fresh || half.Want != old || !errors.Is(err, os.ErrExist) {
			t.Errorf("a name taken: %v", err)
		}
		read(t, map[string]string{file: "new", fresh: "old", old: "earlier"})
	})
}

// What an earlier rebuild left at <catalog>.rebuild, and its log, is kept beside the catalog under a name that holds
// the time, never removed: it may be the old catalog (specs.md §9). A name taken there moves nothing.
func TestKeepLeftover(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "catalog.db.rebuild")
	at := time.Date(2026, 11, 21, 6, 30, 0, 0, time.UTC).UnixNano()
	kept := fresh + "-20261121T063000Z"
	write := func(files map[string]string) {
		t.Helper()
		for name, text := range files {
			if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	look := func(files map[string]string, gone ...string) {
		t.Helper()
		for name, want := range files {
			if data, err := os.ReadFile(name); err != nil || string(data) != want {
				t.Errorf("%s: %q, %v", name, data, err)
			}
		}
		for _, name := range gone {
			if _, err := os.Stat(name); !os.IsNotExist(err) {
				t.Errorf("%s is there: %v", name, err)
			}
		}
	}

	// Nothing left: nothing moves.
	if moved, err := KeepLeftover(fresh, at); err != nil || len(moved) != 0 {
		t.Fatalf("%v, %v", moved, err)
	}

	// A name taken where it would go: nothing moves, the log put back.
	write(map[string]string{fresh: "old", fresh + "-wal": "old log", kept: "earlier"})
	if _, err := KeepLeftover(fresh, at); !errors.Is(err, os.ErrExist) {
		t.Errorf("a name taken: %v", err)
	}
	look(map[string]string{fresh: "old", fresh + "-wal": "old log", kept: "earlier"}, kept+"-wal")
	if err := os.Remove(kept); err != nil {
		t.Fatal(err)
	}

	// The catalog and its log, kept together, the catalog said first.
	write(map[string]string{fresh + "-shm": "old shm"})
	moved, err := KeepLeftover(fresh, at)
	if err != nil {
		t.Fatal(err)
	}
	want := []Moved{{fresh, kept}, {fresh + "-wal", kept + "-wal"}, {fresh + "-shm", kept + "-shm"}}
	if !slices.Equal(moved, want) {
		t.Errorf("moved %v, want %v", moved, want)
	}
	look(map[string]string{kept: "old", kept + "-wal": "old log", kept + "-shm": "old shm"}, fresh, fresh+"-wal", fresh+"-shm")

	// A log alone is kept too.
	write(map[string]string{fresh + "-wal": "a log"})
	later := time.Date(2026, 11, 21, 6, 31, 0, 0, time.UTC).UnixNano()
	moved, err = KeepLeftover(fresh, later)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Moved{{fresh + "-wal", fresh + "-20261121T063100Z-wal"}}; !slices.Equal(moved, want) {
		t.Errorf("moved %v, want %v", moved, want)
	}
	look(map[string]string{fresh + "-20261121T063100Z-wal": "a log", kept: "old"}, fresh+"-wal")
}

// The highest id a catalog ever gave an operation and a file is its table's counter, which stays where a row removed
// left it and which a counter started past a disk's names moves, and never less than the highest id a row holds: 0
// for a table that gave none (specs.md §9). A disk that names one past it holds what the catalog never knew.
func TestIDsGiven(t *testing.T) {
	db, _ := newPool(t)
	ctx := t.Context()
	want := func(when string, op, file int64) {
		t.Helper()
		got, err := IDsGiven(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		if got != (Given{Op: op, File: file}) {
			t.Errorf("%s: %+v, want operations %d and files %d", when, got, op, file)
		}
	}
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	want("a catalog that gave none", 0, 0)
	exec("INSERT INTO ops(disk_id, kind, path, started_ns, state) VALUES ('d', 'trash', x'61', 0, 'done')")
	exec("INSERT INTO files(lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (x'61', 1, 0, 0, 'manual', 'ok', 0, 0)")
	exec("INSERT INTO files(lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (x'62', 1, 0, 0, 'manual', 'ok', 0, 0)")
	want("rows", 1, 2)
	exec("DELETE FROM files")
	exec("DELETE FROM ops")
	want("rows removed", 1, 2)
	if err := StartOpsAfter(ctx, db, 40); err != nil {
		t.Fatal(err)
	}
	if err := StartFilesAfter(ctx, db, 7); err != nil {
		t.Fatal(err)
	}
	want("counters started past names", 40, 7)
	// A row past its table's counter, which nothing of Atoll's writes: the counter read alone would say less.
	exec("INSERT INTO ops(id, disk_id, kind, path, started_ns, state) VALUES (90, 'd', 'trash', x'61', 0, 'done')")
	exec("UPDATE sqlite_sequence SET seq = 40 WHERE name = 'ops'")
	exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (50, x'63', 1, 0, 0, 'manual', 'ok', 0, 0)")
	exec("UPDATE sqlite_sequence SET seq = 7 WHERE name = 'files'")
	want("a row past the counter", 90, 50)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := IDsGiven(ctx, db); err == nil {
		t.Error("a catalog closed gave its ids")
	}
}

// A rebuild reads the ids the catalog it replaces gave, read-only, before it sets it aside, and starts past them; it
// starts 2^32 past the disks' names when that catalog cannot be read, gone, damaged or no catalog: a backup of it, put
// back, then names nothing the new one made (specs.md §9; flaw 91 of conformance/models/README.md).
func TestARebuildStartsPastTheOldCatalog(t *testing.T) {
	db, file := newPool(t)
	ctx := t.Context()
	if err := StartOpsAfter(ctx, db, 12); err != nil {
		t.Fatal(err)
	}
	if err := StartFilesAfter(ctx, db, 30); err != nil {
		t.Fatal(err)
	}
	if err := Checkpoint(ctx, file); err != nil {
		t.Fatal(err)
	}
	if got, err := OldIDsGiven(ctx, file); err != nil || got != (Given{Op: 12, File: 30}) {
		t.Errorf("the old catalog's ids: %+v, %v", got, err)
	}
	// Read-only: the catalog read is as it was, and its counters with it.
	if got, err := IDsGiven(ctx, db); err != nil || got != (Given{Op: 12, File: 30}) {
		t.Errorf("the catalog after the read: %+v, %v", got, err)
	}
	gone := filepath.Join(t.TempDir(), "catalog.db")
	if _, err := OldIDsGiven(ctx, gone); err == nil {
		t.Error("a catalog that is not there gave its ids")
	}
	damaged := filepath.Join(t.TempDir(), "catalog.db")
	if err := os.WriteFile(damaged, []byte("not a catalog"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OldIDsGiven(ctx, damaged); err == nil {
		t.Error("a file that is no catalog gave its ids")
	}
	if _, err := OldIDsGiven(ctx, filepath.Join(damaged, "catalog.db")); err == nil {
		t.Error("a catalog below a file, which cannot be looked at, gave its ids")
	}
	// A catalog whose ids can be read and its newest time cannot, with no events.
	noEvents := filepath.Join(t.TempDir(), "catalog.db")
	old, err := sql.Open("sqlite", noEvents)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.ExecContext(ctx, "CREATE TABLE ops(id INTEGER PRIMARY KEY AUTOINCREMENT); CREATE TABLE files(id INTEGER PRIMARY KEY AUTOINCREMENT)"); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OldIDsGiven(ctx, noEvents); err == nil {
		t.Error("a catalog with no events gave its ids and its newest time")
	}
	for _, c := range []struct {
		name  string
		disks Given
		old   Given
		read  bool
		want  Given
	}{
		{"the old catalog past the disks", Given{Op: 3, File: 1}, Given{Op: 12, File: 30}, true, Given{Op: 12, File: 30}},
		{"the disks past the old catalog", Given{Op: 40, File: 50}, Given{Op: 12, File: 30}, true, Given{Op: 40, File: 50}},
		{"each its own", Given{Op: 40, File: 1}, Given{Op: 12, File: 30}, true, Given{Op: 40, File: 30}},
		{"an old catalog past the names", Given{}, Given{Op: MaxID, File: MaxID}, true, Given{Op: MaxNamedID, File: MaxNamedID}},
		{"none read", Given{Op: 7, File: 2}, Given{}, false, Given{Op: 7 + PastUnread, File: 2 + PastUnread}},
		{"none read, the disks naming none", Given{}, Given{}, false, Given{Op: PastUnread, File: PastUnread}},
		{"none read, near the names' end", Given{Op: MaxNamedID - 1, File: MaxNamedID - PastUnread}, Given{}, false, Given{Op: MaxNamedID, File: MaxNamedID}},
	} {
		if got := StartPast(c.disks, c.old, c.read); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
