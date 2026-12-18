package view

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// A look at a name at the top of a disk leaves the disk's root open: the roots are kept from one check to the next,
// and the next look, at the top or below it, still reads through the same root (walk; specs.md §21.2).
func TestALookAtTheTopOfADiskLeavesItsRootOpen(t *testing.T) {
	b := newFalloverBench(t)
	if err := os.WriteFile(filepath.Join(b.top, "t1", "notes.txt"), []byte("my note"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.exec(`INSERT INTO view_ops(id, kind, disk_id, lpath, folder, state, at_ns) VALUES (1, 'create', 't1', CAST('notes.txt' AS BLOB), 0, 'done', 1)`)
	for i := range 2 {
		n, err := b.tree.Lookup(t.Context(), "notes.txt")
		if err != nil || n == nil || n.Disk != "t1" || n.Size != 7 {
			t.Fatalf("look %d at the top: %+v, %v; want t1's file", i+1, n, err)
		}
	}
	if n, err := b.tree.Lookup(t.Context(), "Films/a.mkv"); err != nil || n == nil || n.Disk != "t1" {
		t.Errorf("a file below the top after: %+v, %v; want t1's copy", n, err)
	}
}

// A mode, an owner or a group the catalog holds presents itself only as a uint32 holds it: none when absent, negative
// or past 2^32-1, 0 and 2^32-1 as they are (uint32Of).
func TestAnIDTheCatalogHoldsPresentsOnlyWithinUint32(t *testing.T) {
	for _, tc := range []struct {
		v    sql.NullInt64
		want int64
	}{
		{sql.NullInt64{}, -1},
		{sql.NullInt64{Int64: 0, Valid: true}, 0},
		{sql.NullInt64{Int64: -1, Valid: true}, -1},
		{sql.NullInt64{Int64: 1<<32 - 1, Valid: true}, 1<<32 - 1},
		{sql.NullInt64{Int64: 1 << 32, Valid: true}, -1},
	} {
		got := uint32Of(tc.v)
		switch {
		case tc.want < 0 && got != nil:
			t.Errorf("%+v: %d, want none", tc.v, *got)
		case tc.want >= 0 && (got == nil || int64(*got) != tc.want):
			t.Errorf("%+v: %v, want %d", tc.v, got, tc.want)
		}
	}
}
