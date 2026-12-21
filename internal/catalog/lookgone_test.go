package catalog

import (
	"database/sql"
	"testing"
)

// A changed copy whose look a modification takes in is there, at its place, with what the look found: whatever mark of
// a copy gone its row held, from a walk that found it gone before another file came to its name, goes, as a walk's look
// of it there would clear it (specs.md §15.4). Before, the row kept its mark: no copy job took it as a source until the
// next whole walk, and the passes came to rest with the file short of a copy (the random test of the passes, seed
// 84336).
func TestAModificationTakesInAChangedCopyAsThere(t *testing.T) {
	for _, kind := range []string{ModModified, ModMetadata} {
		t.Run(kind, func(t *testing.T) {
			db, _ := newPool(t)
			ctx := t.Context()
			if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0)}); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteWalk(ctx, db, "t1", 10, &Walk{StampNS: 10, Copies: []NewCopy{{Path: "a", Size: 1, FileKey: "1", Nlink: 1, Mode: 0o644}}}); err != nil {
				t.Fatal(err)
			}
			exec(t, db, "UPDATE copies SET gone_ns = 20, gone_kind = 'gone', verified_ns = 5")
			var id int64
			if err := db.QueryRowContext(ctx, "SELECT id FROM files WHERE lpath = ?", []byte("a")).Scan(&id); err != nil {
				t.Fatal(err)
			}
			m := &Modification{FileID: id, Path: "a", Kind: kind, Changed: []ChangedCopy{{Disk: "t1", FileKey: "2", Nlink: 1, Size: 1, Mode: 0o600, Replaced: true, StampNS: 30}}}
			if kind == ModModified {
				m.Hash = make([]byte, 32)
			} else {
				m.Unread = true
			}
			if err := ApplyModification(ctx, db, 40, m); err != nil {
				t.Fatal(err)
			}
			var goneNS sql.NullInt64
			var goneKind sql.NullString
			var key string
			if err := db.QueryRowContext(ctx, "SELECT gone_ns, gone_kind, file_key FROM copies WHERE file_id = ?", id).Scan(&goneNS, &goneKind, &key); err != nil {
				t.Fatal(err)
			}
			if goneNS.Valid || goneKind.Valid || key != "2" {
				t.Errorf("the copy taken in is gone since %v (%v), its key %q, want there, its key 2", goneNS, goneKind, key)
			}
		})
	}
}
