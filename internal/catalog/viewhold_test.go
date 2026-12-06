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
		held, err := ViewHoldsRename(ctx, b.sql(), "u1", path, target, "", &ViewHold{})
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

// The very rename a job carries out excuses itself and the operations before it at its names only once it is done:
// under way, it holds the job like any other operation of the view there, as it would find nothing to rename where the
// job had moved the folder (specs.md §15.12; conformance/models/README.md, flaw 40, the maintainer's remedy of
// 2026-12-04). Shows/D renamed through the view to Shows/E, back, then to Shows/E again, the third planned: a job from
// Shows/D to Shows/E, decided from the first, waits; once the third is done, it carries that one out.
func TestTheVeryRenameUnderWayHoldsItsJob(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online')`)
	at := int64(10)
	begin := func(v *ViewOp) {
		t.Helper()
		v.Disk, v.AtNS = "u1", at
		at++
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(v *ViewOp) {
		t.Helper()
		if err := FinishViewOp(ctx, b.sql(), v, OpDone, false, at); err != nil {
			t.Fatal(err)
		}
		at++
	}
	held := func(path, target string, since int64) bool {
		t.Helper()
		held, err := ViewHoldsRename(ctx, b.sql(), "u1", path, target, "", &ViewHold{Since: since})
		if err != nil {
			t.Fatal(err)
		}
		return held
	}

	alone := &ViewOp{Kind: ViewRename, Path: "Shows/A", Path2: "Shows/B", Folder: true, FileKey: "4"}
	begin(alone)
	if !held("Shows/A", "Shows/B", 0) {
		t.Error("a rename of the view at a job's very names, under way, does not hold the job")
	}
	finish(alone)
	if held("Shows/A", "Shows/B", 0) {
		t.Error("a rename of the view at a job's very names, done, holds the job that carries it out")
	}

	for _, v := range []*ViewOp{
		{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5"},
		{Kind: ViewRename, Path: "Shows/E", Path2: "Shows/D", Folder: true, FileKey: "5"},
	} {
		begin(v)
		finish(v)
	}
	third := &ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5"}
	begin(third)
	if !held("Shows/D", "Shows/E", 0) {
		t.Error("the third rename, under way, excuses the rename back before it: the job runs during it")
	}
	finish(third)
	if held("Shows/D", "Shows/E", 0) {
		t.Error("the third rename, done, does not excuse the rename back before it: the job never carries it out")
	}

	// A copy's rename by a pass reads the same rule, from the operations its pass did not decide from.
	file := &ViewOp{Kind: ViewRename, Path: "Shows/F/a.mkv", Path2: "Shows/F/b.mkv", FileKey: "9"}
	begin(file)
	if !held("Shows/F/a.mkv", "Shows/F/b.mkv", file.ID) {
		t.Error("a copy's rename waits for no rename of the view at its very names under way")
	}
	finish(file)
	if held("Shows/F/a.mkv", "Shows/F/b.mkv", file.ID) {
		t.Error("a rename of the view at a copy's very names, done, holds the copy's rename that carries it out")
	}
}
