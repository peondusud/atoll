package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
)

func (b *testDB) viewOp(kind, path, path2 string, folder bool, state string) *ViewOp {
	b.t.Helper()
	at := int64(b.count("SELECT count(*) FROM view_ops") + 10)
	v := &ViewOp{Kind: kind, Disk: "u1", Path: path, Path2: path2, Folder: folder, FileKey: "5", AtNS: at}
	if err := BeginViewOp(b.t.Context(), b.db, v); err != nil {
		b.t.Fatal(err)
	}
	if v.State == OpPlanned && state != OpPlanned {
		if err := FinishViewOp(b.t.Context(), b.db, v, state, false, at); err != nil {
			b.t.Fatal(err)
		}
	}
	return v
}

type viewStep struct {
	kind, path, path2 string
	folder            bool
	state             string
}

func TestWhatHoldsARenameOfThePasses(t *testing.T) {
	folders := func(from, to string) viewStep { return viewStep{ViewRename, from, to, true, OpDone} }
	made := func(at string) viewStep { return viewStep{ViewCreate, at, "", false, OpDone} }
	chain, past := ViewHold{Chain: true}, ViewHold{Past: true}
	for _, c := range []struct {
		what  string
		steps []viewStep
		hold  ViewHold
		want  bool
	}{
		{"nothing", nil, chain, false},
		{"its own chain", []viewStep{made("O/x"), folders("D", "M"), folders("M", "E")}, chain, false},
		{"its chain, something made at its start since", []viewStep{folders("D", "M"), folders("M", "E"), made("D")}, chain, false},
		{"its chain twice, something made at its start between", []viewStep{folders("D", "E"), made("D"), {ViewUnlink, "D", "", false, OpDone}, folders("E", "D"), folders("D", "E")}, chain, false},
		{"its chain, something made at its end since", []viewStep{folders("D", "M"), folders("M", "E"), made("E")}, chain, true},
		{"a file's rename between its names, something made at the old one since", []viewStep{{ViewRename, "D", "E", false, OpDone}, made("D")}, chain, true},
		{"a rename between its names under way", []viewStep{{ViewRename, "D", "E", true, OpPlanned}}, chain, true},
		{"a hard link between its names", []viewStep{{ViewLink, "D", "E", false, OpDone}}, chain, true},
		{"a chain broken at its middle name", []viewStep{folders("D", "M"), {ViewUnlink, "M", "", false, OpDone}, folders("M", "E")}, chain, true},
		{"another folder's rename to its new name", []viewStep{folders("Q", "E")}, chain, true},
		{"another folder's rename after something at its old name", []viewStep{made("D"), folders("Q", "R")}, chain, true},
		{"the chain that led there", []viewStep{made("O"), folders("A", "M"), folders("M", "D")}, past, false},
		{"a file renamed there", []viewStep{{ViewRename, "A", "D", false, OpDone}}, past, true},
		{"a folder's rename there under way", []viewStep{{ViewRename, "A", "D", true, OpPlanned}}, past, true},
		{"a chain that leads elsewhere", []viewStep{folders("D", "B")}, past, true},
	} {
		b := newPropagationDB(t)
		for _, s := range c.steps {
			b.viewOp(s.kind, s.path, s.path2, s.folder, s.state)
		}
		got, err := ViewHoldsRename(t.Context(), b.sql(), "u2", "D", "E", "8", &c.hold)
		if err != nil || got != c.want {
			t.Errorf("%s: held %v, %v; want %v", c.what, got, err, c.want)
		}
	}
}

