package catalog

import (
	"database/sql"
	"testing"
)

// A rebuild's first event is dated the later of the clock and the newest time the old catalog saw, which it carries,
// and says whether the clock guard stands; with no such time, the clock's alone (specs.md §9, §15.6; flaw 95, "keep
// the time").
func TestARebuildsFirstEventKeepsTheNewestTimeTheOldCatalogSaw(t *testing.T) {
	for _, tc := range []struct {
		name   string
		now    int64
		old    sql.NullInt64
		at     int64
		behind bool
		data   string
	}{
		{"the old catalog saw later", 10, sql.NullInt64{Int64: 30, Valid: true}, 30, true, `{"old_newest_ns":30}`},
		{"the old catalog saw earlier", 40, sql.NullInt64{Int64: 30, Valid: true}, 40, false, `{"old_newest_ns":30}`},
		{"the old catalog saw the clock's time", 30, sql.NullInt64{Int64: 30, Valid: true}, 30, false, `{"old_newest_ns":30}`},
		{"no time of the old catalog", 10, sql.NullInt64{}, 10, false, `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _ := newPool(t)
			behind, err := RecordRebuild(t.Context(), db, tc.now, tc.old)
			if err != nil {
				t.Fatal(err)
			}
			if behind != tc.behind {
				t.Errorf("behind %v, want %v", behind, tc.behind)
			}
			var at int64
			var kind, data string
			if err := db.QueryRowContext(t.Context(), "SELECT ts_ns, kind, data FROM events").Scan(&at, &kind, &data); err != nil {
				t.Fatal(err)
			}
			if at != tc.at || kind != EventRebuild || data != tc.data {
				t.Errorf("event at %d, %q, %s, want at %d, %q, %s", at, kind, data, tc.at, EventRebuild, tc.data)
			}
		})
	}
}

// What a look records as its time (lookedTime): the time the kernel stamped then; while the clock is behind the newest
// time the catalog saw, that time when it is later; nothing for no look's time, the row's kept. A walk's new copies,
// a modification's changed copies and a metadata change of copies the view only touched record it alike (specs.md §9,
// §15.4, §15.6; flaws 94 and 95).
func TestALookRecordsItsTimeOrTheNewestTheCatalogSaw(t *testing.T) {
	db, _ := newPool(t)
	ctx := t.Context()
	if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0)}); err != nil {
		t.Fatal(err)
	}
	walk := func(now, stamp int64, path, key string) {
		t.Helper()
		if _, err := WriteWalk(ctx, db, "t1", now, &Walk{StampNS: stamp, Copies: []NewCopy{{Path: path, Size: 1, FileKey: key, Nlink: 1, Mode: 0o644}}}); err != nil {
			t.Fatal(err)
		}
	}
	looked := func(path string) string {
		t.Helper()
		var v sql.NullInt64
		if err := db.QueryRowContext(ctx, "SELECT c.looked_ns FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = ?", []byte(path)).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if !v.Valid {
			return "NULL"
		}
		return string(rune('0' + v.Int64/10))
	}
	walk(20, 10, "a", "1")
	exec(t, db, "INSERT INTO events(ts_ns, level, kind, data) VALUES (50, 'info', 'scan', '{}')")
	walk(60, 30, "b", "2") // the clock right: the stamp
	walk(40, 30, "c", "3") // the clock behind: the newest time seen
	walk(40, 70, "d", "4") // the clock behind, the stamp later still: the stamp
	walk(40, 0, "e", "5")  // no look's time
	for path, want := range map[string]string{"a": "1", "b": "3", "c": "5", "d": "7", "e": "NULL"} {
		if got := looked(path); got != want {
			t.Errorf("%s: looked at %s0, want %s0", path, got, want)
		}
	}
	idOf := func(path string) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, "SELECT id FROM files WHERE lpath = ?", []byte(path)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec(t, db, "UPDATE copies SET verified_ns = 5")
	for _, m := range []*Modification{
		{FileID: idOf("a"), Path: "a", Kind: ModMetadata, Unread: true, Changed: []ChangedCopy{{Disk: "t1", FileKey: "1", Nlink: 1, Size: 1, Mode: 0o600, StampNS: 30}}},
		{FileID: idOf("b"), Path: "b", Kind: ModMetadata, Unread: true, Changed: []ChangedCopy{{Disk: "t1", FileKey: "2", Nlink: 1, Size: 1, Mode: 0o600}}},
		{FileID: idOf("c"), Path: "c", Kind: ModModified, Hash: make([]byte, 32), Changed: []ChangedCopy{{Disk: "t1", FileKey: "3", Nlink: 1, Size: 1, Mode: 0o600, StampNS: 60}}},
	} {
		if err := ApplyModification(ctx, db, 60, m); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{"a": "3", "b": "3", "c": "6"} {
		if got := looked(path); got != want {
			t.Errorf("%s modified: looked at %s0, want %s0", path, got, want)
		}
	}
	if got := countOf(t, db, "SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath IN (CAST('a' AS BLOB), CAST('b' AS BLOB)) AND c.verified_ns = 5 AND c.mode = 384"); got != 2 {
		t.Errorf("%d copies the view only touched kept their verification and took their mode, want 2", got)
	}
}
