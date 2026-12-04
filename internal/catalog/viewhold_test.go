package catalog

import "testing"

// Past the very rename a folder's job carries out, an operation of the view no pass has taken in holds that job only
// at or above one of its names: one strictly inside the folder, a file made, deleted or renamed in it, leaves the
// rename back the last of the view at its names (specs.md §15.12), and the job that takes it to the disk that missed
// it runs. Before, such an operation held the job for good, and the rename back was never taken in (the maintainer's
// remedy of 2026-12-04 for the first flaw candidate of that day). Without such a rename open, an operation below
// either name still holds a rename, as before.
func TestAViewOperationInsideTheFolderPastTheVeryRenameHoldsNothing(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online')`)
	at := int64(10)
	journal := func(v *ViewOp) {
		t.Helper()
		v.Disk, v.AtNS = "u1", at
		at++
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		if v.State == OpPlanned {
			if err := FinishViewOp(ctx, b.sql(), v, OpDone, false, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	held := func(path, target string) bool {
		t.Helper()
		held, err := ViewHoldsRename(ctx, b.sql(), path, target, &ViewHold{})
		if err != nil {
			t.Fatal(err)
		}
		return held
	}

	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5"})
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/E", Path2: "Shows/D", Folder: true, FileKey: "5"})
	for _, v := range []*ViewOp{
		{Kind: ViewCreate, Path: "Shows/D/new.mkv"},
		{Kind: ViewWrite, Path: "Shows/D/new.mkv"},
		{Kind: ViewRename, Path: "Shows/D/e2.mkv", Path2: "Shows/D/e3.mkv", FileKey: "7"},
		{Kind: ViewMkdir, Path: "Shows/D/Extras"},
	} {
		journal(v)
		if held("Shows/E", "Shows/D") {
			t.Errorf("a %s at %s inside the folder, past the rename back, holds the job that carries it out", v.Kind, v.Path)
		}
	}
	journal(&ViewOp{Kind: ViewCreate, Path: "Shows/X/a.mkv"})
	if !held("Shows/X", "Shows/Y") {
		t.Error("with no such rename open, an operation below the old name no longer holds a rename")
	}
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/F", Folder: true, FileKey: "5"})
	if !held("Shows/E", "Shows/D") {
		t.Error("a later rename at the folder's name does not hold the job")
	}
}