func TestAJobCarriesARenameBackOnlyWhenAsked(t *testing.T) {
	for _, c := range []struct {
		what  string
		steps []viewStep
		key   string
		back  bool
		want  bool
	}{
		{"asked", nil, "8", true, false},
		{"not asked", nil, "8", false, true},
		{"of no known folder", nil, "", true, true},
		{"after others", []viewStep{{ViewRename, "P", "Q", true, OpDone}, {ViewRename, "F", "G", false, OpDone}, {ViewRename, "R", "S", true, OpDone}}, "8", true, false},
		{"over a file's rename", []viewStep{{ViewRename, "D", "E", false, OpDone}}, "8", true, true},
	} {
		b := newPropagationDB(t)
		for _, s := range c.steps {
			b.viewOp(s.kind, s.path, s.path2, s.folder, s.state)
		}
		v := &ViewOp{Kind: ViewRename, Disk: "u1", Path: "D", Path2: "E", Folder: true, FileKey: "5", Holders: []string{"u1", "u2"}, AtNS: 50}
		if err := BeginViewOp(t.Context(), b.sql(), v); err != nil {
			t.Fatal(err)
		}
		for disk, key := range map[string]string{"u1": "5", "u2": "8"} {
			if err := KeyViewHolder(t.Context(), b.sql(), v.ID, disk, key); err != nil {
				t.Fatal(err)
			}
		}
		if err := FinishViewOp(t.Context(), b.sql(), v, OpDone, false, 51); err != nil {
			t.Fatal(err)
		}
		got, err := ViewHoldsRename(t.Context(), b.sql(), "u2", "E", "D", c.key, &ViewHold{Back: c.back, BackAt: map[string]string{"u1": "5", "u2": "8"}})
		if err != nil || got != c.want {
			t.Errorf("%s: held %v, %v; want %v", c.what, got, err, c.want)
		}
	}
}

func TestAJobCarriesBackOnlyARenameThatKeyedItsFolder(t *testing.T) {
	type move struct{ from, to, u1, u2, state string }
	for _, c := range []struct {
		what  string
		moves []move
		want  bool
	}{
		{"under way", []move{{"U/x", "U/y", "5", "8", OpPlanned}}, true},
		{"done", []move{{"U/x", "U/y", "5", "8", OpDone}}, false},
		{"of another folder", []move{{"U/x", "U/y", "5", "7", OpDone}}, true},
		{
			"after one of another folder to the same names",
			[]move{{"S/x", "R/x", "5", "7", OpDone}, {"R/x", "R/y", "5", "8", OpDone}, {"R", "S", "1", "2", OpDone}, {"S", "U", "1", "2", OpDone}},
			false,
		},
	} {
		b := newPropagationDB(t)
		for i, m := range c.moves {
			v := &ViewOp{Kind: ViewRename, Disk: "u1", Path: m.from, Path2: m.to, Folder: true, FileKey: m.u1, Holders: []string{"u1", "u2"}, AtNS: int64(10 + i)}
			if err := BeginViewOp(t.Context(), b.sql(), v); err != nil {
				t.Fatal(err)
			}
			for disk, key := range map[string]string{"u1": m.u1, "u2": m.u2} {
				if err := KeyViewHolder(t.Context(), b.sql(), v.ID, disk, key); err != nil {
					t.Fatal(err)
				}
			}
			if m.state == OpPlanned {
				continue
			}
			if err := FinishViewOp(t.Context(), b.sql(), v, m.state, false, v.AtNS); err != nil {
				t.Fatal(err)
			}
		}
		got, err := ViewHoldsRename(t.Context(), b.sql(), "u2", "U/y", "U/x", "8", &ViewHold{Back: true, BackAt: map[string]string{"u1": "5", "u2": "8"}})
		if err != nil || got != c.want {
			t.Errorf("%s: held %v, %v; want %v", c.what, got, err, c.want)
		}
	}
}

func TestTheFileAnOperationPresentedIsAReplacementsAlone(t *testing.T) {
	for _, c := range []struct {
		kind      string
		presented sql.NullInt64
		want      string
	}{
		{ViewReplace, sql.NullInt64{Int64: 7, Valid: true}, "7"},
		{ViewReplace, sql.NullInt64{Int64: 0, Valid: true}, "0"},
		{ViewReplace, sql.NullInt64{}, "none"},
		{ViewRename, sql.NullInt64{Int64: 7, Valid: true}, "none"},
	} {
		b := newPropagationDB(t)
		v := &ViewOp{Kind: c.kind, Disk: "u1", Path: "a", Path2: "b", FileKey: "5", Presented: c.presented, AtNS: 10}
		if c.kind == ViewReplace {
			b.op(80, OpTrash, "b", "80/b")
			v.OpID = 80
		}
		if err := BeginViewOp(t.Context(), b.sql(), v); err != nil {
			t.Fatal(err)
		}
		if got := b.text("SELECT COALESCE(CAST(presented_id AS TEXT), 'none') FROM view_ops"); got != c.want {
			t.Errorf("%s of %v: %s, want %s", c.kind, c.presented, got, c.want)
		}
	}
}

