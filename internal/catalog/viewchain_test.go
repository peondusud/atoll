package catalog

import "testing"

// A pass's rename for a disk that missed a folder's rename of the view and the later renames that carried it on goes
// from the old name to the chain's end in one rename, which neither that rename nor the renames of its chain hold, nor
// one before them; one past the chain at either name does, and so does a chain broken by another operation at one of
// its names, or with a rename of it under way (conformance/models/README.md, flaws 44 and 45, the maintainer's remedy
// of 2026-12-05, "wait then follow"). Asked by a folder's job, as before, every one of them holds it.
func TestAPassRenameCarryingAChainOfTheViewIsHeldByNoneOfIt(t *testing.T) {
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
	journal := func(v *ViewOp) {
		t.Helper()
		begin(v)
		finish(v)
	}
	held := func(path, target string, chain bool) bool {
		t.Helper()
		held, err := ViewHoldsRename(ctx, b.sql(), "u1", path, target, "", &ViewHold{Chain: chain})
		if err != nil {
			t.Fatal(err)
		}
		return held
	}

	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5"})
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/E", Path2: "Shows/D", Folder: true, FileKey: "5"})
	journal(&ViewOp{Kind: ViewCreate, Path: "Shows/D/new.mkv"})
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/F", Folder: true, FileKey: "5"})
	if held("Shows/E", "Shows/F", true) {
		t.Error("the chain of the rename back holds the pass's rename to its end")
	}
	if !held("Shows/E", "Shows/F", false) {
		t.Error("a folder's job from the old name to the chain's end is no longer held by the chain")
	}
	if !held("Shows/E", "Shows/D", true) {
		t.Error("a pass's rename to the rename back's own new name, past which the chain went on, is not held")
	}
	above := &ViewOp{Kind: ViewRename, Path: "Shows", Path2: "TV", Folder: true, FileKey: "3"}
	begin(above)
	if !held("Shows/E", "Shows/F", true) {
		t.Error("a rename of a folder above the chain, under way, does not hold the pass's rename")
	}
	finish(above)
	if held("TV/E", "TV/F", true) {
		t.Error("the chain, carried on by the rename of a folder above it, holds the pass's rename to its end")
	}
	// What the view made at the chain's old name since is its own, which the disk that missed the chain does not hold:
	// it holds nothing (flaw 44's cases at the old name, the maintainer's remedy of 2026-12-05, "made-past"). Anything
	// else there still does, as it breaks the chain.
	journal(&ViewOp{Kind: ViewMkdir, Path: "TV/E", Folder: true})
	if held("TV/E", "TV/F", true) {
		t.Error("a folder the view made at the old name past the chain holds the pass's rename")
	}
	if !held("TV/E", "TV/F", false) {
		t.Error("a folder's job from the old name is no longer held by a folder made there")
	}
	journal(&ViewOp{Kind: ViewRmdir, Path: "TV/E", Folder: true})
	if held("TV/E", "TV/F", true) {
		t.Error("the removal of a folder the view made at the old name past the chain holds the pass's rename")
	}
	journal(&ViewOp{Kind: ViewRename, Path: "Other/X", Path2: "TV/E", Folder: true, FileKey: "8"})
	if held("TV/E", "TV/F", true) {
		t.Error("a folder the view renamed onto the old name past the chain holds the pass's rename")
	}
	journal(&ViewOp{Kind: ViewRename, Path: "TV/E", Path2: "TV/G", Folder: true, FileKey: "8"})
	if held("TV/E", "TV/F", true) {
		t.Error("the rename elsewhere of what the view renamed onto the old name holds the pass's rename")
	}
	journal(&ViewOp{Kind: ViewRmdir, Path: "TV/E", Folder: true})
	if !held("TV/E", "TV/F", true) {
		t.Error("a removal at the old name of nothing the view put there does not hold the pass's rename")
	}
}

