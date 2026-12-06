package catalog

import "testing"

// A pass's rename for a disk that made a folder's rename of the view, from the end of its chain to where a user renamed
// that folder directly on another disk, is held by neither that rename nor the renames of its chain; any other
// operation of the view at, below or above either name holds it, and so does a chain broken by another operation at one
// of its names (conformance/models/README.md, observation 1 of 2026-12-05, the maintainer's remedy that day, "follow
// t1's direct rename"; ViewHoldsPast in ViewNames.tla). Asked by a folder's job, as before, every one of them holds it.
func TestAPassRenameFollowingAFolderPastTheViewIsHeldByNoneOfItsChain(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online')`)
	at := int64(10)
	journal := func(v *ViewOp) {
		t.Helper()
		v.Disk, v.AtNS = "u1", at
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		if err := FinishViewOp(ctx, b.sql(), v, OpDone, false, at+1); err != nil {
			t.Fatal(err)
		}
		at += 2
	}
	held := func(path, target string, past bool) bool {
		t.Helper()
		held, err := ViewHoldsRename(ctx, b.sql(), "u1", path, target, "", &ViewHold{Past: past})
		if err != nil {
			t.Fatal(err)
		}
		return held
	}

	journal(&ViewOp{Kind: ViewRename, Path: "Other/D", Path2: "Other/B", Folder: true, FileKey: "5"})
	if held("Other/B", "Other/C", true) {
		t.Error("the view's rename holds the pass's rename from its end")
	}
	if !held("Other/B", "Other/C", false) {
		t.Error("a folder's job from the rename's new name is no longer held by it")
	}
	journal(&ViewOp{Kind: ViewRename, Path: "Other/B", Path2: "Other/E", Folder: true, FileKey: "5"})
	if held("Other/E", "Other/C", true) {
		t.Error("the chain holds the pass's rename from its end")
	}
	if !held("Other/B", "Other/C", true) {
		t.Error("a pass's rename from a name the chain passed, not its end, is not held")
	}
	// A file the view writes inside the folder is not of the chain: it holds the rename as any operation below its names.
	journal(&ViewOp{Kind: ViewCreate, Path: "Other/E/new.mkv"})
	if !held("Other/E", "Other/C", true) {
		t.Error("a file the view made below the chain's end does not hold the pass's rename")
	}
}

// Past the chain, an operation of the view at the rename's new name holds it, and so does one below the chain's end.
func TestAPassRenameFollowingAFolderPastTheViewIsHeldAtItsNewName(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online')`)
	at := int64(10)
	journal := func(v *ViewOp) {
		t.Helper()
		v.Disk, v.AtNS = "u1", at
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		if err := FinishViewOp(ctx, b.sql(), v, OpDone, false, at+1); err != nil {
			t.Fatal(err)
		}
		at += 2
	}
	held := func(path, target string) bool {
		t.Helper()
		held, err := ViewHoldsRename(ctx, b.sql(), "u1", path, target, "", &ViewHold{Past: true})
		if err != nil {
			t.Fatal(err)
		}
		return held
	}

	journal(&ViewOp{Kind: ViewRename, Path: "Other/D", Path2: "Other/B", Folder: true, FileKey: "5"})
	journal(&ViewOp{Kind: ViewMkdir, Path: "Other/C", Folder: true})
	if !held("Other/B", "Other/C") {
		t.Error("a folder the view made at the new name does not hold the pass's rename")
	}
	if held("Other/B", "Other/F") {
		t.Error("a folder the view made elsewhere holds the pass's rename")
	}
	journal(&ViewOp{Kind: ViewMkdir, Path: "Other/B/sub", Folder: true})
	if !held("Other/B", "Other/F") {
		t.Error("a folder the view made below the chain's end does not hold the pass's rename")
	}
}