func TestWhereAPartsFileIsNow(t *testing.T) {
	folder := func(from, to string) viewStep { return viewStep{ViewRename, from, to, true, OpDone} }
	file := func(from, to string) viewStep { return viewStep{ViewRename, from, to, false, OpDone} }
	for _, c := range []struct {
		what  string
		steps []viewStep
		want  string
	}{
		{"nothing since", nil, "F/a.!qB"},
		{"renamed, then its folder", []viewStep{file("F/a.!qB", "F/a"), folder("F", "G")}, "G/a"},
		{"another renamed", []viewStep{file("F/b", "F/c")}, "F/a.!qB"},
		{"another put at its name, then renamed", []viewStep{file("F/b", "F/a.!qB"), file("F/a.!qB", "F/a")}, ""},
		{"removed, then its name made again", []viewStep{{ViewUnlink, "F/a.!qB", "", false, OpDone}, {ViewCreate, "F/a.!qB", "", false, OpDone}}, ""},
	} {
		b := newPropagationDB(t)
		part := b.viewOp(ViewCreate, "F/a.!qB", "", false, OpDone)
		for _, s := range c.steps {
			b.viewOp(s.kind, s.path, s.path2, s.folder, s.state)
		}
		if got, err := PartPathNow(t.Context(), b.sql(), part); err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.what, got, err, c.want)
		}
	}
}

func TestTheChainOfAFoldersRename(t *testing.T) {
	first := ViewOp{ID: 5, Kind: ViewRename, State: OpDone, Path: "D", Path2: "E", Folder: true}
	for _, c := range []struct {
		what  string
		later []ViewOp
		end   string
		whole bool
	}{
		{"alone", nil, "E", true},
		{"carried on", []ViewOp{{Kind: ViewRename, State: OpDone, Path: "E", Path2: "F", Folder: true}}, "F", true},
		{"written in, then carried on", []ViewOp{{Kind: ViewWrite, State: OpDone, Path: "E/x"}, {Kind: ViewRename, State: OpDone, Path: "E", Path2: "F", Folder: true}}, "F", true},
		{"a file's rename from its end", []ViewOp{{Kind: ViewRename, State: OpDone, Path: "E", Path2: "F"}}, "E", false},
		{"a rename under way from its end", []ViewOp{{Kind: ViewRename, State: OpPlanned, Path: "E", Path2: "F", Folder: true}}, "E", false},
		{"a removal of its end", []ViewOp{{Kind: ViewRmdir, State: OpDone, Path: "E", Folder: true}}, "E", false},
	} {
		ops := []ViewOp{{ID: 3, Kind: ViewCreate, State: OpDone, Path: "E"}, first}
		for i, w := range c.later {
			w.ID = int64(6 + i)
			ops = append(ops, w)
		}
		if got := ViewChainOf(ops, &first); got.End != c.end || got.Whole != c.whole {
			t.Errorf("%s: %+v, want %s, whole %v", c.what, got, c.end, c.whole)
		}
	}
}

func TestWhatTheViewPutAtAFoldersOldName(t *testing.T) {
	kinds := []string{ViewCreate, ViewMkdir, ViewSymlink, ViewLink, ViewRename, ViewReplace, ViewUnlink, ViewRmdir, ViewWrite}
	for _, kind := range kinds {
		for _, made := range []bool{false, true} {
			puts := kind == ViewCreate || kind == ViewMkdir || kind == ViewSymlink
			names := kind == ViewLink || kind == ViewRename || kind == ViewReplace
			takes := kind == ViewUnlink || kind == ViewRmdir
			moves := kind == ViewRename || kind == ViewReplace
			for _, c := range []struct {
				path, path2 string
				past, after bool
				rest        string
			}{
				{"D", "", puts || made && (takes || moves), puts || made && !takes && !moves, ""},
				{"D", "X", puts || made && (takes || moves), puts || made && !takes && !moves, map[bool]string{true: "X"}[made && moves]},
				{"X", "D", names, names || made, map[bool]string{true: "X"}[names]},
				{"X", "Y", false, made, ""},
			} {
				past, after, rest := MadePast(kind, c.path, c.path2, "D", made)
				if past != c.past || after != c.after || rest != c.rest {
					t.Errorf("%s of %q to %q, made %v: %v, %v, %q; want %v, %v, %q", kind, c.path, c.path2, made, past, after, rest, c.past, c.after, c.rest)
				}
			}
		}
	}
}