// ViewChainOf follows a folder's rename through the later renames of the view that carry it on, of that folder or of
// one above it, and says whether another operation of the view touches the old name or a name it passed: one inside
// the folder does not.
func TestAViewChainFollowsTheLaterRenamesThatCarryAFolderOn(t *testing.T) {
	rename := func(id int64, from, to string) ViewOp {
		return ViewOp{ID: id, Kind: ViewRename, Folder: true, State: OpDone, Path: from, Path2: to}
	}
	for _, tc := range []struct {
		name  string
		ops   []ViewOp
		from  string
		end   string
		last  int64
		whole bool
	}{
		{"alone", []ViewOp{rename(1, "S/D", "S/E")}, "S/D", "S/E", 1, true},
		{"carried on", []ViewOp{rename(1, "S/D", "S/E"), rename(2, "S/E", "S/F"), rename(3, "S/F", "S/G")}, "S/D", "S/G", 3, true},
		{"a file inside", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewCreate, State: OpDone, Path: "S/E/x"}}, "S/D", "S/E", 1, true},
		{"a folder above", []ViewOp{rename(1, "S/D", "S/E"), rename(2, "S", "T")}, "T/D", "T/E", 2, true},
		{"back to a name passed", []ViewOp{rename(1, "S/D", "S/E"), rename(2, "S/E", "S/F"), rename(3, "S/F", "S/E")}, "S/D", "S/F", 2, false},
		{"back to the old name", []ViewOp{rename(1, "S/D", "S/E"), rename(2, "S/E", "S/D")}, "S/D", "S/D", 2, true},
		{"under way", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewRename, Folder: true, State: OpPlanned, Path: "S/E", Path2: "S/F"}}, "S/D", "S/E", 1, false},
		{"removed at the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewRmdir, State: OpDone, Path: "S/D"}}, "S/D", "S/E", 1, false},
		{"renamed from the old name", []ViewOp{rename(1, "S/D", "S/E"), rename(2, "S/D", "S/G")}, "S/D", "S/E", 1, false},
		// What the view makes at the old name is its own, no undoing of the rename ("made-past").
		{"a folder made at the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewMkdir, State: OpDone, Path: "S/D"}}, "S/D", "S/E", 1, true},
		{"a file made at the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewCreate, State: OpDone, Path: "S/D"}}, "S/D", "S/E", 1, true},
		{"a link made at the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewSymlink, State: OpDone, Path: "S/D"}}, "S/D", "S/E", 1, true},
		{"a hard link given the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewLink, State: OpDone, Path: "S/E/x", Path2: "S/D"}}, "S/D", "S/E", 1, true},
		{"a hard link made from the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewLink, State: OpDone, Path: "S/D", Path2: "S/x"}}, "S/D", "S/E", 1, false},
		{"made and removed at the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewMkdir, State: OpDone, Path: "S/D"}, {ID: 3, Kind: ViewRmdir, State: OpDone, Path: "S/D"}}, "S/D", "S/E", 1, true},
		{"a file made and deleted at the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewCreate, State: OpDone, Path: "S/D"}, {ID: 3, Kind: ViewUnlink, State: OpDone, Path: "S/D"}}, "S/D", "S/E", 1, true},
		{"made, removed and removed again", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewMkdir, State: OpDone, Path: "S/D"}, {ID: 3, Kind: ViewRmdir, State: OpDone, Path: "S/D"}, {ID: 4, Kind: ViewRmdir, State: OpDone, Path: "S/D"}}, "S/D", "S/E", 1, false},
		{"made, removed and made again", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewMkdir, State: OpDone, Path: "S/D"}, {ID: 3, Kind: ViewRmdir, State: OpDone, Path: "S/D"}, {ID: 4, Kind: ViewCreate, State: OpDone, Path: "S/D"}}, "S/D", "S/E", 1, true},
		{"a folder renamed onto the old name", []ViewOp{rename(1, "S/D", "S/E"), rename(2, "S/X", "S/D")}, "S/D", "S/E", 1, true},
		{"a file renamed onto the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewRename, State: OpDone, Path: "S/x", Path2: "S/D"}}, "S/D", "S/E", 1, true},
		{"renamed onto the old name from a name the chain passed", []ViewOp{rename(1, "S/D", "S/E"), rename(2, "S/E", "S/F"), {ID: 3, Kind: ViewRename, State: OpDone, Path: "S/E", Path2: "S/D"}}, "S/D", "S/F", 2, false},
		{"made and renamed away", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewMkdir, State: OpDone, Path: "S/D"}, rename(3, "S/D", "S/G")}, "S/D", "S/E", 1, true},
		{"made and renamed onto the new name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewCreate, State: OpDone, Path: "S/D"}, {ID: 3, Kind: ViewReplace, State: OpDone, Path: "S/D", Path2: "S/E"}}, "S/D", "S/E", 1, false},
		{"made at the old name a rename above moved", []ViewOp{rename(1, "S/D", "S/E"), rename(2, "S", "T"), {ID: 3, Kind: ViewMkdir, State: OpDone, Path: "T/D"}}, "T/D", "T/E", 2, true},
		{"made at the new name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewMkdir, State: OpDone, Path: "S/E"}}, "S/D", "S/E", 1, false},
		{"made above the old name", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewMkdir, State: OpDone, Path: "S"}}, "S/D", "S/E", 1, false},
		{"a write", []ViewOp{rename(1, "S/D", "S/E"), {ID: 2, Kind: ViewWrite, State: OpDone, Path: "S/E"}}, "S/D", "S/E", 1, true},
	} {
		c := ViewChainOf(tc.ops, &tc.ops[0])
		if c.From != tc.from || c.End != tc.end || c.Last != tc.last || c.Whole != tc.whole {
			t.Errorf("%s: from %s to %s, last %d, whole %v; want from %s to %s, last %d, whole %v",
				tc.name, c.From, c.End, c.Last, c.Whole, tc.from, tc.end, tc.last, tc.whole)
		}
	}
}
