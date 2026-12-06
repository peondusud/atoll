package catalog

import "testing"

// carriedBench opens a catalog with disks u1, u2 and u3 and gives a function that journals an operation of the view on
// u1, done unless the state given is planned, keying the holders given (KeyViewHolder), one that asks whether a
// folder's job on a disk, of the folder whose inode is key, is held, with or without back, u1 holding at the job's
// new name the folder whose inode is 5 and u2 the one whose inode is 8, and one that asks it with back, the folders
// each disk holds there given.
func carriedBench(t *testing.T) (journal func(v *ViewOp, state string, keys map[string]string), held func(disk, key, path, target string, back bool) bool, heldAt func(disk, key, path, target string, at map[string]string) bool) {
	t.Helper()
	b := openForOps(t)
	ctx := t.Context()
	for _, id := range []string{"u1", "u2", "u3"} {
		b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', 0, '[]', 'online')`,
			id, id, "/"+id)
	}
	at := int64(10)
	journal = func(v *ViewOp, state string, keys map[string]string) {
		t.Helper()
		v.Disk, v.AtNS = "u1", at
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		for disk, key := range keys {
			if err := KeyViewHolder(ctx, b.sql(), v.ID, disk, key); err != nil {
				t.Fatal(err)
			}
		}
		if state != OpPlanned {
			if err := FinishViewOp(ctx, b.sql(), v, OpDone, false, at+1); err != nil {
				t.Fatal(err)
			}
		}
		at += 2
	}
	heldAt = func(disk, key, path, target string, at map[string]string) bool {
		t.Helper()
		held, err := ViewHoldsRename(ctx, b.sql(), disk, path, target, key, &ViewHold{Back: at != nil, BackAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return held
	}
	held = func(disk, key, path, target string, back bool) bool {
		t.Helper()
		if !back {
			return heldAt(disk, key, path, target, nil)
		}
		return heldAt(disk, key, path, target, map[string]string{"u1": "5", "u2": "8"})
	}
	return journal, held, heldAt
}

// A folder's job that carries back, on a disk, a folder's rename of the view from the end of its chain to its old name,
// as a user renamed that folder back directly on another disk, is held by neither that rename nor the renames of its
// chain; any other operation of the view at, below or above either name holds it, and so does a chain that does not
// start at the job's new name or does not end at its old one (conformance/models/README.md, flaw 50, the maintainer's
// remedy of 2026-12-06, "back-carried"; ViewHoldsCarried in ViewNames.tla). Asked without back, as before, every one of
// them holds it.
func TestAFolderJobCarryingAViewRenameBackIsHeldByNoneOfItsChain(t *testing.T) {
	journal, held, _ := carriedBench(t)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5",
		Holders: []string{"u1", "u2"}}, OpDone, map[string]string{"u2": "8"})
	if held("u1", "5", "Shows/E", "Shows/D", true) {
		t.Error("the view's rename holds the job carrying it back")
	}
	if !held("u1", "5", "Shows/E", "Shows/D", false) {
		t.Error("a folder's job back over the view's rename is no longer held by it without back")
	}
	if !held("u1", "5", "Shows/E", "Shows/F", true) {
		t.Error("a job from the rename's new name to another name than its old one is not held")
	}
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/E", Path2: "Shows/G", Folder: true, FileKey: "5"}, OpDone, nil)
	if held("u1", "5", "Shows/G", "Shows/D", true) {
		t.Error("the chain holds the job carrying it back from its end")
	}
	if !held("u1", "5", "Shows/E", "Shows/D", true) {
		t.Error("a job back from a name the chain passed, not its end, is not held")
	}
	// A file the view writes inside the folder is not of the chain: it holds the job as any operation below its names.
	journal(&ViewOp{Kind: ViewCreate, Path: "Shows/G/new.mkv"}, OpDone, nil)
	if !held("u1", "5", "Shows/G", "Shows/D", true) {
		t.Error("a file the view made below the chain's end does not hold the job")
	}
}

// Past the chain, an operation of the view at the job's new name, the chain's old one, holds it.
func TestAFolderJobCarryingAViewRenameBackIsHeldAtItsNewName(t *testing.T) {
	journal, held, _ := carriedBench(t)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5"}, OpDone, nil)
	journal(&ViewOp{Kind: ViewMkdir, Path: "Shows/D", Folder: true}, OpDone, nil)
	if !held("u1", "5", "Shows/E", "Shows/D", true) {
		t.Error("a folder the view made at the old name does not hold the job carrying the rename back")
	}
}