func TestWhereAPartsFileIsAfterAnOperation(t *testing.T) {
	for _, c := range []struct {
		kind, from, to string
		folder         bool
		want           string
	}{
		{ViewRename, "D", "E", true, "E/f"},
		{ViewReplace, "D", "E", true, "E/f"},
		{ViewLink, "D", "E", true, "D/f"},
		{ViewRename, "D", "E", false, "D/f"},
		{ViewRename, "C", "E", true, "D/f"},
		{ViewRename, "D/f", "g", false, "g"},
		{ViewRename, "D/f", "g", true, "D/f"},
		{ViewLink, "D/f", "g", false, "D/f"},
		{ViewRename, "g", "D/f", false, ""},
		{ViewLink, "g", "D/f", false, ""},
		{ViewReplace, "g", "D", true, ""},
		{ViewWrite, "g", "D/f", false, "D/f"},
		{ViewCreate, "D/f", "", false, ""},
		{ViewMkdir, "D/f", "", true, ""},
		{ViewSymlink, "D", "", false, ""},
		{ViewUnlink, "D/f", "", false, ""},
		{ViewRmdir, "D", "", true, ""},
		{ViewWrite, "D/f", "", false, "D/f"},
		{ViewUnlink, "D/g", "", false, "D/f"},
		{ViewCreate, "g", "", false, "D/f"},
	} {
		if got := partPathAfter("D/f", c.kind, c.from, c.to, c.folder); got != c.want {
			t.Errorf("%s of %q to %q, a folder's %v: %q, want %q", c.kind, c.from, c.to, c.folder, got, c.want)
		}
	}
}

