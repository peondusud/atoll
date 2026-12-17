package writer

import (
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// writesOf counts the writes the view journaled at Films/a.mkv, and those of them still held open.
func (b *bench) writesOf() (all, held int) {
	b.t.Helper()
	return b.count(`SELECT count(*) FROM view_ops WHERE kind = 'write' AND lpath = CAST('Films/a.mkv' AS BLOB)`),
		b.count(`SELECT count(*) FROM view_ops WHERE kind = 'write' AND state = 'open' AND lpath = CAST('Films/a.mkv' AS BLOB)`)
}

// A file opened to write while it is open to write already shares the row that holds it open, whatever the view
// journaled at other paths since; once a row of another kind touches the path, the next open journals a write of its
// own, after it; a change of a file's attributes journals none right after a write of the file, and else one done, held
// open by no handle (journalWrite; specs.md §21.2).
func TestTheViewJournalsAWriteOnceWhileItsFileIsOpen(t *testing.T) {
	b := newBench(t, "ext4")
	ctx := t.Context()
	first, err := b.w.Open(ctx, "Films/a.mkv", b.lookup("Films/a.mkv"), root)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := b.w.Create(ctx, "Films/b.mkv", 0o644, root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.w.Open(ctx, "Films/a.mkv", b.lookup("Films/a.mkv"), root)
	if err != nil {
		t.Fatal(err)
	}
	if all, held := b.writesOf(); all != 1 || held != 1 {
		t.Errorf("opened twice with another file made between: %d writes, %d held, want the one held", all, held)
	}
	for _, f := range []*File{first, other, second} {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if all, held := b.writesOf(); all != 1 || held != 0 {
		t.Fatalf("closed: %d writes, %d held, want the one done", all, held)
	}
	if err := b.w.SetXattr(ctx, "Films/a.mkv", b.lookup("Films/a.mkv"), "user.DOSATTRIB", []byte("0x20"), 0, root); err != nil {
		t.Fatal(err)
	}
	third, err := b.w.Open(ctx, "Films/a.mkv", b.lookup("Films/a.mkv"), root)
	if err != nil {
		t.Fatal(err)
	}
	if all, held := b.writesOf(); all != 2 || held != 1 {
		t.Errorf("opened after an attribute's change: %d writes, %d held, want a second one held", all, held)
	}
	if err := third.Close(); err != nil {
		t.Fatal(err)
	}
	mode := uint32(0o600)
	if _, err := b.w.Setattr(ctx, "Films/a.mkv", b.lookup("Films/a.mkv"), &ops.UserAttrs{Mode: &mode}, Asked{Caller: root}); err != nil {
		t.Fatal(err)
	}
	if all, held := b.writesOf(); all != 2 || held != 0 {
		t.Errorf("its mode changed right after a write: %d writes, %d held, want that write alone", all, held)
	}
	if err := b.w.SetXattr(ctx, "Films/a.mkv", b.lookup("Films/a.mkv"), "user.DOSATTRIB", []byte("0x21"), 0, root); err != nil {
		t.Fatal(err)
	}
	mode = 0o640
	if _, err := b.w.Setattr(ctx, "Films/a.mkv", b.lookup("Films/a.mkv"), &ops.UserAttrs{Mode: &mode}, Asked{Caller: root}); err != nil {
		t.Fatal(err)
	}
	if all, held := b.writesOf(); all != 3 || held != 0 {
		t.Errorf("its mode changed after an attribute's change: %d writes, %d held, want a third one done", all, held)
	}
}
