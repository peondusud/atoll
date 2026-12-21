package catalog

import (
	"testing"
)

// One page of decisions in which a file goes, no copy of it left, and another takes its name: the file that goes leaves
// its name before the other is given it, whatever their order in the page. Before, the names were given first, and the
// page failed on the uniqueness of a path, the pass with it, at each pass (found by the random test of the passes, seed
// 83283: a file renamed directly onto the name of a file whose only copy is on a disk failed since).
func TestADecisionGivesANameAFileThatGoesInTheSamePageLeaves(t *testing.T) {
	for _, order := range []string{"the one that goes first", "the one that takes the name first"} {
		t.Run(order, func(t *testing.T) {
			db, _ := newPool(t)
			ctx := t.Context()
			if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0), oneDisk("t3", "u3", 1)}); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteWalk(ctx, db, "t3", 1, &Walk{Copies: []NewCopy{{Path: "Films/g", Size: 4, FileKey: "7", Nlink: 1, Mode: 0o644}}}); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteWalk(ctx, db, "t1", 2, &Walk{Copies: []NewCopy{{Path: "Shows/g", Size: 5, FileKey: "8", Nlink: 1, Mode: 0o644}}}); err != nil {
				t.Fatal(err)
			}
			var gone, moved int64
			if err := db.QueryRowContext(ctx, "SELECT id FROM files WHERE lpath = CAST('Films/g' AS BLOB)").Scan(&gone); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRowContext(ctx, "SELECT id FROM files WHERE lpath = CAST('Shows/g' AS BLOB)").Scan(&moved); err != nil {
				t.Fatal(err)
			}
			goes := FileChange{ID: gone, Path: "Films/g", Rows: []RowChange{{Disk: "t3", Drop: true}}, DropFile: true}
			takes := FileChange{ID: moved, Path: "Shows/g", NewPath: "Films/g", Rows: []RowChange{{Disk: "t1", Clear: true}}}
			page := []FileChange{goes, takes}
			if order != "the one that goes first" {
				page = []FileChange{takes, goes}
			}
			if err := ApplyDecisions(ctx, db, 100, page); err != nil {
				t.Fatalf("the page fails: %v", err)
			}
			if n := countOf(t, db, "SELECT count(*) FROM files WHERE id = ?", gone); n != 0 {
				t.Error("the file with no copy left stays")
			}
			if n := countOf(t, db, "SELECT count(*) FROM files WHERE id = ? AND lpath = CAST('Films/g' AS BLOB)", moved); n != 1 {
				t.Error("the file moved does not hold its new name")
			}
		})
	}
}
