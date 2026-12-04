package catalog

import (
	"slices"
	"testing"
)

// A folder's rename through the view journals the disks that held the folder, each once, in byte order, in the
// transaction of its row, and OpenViewOps gives them back; any other operation journals none, and is held on every
// disk, as a folder's rename from before migration 0028 is (specs.md §9, §21.2; the maintainer's remedy of 2026-12-04,
// "Journal the holders"). Once a pass took a rename in, the view's open operations leave it out, its holders with it,
// and its rows stay.
func TestAFolderRenameOfTheViewJournalsItsHolders(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	journal := func(v *ViewOp) {
		t.Helper()
		v.AtNS = 10
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
	}
	file := &ViewOp{Kind: ViewRename, Disk: "u2", Path: "Shows/D/x.mkv", Path2: "Shows/D/y.mkv", FileKey: "7", Holders: []string{"u2"}}
	folder := &ViewOp{Kind: ViewRename, Disk: "u3", Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5", Holders: []string{"u3", "u1", "u3"}}
	made := &ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "Shows/F", Holders: []string{"u1"}}
	journal(file)
	journal(folder)
	journal(made)
	if got := b.count("SELECT count(*) FROM view_holders"); got != 2 {
		t.Errorf("the journal holds %d holders, not the folder's two", got)
	}
	open, err := OpenViewOps(ctx, b.sql())
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 3 {
		t.Fatalf("the view has %d operations open, not 3", len(open))
	}
	if open[0].Holders != nil || open[2].Holders != nil {
		t.Errorf("an operation other than a folder's rename has holders: %v, %v", open[0].Holders, open[2].Holders)
	}
	if got := open[1].Holders; !slices.Equal(got, []string{"u1", "u3"}) {
		t.Errorf("the folder's rename has holders %v, not [u1 u3]", got)
	}
	for disk, want := range map[string]bool{"u1": true, "u2": false, "u3": true} {
		if got := open[1].HeldOn(disk); got != want {
			t.Errorf("the folder's rename held on %s: %v, not %v", disk, got, want)
		}
	}
	if !open[0].HeldOn("u9") || !open[2].HeldOn("u9") {
		t.Error("an operation that journaled no holders is not held on every disk")
	}

	if err := TakeViewOps(ctx, b.sql(), []int64{folder.ID}, 20); err != nil {
		t.Fatal(err)
	}
	if open, err = OpenViewOps(ctx, b.sql()); err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 || open[0].ID != file.ID || open[1].ID != made.ID || open[0].Holders != nil || open[1].Holders != nil {
		t.Errorf("past the take-in, the view's open operations are %+v", open)
	}
	if got := b.count("SELECT count(*) FROM view_holders WHERE view_op_id = ?", folder.ID); got != 2 {
		t.Errorf("past the take-in, the journal holds %d of the folder's holders, not 2", got)
	}
}