func TestAMovePresentsItsSourceWhileItsPartIsMade(t *testing.T) {
	for _, c := range []struct {
		kind, state, op string
		want            bool
	}{{ViewMove, OpPlanned, OpCreate, true}, {ViewMove, OpPlanned, OpTrash, false}, {ViewMove, OpDone, OpCreate, false}, {ViewPart, OpPlanned, OpCreate, false}} {
		if got := (&ViewOp{Kind: c.kind, State: c.state, OpKind: c.op}).AtSource(); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestAHeldWriteWaitsForAMoveOfItsCopy(t *testing.T) {
	b := newPropagationDB(t)
	begin := func(kind, path string) (string, error) {
		v := &ViewOp{Kind: kind, Disk: "u1", Path: path, State: ViewHeld, AtNS: 1}
		err := BeginViewOp(t.Context(), b.sql(), v)
		return v.State, err
	}
	if state, err := begin(ViewWrite, "a"); err != nil || state != ViewHeld {
		t.Errorf("a held write: %s, %v", state, err)
	}
	if state, err := begin(ViewCreate, "n"); err != nil || state != OpPlanned {
		t.Errorf("a create: %s, %v", state, err)
	}
	b.op(80, OpTrash, "a", "80/a")
	if _, err := begin(ViewWrite, "a"); !errors.Is(err, ErrMovePlanned) {
		t.Errorf("a held write of a copy on its way to the trash: %v", err)
	}
	if _, err := begin(ViewWrite, "b"); err != nil {
		t.Errorf("a held write of another: %v", err)
	}
}

func TestTheFolderARemovalLeftOnADisk(t *testing.T) {
	for born, want := range map[int64]string{99: "5", 100: "5", 101: "9"} {
		b := newPropagationDB(t)
		v := &ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "D", Folder: true, Holders: []string{"u1"}, AtNS: 100}
		if err := BeginViewOp(t.Context(), b.sql(), v); err != nil {
			t.Fatal(err)
		}
		if err := KeyViewHolder(t.Context(), b.sql(), v.ID, "u1", "5"); err != nil {
			t.Fatal(err)
		}
		b.folder("u1", "D")
		b.exec("UPDATE entries SET file_key = '9', btime_ns = ?", born)
		if got, err := ViewLeftKey(t.Context(), b.sql(), v.ID+1, "u1", "D"); err != nil || got != want {
			t.Errorf("another folder born at %d: %q, %v, want %q", born, got, err, want)
		}
	}
}

func TestAHolderWithNoFolderKeyHasNone(t *testing.T) {
	b := newPropagationDB(t)
	v := &ViewOp{Kind: ViewRename, Disk: "u1", Path: "D", Path2: "E", Folder: true, Holders: []string{"u1", "u2"}, AtNS: 1}
	if err := BeginViewOp(t.Context(), b.sql(), v); err != nil {
		t.Fatal(err)
	}
	if err := KeyViewHolder(t.Context(), b.sql(), v.ID, "u2", "8"); err != nil {
		t.Fatal(err)
	}
	ops, err := OpenViewOps(t.Context(), b.sql())
	if err != nil || len(ops) != 1 || !slices.Equal(ops[0].Holders, []string{"u1", "u2"}) || !maps.Equal(ops[0].HolderKeys, map[string]string{"u2": "8"}) {
		t.Errorf("%+v, %v", ops, err)
	}
}

func TestTheDisksThatHoldAGroupAreCounted(t *testing.T) {
	b := newPropagationDB(t)
	for i, name := range []string{"S/a", "S/b", "S/T/c", "S/skip", "T/d"} {
		b.file(i+2, name)
		b.copyAt(i+2, "u1", "")
	}
	b.copyAt(2, "u2", "")
	in := func(path string) bool { return path != "S/skip" }
	for deep, want := range map[bool]map[string]int{false: {"u1": 2, "u2": 1}, true: {"u1": 3, "u2": 1}} {
		if got, err := GroupHolders(t.Context(), b.sql(), "S", deep, in); err != nil || !maps.Equal(got, want) {
			t.Errorf("deep %v: %v, %v, want %v", deep, got, err, want)
		}
	}
}

func TestAPartIsGivenToItsJobPastOnesThatLostTheirs(t *testing.T) {
	b := newPropagationDB(t)
	b.copyAt(1, "u1", "")
	if err := QueueReplicate(t.Context(), b.sql(), 10, []Queue{{FileID: 1, Src: "u1", Dst: "u2"}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lost", "none", "a"} {
		_, v, err := BeginViewPart(t.Context(), b.sql(), "u2", name, "u1", 20, nil)
		if err != nil {
			t.Fatal(err)
		}
		b.exec("UPDATE view_ops SET state = 'done' WHERE id = ?", v.ID)
	}
	b.viewOp(ViewUnlink, "lost", "", false, OpDone)
	if n, err := AdoptViewParts(t.Context(), b.sql(), 30); err != nil || n != 1 || b.count("SELECT count(*) FROM jobs WHERE json_extract(payload, '$.part') IS NOT NULL") != 1 {
		t.Errorf("%d given, %v", n, err)
	}
}

func TestTheReadsOfAttributesGoAtEachPathGiven(t *testing.T) {
	b := newPropagationDB(t)
	for _, name := range []string{"a", "a/b", "ab", "c"} {
		b.exec("INSERT INTO xattr_reads(disk_id, lpath, file_key, ctime_ns, read_ns) VALUES ('u1', ?, '7', 1, 1)", []byte(name))
	}
	b.in(func(ctx context.Context, tx *sql.Tx) error { return dropXattrReads(ctx, tx, "", "a") })
	if got := b.list("SELECT lpath FROM xattr_reads ORDER BY lpath"); got != "ab c" {
		t.Errorf("%q", got)
	}
	known, err := XattrReadsAt(t.Context(), b.sql(), "u1", []string{"none", "c"})
	if err != nil || len(known) != 1 || known["c"].FileKey != "7" {
		t.Errorf("%+v, %v", known, err)
	}
	b.viewOp(ViewUnlink, "x", "", false, OpDone)
	b.viewOp(ViewRename, "y", "z", false, OpDone)
	b.in(func(ctx context.Context, tx *sql.Tx) error {
		got, err := viewPathsAfter(ctx, tx, 0)
		if !slices.Equal(got, []string{"x", "y", "z"}) {
			t.Errorf("%q", got)
		}
		return err
	})
}

func TestAFolderWaitsForWhatTouchesEitherOfItsNames(t *testing.T) {
	for _, c := range []struct {
		what string
		prep func(b *testDB)
		want bool
	}{
		{"nothing", func(*testDB) {}, false},
		{"a rename from it", func(b *testDB) { b.viewOp(ViewRename, "Films/x", "O", false, OpDone) }, true},
		{"a rename to it", func(b *testDB) { b.viewOp(ViewRename, "O", "Films/x", false, OpDone) }, true},
		{"a rename beside it", func(b *testDB) { b.viewOp(ViewRename, "O", "P", false, OpDone) }, false},
		{"a job from it", func(b *testDB) { b.queueFolders("u1", "Films/D>O") }, true},
		{"a job to it", func(b *testDB) { b.queueFolders("u1", "O>Films/D") }, true},
		{"a job beside it", func(b *testDB) { b.queueFolders("u1", "O>P") }, false},
	} {
		b := newPropagationDB(t)
		c.prep(b)
		b.in(func(ctx context.Context, tx *sql.Tx) error {
			got, err := folderWaits(ctx, tx, "Films")
			if got != c.want {
				t.Errorf("%s: %v", c.what, got)
			}
			return err
		})
	}
}

func TestTheRowsOfManyNamesAreReadInBatches(t *testing.T) {
	b := newPropagationDB(t)
	var names []string
	b.in(func(ctx context.Context, tx *sql.Tx) error {
		for i := range 2*viewBatch + 1 {
			name := fmt.Sprintf("f%04d", i)
			names = append(names, name)
			if _, err := tx.ExecContext(ctx, "INSERT INTO files(lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, 1, 1, 1, 'deferred', 'ok', 1, 1)", []byte(name)); err != nil {
				return err //nolint:wrapcheck // a test's own
			}
		}
		return nil
	})
	for _, n := range []int{0, 1, viewBatch, viewBatch + 1, len(names)} {
		if got, err := ViewRowsOf(t.Context(), b.sql(), names[:n]); err != nil || len(got) != n {
			t.Errorf("%d names: %d read, %v", n, len(got), err)
		}
	}
	b.exec("UPDATE disks SET role = 'cache' WHERE id = 'u2'")
	disks, err := ViewDisks(t.Context(), b.sql())
	if err != nil || len(disks) != 2 || disks[0].Cache || !disks[1].Cache {
		t.Errorf("%+v, %v", disks, err)
	}
}

func TestAMoveThatRemovesTheCopyAtItsPathDropsItsRow(t *testing.T) {
	for _, state := range []string{OpDone, OpUndone} {
		b := newPropagationDB(t)
		b.file(2, "n")
		b.copyAt(2, "u1", "")
		v := &ViewOp{Disk: "u2", Disk2: "u1", Path: "n", FileKey: "2", AtNS: 10}
		if _, err := BeginViewMove(t.Context(), b.sql(), v); err != nil {
			t.Fatal(err)
		}
		trashed, err := ViewMoveTrash(t.Context(), b.sql(), v, &TrashStart{Disk: "u1", Path: "n", FileKey: "2", Reason: ReasonSurplus, NowNS: 11, ExpiresNS: 99})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ViewMoveRemoveHere(t.Context(), b.sql(), v, trashed, 12); err != nil {
			t.Fatal(err)
		}
		if err := EndViewMove(t.Context(), b.sql(), v, state, OpDone, false, 13); err != nil {
			t.Fatal(err)
		}
		if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 'u1'"); (got == 0) != (state == OpDone) {
			t.Errorf("%s: %d copies left on u1", state, got)
		}
		if got := b.text("SELECT state FROM view_ops WHERE kind = 'move'"); got != OpDone {
			t.Errorf("%s: the move is %s", state, got)
		}
	}
}
