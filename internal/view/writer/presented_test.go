package writer

import (
	"database/sql"
	"slices"
	"testing"
)

// presentedOf gives what the replacements of the view journaled of the file they replaced, oldest first: its files.id,
// 0 for the view's own, -1 for none (view_ops.presented_id, migration 0039).
func (b *bench) presentedOf() []int64 {
	b.t.Helper()
	rows, err := b.w.db.QueryContext(b.t.Context(), "SELECT presented_id FROM view_ops WHERE kind = 'replace' ORDER BY id")
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id sql.NullInt64
		if err := rows.Scan(&id); err != nil {
			b.t.Fatal(err)
		}
		out = append(out, map[bool]int64{true: id.Int64, false: -1}[id.Valid])
	}
	if err := rows.Err(); err != nil {
		b.t.Fatal(err)
	}
	return out
}

// A replacement of the view journals the file it presented at the name it lands on: the passes read by it which file
// a save replaced, whatever name a rename they decide since gives that file (specs.md §21.2; flaw 148 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-21, "journal the file presented"). A save onto a
// file of the catalog names it; a second save names it again, as what the first left there is that file's version; a
// save onto a file the view renamed names the file renamed; a rename onto what the view made itself names none.
func TestAReplacementJournalsTheFileThePathPresented(t *testing.T) {
	b := newBench(t, "ext4")
	ctx := t.Context()
	b.create("Films/.a.mkv.tmp1", "saved once")
	if err := b.w.Rename(ctx, "Films/.a.mkv.tmp1", "Films/a.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	b.create("Films/.a.mkv.tmp2", "saved twice")
	if err := b.w.Rename(ctx, "Films/.a.mkv.tmp2", "Films/a.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	if err := b.w.Rename(ctx, "Films/a.mkv", "Films/b.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	b.create("Films/.b.mkv.tmp", "saved at its new name")
	if err := b.w.Rename(ctx, "Films/.b.mkv.tmp", "Films/b.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	b.create("Films/c.mkv", "made through the view")
	b.create("Films/d.mkv", "made through the view too")
	if err := b.w.Rename(ctx, "Films/d.mkv", "Films/c.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	if got, want := b.presentedOf(), []int64{1, 1, 1, 0}; !slices.Equal(got, want) {
		t.Errorf("the replacements journal %v, want %v", got, want)
	}
}