// A folder's job carries a rename of the view back only while another holder holds at that rename's old name the folder
// the rename keyed it with, as a user's rename back of it stands there: a holder the pass looked at, other than the
// job's own disk, by the key the rename gave it, or, the rename's own disk, by the one it journaled (flaw 50, the
// maintainer's remedy of 2026-12-06, "back-carried", a part the build needed, found by TLC on 2026-12-06 in
// ViewNamesMadePast; BackCarried in ViewNames.tla). With none, as when every holder holds the folder where the view put
// it, the rename holds the job as ever: a job queued before it, from the rename's new name to its old one, is not
// carried by it. Any of the other holders will do, whichever comes first by its name.
func TestAFolderJobCarriesARenameOfTheViewBackOnlyWhileAnotherHolderHoldsItsFolderAtTheOldName(t *testing.T) {
	journal, _, heldAt := carriedBench(t)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5",
		Holders: []string{"u1", "u2", "u3"}}, OpDone, map[string]string{"u2": "8", "u3": "9"})
	for _, c := range []struct {
		disk, key string
		at        map[string]string
		held      bool
	}{
		{"u1", "5", map[string]string{}, true},
		{"u1", "5", map[string]string{"u1": "5"}, true},
		{"u1", "5", map[string]string{"u2": "9"}, true},
		{"u1", "5", map[string]string{"u3": "8"}, true},
		{"u1", "5", map[string]string{"u2": ""}, true},
		{"u1", "5", map[string]string{"u2": "8"}, false},
		{"u1", "5", map[string]string{"u2": "9", "u3": "7"}, true},
		{"u1", "5", map[string]string{"u2": "9", "u3": "9"}, false},
		{"u2", "8", map[string]string{"u1": "6", "u3": "9"}, false},
		{"u2", "8", map[string]string{"u1": "5"}, false},
		{"u2", "8", map[string]string{"u1": "6", "u2": "8"}, true},
		{"u2", "8", map[string]string{"u1": "6", "u3": "5"}, true},
	} {
		if got := heldAt(c.disk, c.key, "Shows/E", "Shows/D", c.at); got != c.held {
			t.Errorf("the job on %s of the folder %q, the folders at the old name %v: held %v, not %v", c.disk, c.key, c.at, got, c.held)
		}
	}
}

// A folder's job carries back only a rename of the view that keyed its disk with the folder it takes: the key that
// rename gave a holder, or, with none, the one it journaled of its own disk. On a holder the rename did not key, or of
// another folder, as one a user made at the chain's end since, the rename holds the job as ever.
func TestAFolderJobCarriesBackOnlyARenameOfTheViewThatKeyedItsFolder(t *testing.T) {
	journal, held, _ := carriedBench(t)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5",
		Holders: []string{"u1", "u2", "u3"}}, OpDone, map[string]string{"u2": "8"})
	for _, c := range []struct {
		disk, key string
		held      bool
	}{
		{"u1", "5", false},
		{"u1", "6", true},
		{"u2", "8", false},
		{"u2", "5", true},
		{"u3", "9", true},
		{"u3", "", true},
		{"u1", "", true},
	} {
		if got := held(c.disk, c.key, "Shows/E", "Shows/D", true); got != c.held {
			t.Errorf("the job on %s of the folder %q: held %v, not %v", c.disk, c.key, got, c.held)
		}
	}
}

// A folder's job that carries out a rename of the view of its own, done, from its old name to its new one, carries no
// later rename of the view back: the view's rename back of that folder holds it, as it did before (flaw 38's case,
// TestAFolderRenameBackThroughTheViewRefusedByADiskAUserTookItsNameOnIsTakenIn in internal/jobs).
func TestAFolderJobCarryingOutARenameOfTheViewOfItsOwnCarriesNothingBack(t *testing.T) {
	journal, held, _ := carriedBench(t)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5"}, OpDone, nil)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/E", Path2: "Shows/D", Folder: true, FileKey: "5"}, OpDone, nil)
	if !held("u1", "5", "Shows/D", "Shows/E", true) {
		t.Error("the view's rename back does not hold the job that carries out its first rename")
	}
}

// A folder's job carries back no file's rename of the view, even one journaled with the inode of the folder it takes, as
// a recycled inode would be, nor a folder's rename of the view still under way: each holds it as ever.
func TestAFolderJobCarriesBackNoFilesRenameNorOneUnderWay(t *testing.T) {
	journal, held, _ := carriedBench(t)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", FileKey: "5"}, OpDone, nil)
	if !held("u1", "5", "Shows/E", "Shows/D", true) {
		t.Error("a file's rename of the view does not hold the job")
	}
	journal, held, _ = carriedBench(t)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5"}, OpPlanned, nil)
	if !held("u1", "5", "Shows/E", "Shows/D", true) {
		t.Error("a folder's rename of the view under way does not hold the job")
	}
}
