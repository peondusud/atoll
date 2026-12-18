package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/view/writer"
)

// renameBackOnEmptyT1 makes a pool where t1 holds Shows/D empty and each other disk Shows/D/e1.mkv, runs before if
// given, with the view, renames Shows/D to Shows/E through the view on every disk, then back, made on t1 and on the
// disks not named, each named failing it with EIO, and lets the view's reprise end it.
func renameBackOnEmptyT1(t *testing.T, ids []string, before func(b *bench, w *writer.Writer), missing ...string) *bench {
	t.Helper()
	b := newBench(t, ids...)
	b.mkdir("t1", "Shows/D")
	for _, id := range ids[1:] {
		b.write(id, "Shows/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if before != nil {
		before(b, w)
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	for _, id := range missing {
		b.fail[b.dirs[id]] = func(call, name string) error {
			if call == "rename" && name == "D" {
				return syscall.EIO
			}
			return nil
		}
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	for _, id := range missing {
		b.fail[b.dirs[id]] = nil
		if !b.exists(id, "media/Shows/E/e1.mkv") {
			t.Fatalf("the rename back is made on %s", id)
		}
	}
	if !b.exists("t1", "media/Shows/D") {
		t.Fatal("the rename back is not made on t1")
	}
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	return b
}

// A rename back through the view made on t1 alone, where the folder is empty, with t2 read-only: the rename back
// waits while t2, whose entry records at the rename back's new name the folder it holds at its old name, has not
// followed, though the catalog presents there what the view does. Taken in, the next pass would read t2's folder as a
// user's rename, and take t1's folder from the name the view gave it back (specs.md §15.12, §21.2;
// conformance/models/README.md, observation 5). The first rename, undone on t1 as it holds nothing below its old name,
// waits too, while t2's entry at its old name records the folder the journal keyed for t2, t2's move not decided
// (keyedDecided, observation 2's remedy, a part its build needed, 2026-12-05: before, it was taken in as it is, the
// rename back holding that move). The same past an operation of the view of another kind before them, and with three
// disks, t3 read-only past t2 that followed. With t2 away, both wait, as a disk not looked at holds every folder's
// rename it holds.
func TestARenameBackWaitsForADiskThatMissedIt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ids   []string
		away  func(b *bench) map[string]bool
		other bool
	}{
		{"t2 read-only", []string{"t1", "t2"}, func(b *bench) map[string]bool { return b.ro }, false},
		{"t2 away", []string{"t1", "t2"}, func(b *bench) map[string]bool { return b.gone }, false},
		{"past another operation", []string{"t1", "t2"}, func(b *bench) map[string]bool { return b.ro }, true},
		{"t3 read-only, past t2 that followed", []string{"t1", "t2", "t3"}, func(b *bench) map[string]bool { return b.ro }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			missed := tc.ids[len(tc.ids)-1]
			var before func(b *bench, w *writer.Writer)
			if tc.other {
				before = func(b *bench, _ *writer.Writer) {
					b.write("t1", "Films/x.mkv", "x")
					b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, state, at_ns) VALUES ('create', 't1', CAST('Films/x.mkv' AS BLOB), 0, 'done', ?)", b.now)
				}
			}
			b := renameBackOnEmptyT1(t, tc.ids, before, missed)
			away := tc.away(b)
			away[b.dirs[missed]] = true
			b.passes(3)
			if open := b.openViewOps(); len(open) != 2 || open[len(open)-1].Path != "Shows/E" {
				t.Errorf("open: %+v", open)
			}
			if !b.exists("t1", "media/Shows/D") || b.exists("t1", "media/Shows/E") {
				t.Error("t1's folder left the name the view gave it back")
			}
			if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'rename' AND file_id IS NULL"); got != 0 {
				t.Errorf("%d folder jobs queued: the rename back is made on the spot, never queued", got)
			}
			delete(away, b.dirs[missed])
			b.passes(6)
			for _, id := range tc.ids[1:] {
				if !b.exists(id, "media/Shows/D/e1.mkv") || b.exists(id, "media/Shows/E") {
					t.Errorf("%s does not hold the file at Shows/D alone", id)
				}
			}
			if !b.exists("t1", "media/Shows/D") || b.exists("t1", "media/Shows/E") {
				t.Error("t1's folder is not at Shows/D alone")
			}
			if got := b.count("SELECT count(*) FROM files WHERE lpath = CAST('Shows/D/e1.mkv' AS BLOB)"); got != 1 {
				t.Error("the catalog holds the file at another name than Shows/D")
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("the renames are not taken in: %+v", open)
			}
		})
	}
}

// A rename back through the view that a user undid on the disk it was made on, its folder there replaced by another,
// is taken in as it is, though another disk missed it: nothing of it stands to take there (specs.md §21.2;
// conformance/models/README.md, flaws 20 and 21).
func TestARenameBackUndoneWhereItWasMadeIsTakenIn(t *testing.T) {
	b := renameBackOnEmptyT1(t, []string{"t1", "t2"}, nil, "t2")
	b.mkdir("t1", "Shows/new")
	if err := os.Remove(filepath.Join(b.dirs["t1"], "media", "Shows", "D")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(b.dirs["t1"], "media", "Shows", "new"), filepath.Join(b.dirs["t1"], "media", "Shows", "D")); err != nil {
		t.Fatal(err)
	}
	b.ro[b.dirs["t2"]] = true
	b.pass()
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("open: %+v", open)
	}
}

// The same, past a rename through the view of another folder, journaled before the pair, that t2 missed and, read-only,
// cannot follow: it waits, and the pair, the first rename held by the files the catalog holds below its old name alone,
// is taken in with its rename back all the same (back-pair reads past it; conformance/models/README.md, flaws 38 and
// 42, the maintainer's remedy, 2026-12-04).
func TestARenameBackUndoneWhereItWasMadeIsTakenInPastAnotherRenameThatWaits(t *testing.T) {
	b := renameBackOnEmptyT1(t, []string{"t1", "t2"}, func(b *bench, w *writer.Writer) {
		for _, id := range []string{"t1", "t2"} {
			b.write(id, "Music/A/s.flac", "a song")
		}
		b.scan(true)
		b.fail[b.dirs["t2"]] = func(call, name string) error {
			if call == "rename" && name == "B" {
				return syscall.EIO
			}
			return nil
		}
		if err := w.Rename(t.Context(), "Music/A", "Music/B", false, viewer); err != nil {
			t.Fatal(err)
		}
		b.fail[b.dirs["t2"]] = nil
		if !b.exists("t1", "media/Music/B/s.flac") || !b.exists("t2", "media/Music/A/s.flac") {
			t.Fatal("the rename of Music/A is not made on t1 alone")
		}
	}, "t2")
	b.mkdir("t1", "Shows/new")
	if err := os.Remove(filepath.Join(b.dirs["t1"], "media", "Shows", "D")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(b.dirs["t1"], "media", "Shows", "new"), filepath.Join(b.dirs["t1"], "media", "Shows", "D")); err != nil {
		t.Fatal(err)
	}
	b.ro[b.dirs["t2"]] = true
	b.pass()
	if open := b.openViewOps(); len(open) != 1 || open[0].Path != "Music/A" {
		t.Errorf("open: %+v", open)
	}
}

// A disk failed holds back no folder's rename through the view, whatever its entries hold: it is never read again
// (specs.md §21.2). Both renames, the first undone on the disks and the rename back missed by that disk alone, are taken
// in.
func TestAFailedDiskHoldsBackNoRenameThroughTheView(t *testing.T) {
	b := renameBackOnEmptyT1(t, []string{"t1", "t2"}, nil, "t2")
	b.config.Disks[1].State = config.DiskFailed
	b.pass()
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("open: %+v", open)
	}
}

// A folder's rename through the view a disk away holds back waits, and a later one, of another folder, that a disk
// read-only missed, waits as well (specs.md §21.2; conformance/models/README.md, observation 5).
func TestARenameBackWaitsPastAnotherRenameThatWaits(t *testing.T) {
	b := renameBackOnEmptyT1(t, []string{"t1", "t2", "t3"}, func(b *bench, w *writer.Writer) {
		for _, id := range []string{"t1", "t3"} {
			b.write(id, "Music/A/s.flac", "a song")
		}
		b.scan(true)
		if err := w.Rename(t.Context(), "Music/A", "Music/B", false, viewer); err != nil {
			t.Fatal(err)
		}
	}, "t2")
	b.gone[b.dirs["t3"]] = true
	b.ro[b.dirs["t2"]] = true
	b.passes(2)
	open := b.openViewOps()
	if len(open) == 0 || open[0].Path != "Music/A" || open[len(open)-1].Path != "Shows/E" {
		t.Errorf("open: %+v", open)
	}
}

// A folder removed through the view goes from a disk where it was not empty yet once the pass empties it there: the
// file deleted through the view before it, which held the folder there, goes to that disk's trash, and the folder after
// it, past an operation of the view still under way elsewhere (specs.md §21.2).
func TestAFolderRemovedThroughTheViewGoesOnceADeletionEmptiesIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Sub/x.mkv", "x")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, state, at_ns) VALUES ('create', 't1', CAST('Other/p.mkv' AS BLOB), 0, 'planned', ?)", b.now)
	w := b.viewOf()
	if err := w.Unlink(t.Context(), "Sub/x.mkv", viewer); err != nil {
		t.Fatal(err)
	}
	if err := w.Rmdir(t.Context(), "Sub", viewer); err != nil {
		t.Fatal(err)
	}
	held := 0
	for _, id := range []string{"t1", "t2"} {
		if b.exists(id, "media/Sub/x.mkv") {
			held++
		}
	}
	if held != 1 {
		t.Fatalf("%d disks hold the file deleted", held)
	}
	b.passes(3)
	for _, id := range []string{"t1", "t2"} {
		if b.exists(id, "media/Sub") {
			t.Errorf("%s still holds the folder removed", id)
		}
	}
	if open := b.openViewOps(); len(open) != 1 || open[0].Path != "Other/p.mkv" {
		t.Errorf("open: %+v", open)
	}
}

// A file renamed through the view on a disk this pass did not look at is not undone: its rename waits, not taken in,
// until a pass looks at that disk (specs.md §21.2; conformance/models/README.md, flaws 20 and 21).
func TestAFileRenameThroughTheViewWaitsForItsDisk(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Films/a.mkv", "x")
	b.write("t2", "Films/k.mkv", "k")
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.gone[b.dirs["t1"]] = true
	b.passes(2)
	if open := b.openViewOps(); len(open) != 1 {
		t.Errorf("open with t1 away: %+v", open)
	}
	b.gone[b.dirs["t1"]] = false
	b.passes(3)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("open: %+v", open)
	}
	if got := b.count("SELECT count(*) FROM files WHERE lpath = CAST('Films/b.mkv' AS BLOB)"); got != 1 {
		t.Error("the catalog does not hold the file at its new name")
	}
}

// A file renamed through the view, then replaced directly at its new name by another, saved atomically, is undone: a
// pass that looks at that disk, even one that spares it, takes the rename in as it is, past an operation of the view
// still under way elsewhere, the catalog then presenting what the disk holds (specs.md §15.13, §21.2;
// conformance/models/README.md, flaws 20 and 21).
func TestAFileRenameThroughTheViewReplacedDirectlyIsTakenIn(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Films/a.mkv", "x")
	b.write("t2", "Films/k.mkv", "k")
	b.scan(true)
	b.now += 60_000_000_000
	b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, state, at_ns) VALUES ('create', 't1', CAST('Other/p.mkv' AS BLOB), 0, 'planned', ?)", b.now)
	if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.write("t1", "Films/b.tmp", "a longer film")
	if err := os.Rename(filepath.Join(b.dirs["t1"], "media", "Films", "b.tmp"), filepath.Join(b.dirs["t1"], "media", "Films", "b.mkv")); err != nil {
		t.Fatal(err)
	}
	b.passOn("t2")
	if open := b.openViewOps(); len(open) != 1 || open[0].Path != "Other/p.mkv" {
		t.Errorf("open: %+v", open)
	}
}

// A rename back through the view made on t1 alone once the first rename was taken in: t1's walk finds it, the pass
// decides it there, once its debounce is over, and gives t2 its folder's job, which waits while t2 is read-only; the
// passes after it give t2 no other, the files below the old name all gone to the new; a file a user then puts below the
// old name on t2 follows to the new (specs.md §15.12, §21.2).
func TestARenameBackFoundByAWalkGivesItsJobOnce(t *testing.T) {
	b := viewFolderPool(t)
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(4)
	if open := b.openViewOps(); len(open) != 0 {
		t.Fatalf("the first rename is not taken in: %+v", open)
	}
	b.renameBackOnlyOnT1(b.viewOf(), false)
	b.ro[b.dirs["t2"]] = true
	jobs := "SELECT coalesce(group_concat(dst_disk || ' ' || payload, ', '), '') FROM jobs WHERE kind = 'rename' AND file_id IS NULL"
	want := `t2 {"from_b64":"U2hvd3MvRQ==","to_b64":"U2hvd3MvRA=="}`
	b.passes(1)
	for range 3 {
		b.pass()
		b.now += 31_000_000_000
		if got := b.text(jobs); got != want {
			t.Errorf("the folder jobs: %s", got)
		}
	}
	// A file a user puts below the old name on t2 meanwhile is of the folder the view presents at the new name.
	b.write("t2", "Shows/E/e2.mkv", "the next episode")
	b.passes(3)
	if got := b.text("SELECT CAST(lpath AS TEXT) FROM files WHERE CAST(lpath AS TEXT) LIKE '%e2.mkv'"); got != "Shows/D/e2.mkv" {
		t.Errorf("the file put below the old name is at %s", got)
	}
	delete(b.ro, b.dirs["t2"])
	b.passes(6)
	b.renamedBackEverywhere("e1")
	if !b.exists("t2", "media/Shows/D/e2.mkv") {
		t.Error("t2 does not hold the file put below the old name at the new")
	}
}

// backSpec is a folder renamed through the view and back: its first name, its second, the disk where it is empty, and
// the disks that miss the rename back, failing it with EIO.
type backSpec struct {
	from, to, empty string
	missing         []string
}

// renamedBackFolders makes a pool of t1 and t2 where each folder of specs is empty on its disk and holds a file on the
// other, renames each through the view to its second name, then each back, as specs says, and lets the view's reprise
// end them.
func renamedBackFolders(t *testing.T, specs []backSpec) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	for _, s := range specs {
		for _, id := range []string{"t1", "t2"} {
			if id == s.empty {
				b.mkdir(id, s.from)
			} else {
				b.write(id, s.from+"/f.mkv", "a file")
			}
		}
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	for _, s := range specs {
		if err := w.Rename(t.Context(), s.from, s.to, false, viewer); err != nil {
			t.Fatal(err)
		}
	}
	refused := map[string][]string{}
	for _, s := range specs {
		for _, id := range s.missing {
			refused[id] = append(refused[id], filepath.Base(s.from))
		}
	}
	for id, names := range refused {
		b.fail[b.dirs[id]] = func(call, name string) error {
			if call == "rename" && slices.Contains(names, name) {
				return syscall.EIO
			}
			return nil
		}
	}
	for _, s := range specs {
		if err := w.Rename(t.Context(), s.to, s.from, false, viewer); err != nil {
			t.Fatal(err)
		}
	}
	for id := range refused {
		b.fail[b.dirs[id]] = nil
	}
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	return b
}

// A pass makes, on each disk, every folder's rename back through the view that disk missed, past one made on that very
// disk, one that disk followed, and one where that disk holds a folder at both names, a user's at the old (specs.md
// §15.12, §21.2; conformance/models/README.md, flaw 23).
func TestAPassMakesEveryRenameBackADiskMissed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		specs []backSpec
		// users is a folder a user makes on t2 then.
		users string
	}{
		{"two missed by t2", []backSpec{{"Shows/D", "Shows/E", "t1", []string{"t2"}}, {"Music/A", "Music/B", "t1", []string{"t2"}}}, ""},
		{"past one t2 followed", []backSpec{{"Shows/D", "Shows/E", "t1", nil}, {"Music/A", "Music/B", "t1", []string{"t2"}}}, ""},
		{"past one made on t1", []backSpec{{"Shows/D", "Shows/E", "t1", []string{"t2"}}, {"Music/A", "Music/B", "t2", []string{"t1"}}}, ""},
		{"past one t2 holds at both names", []backSpec{{"Shows/D", "Shows/E", "t1", nil}, {"Music/A", "Music/B", "t1", []string{"t2"}}}, "Shows/E"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := renamedBackFolders(t, tc.specs)
			if tc.users != "" {
				b.mkdir("t2", tc.users)
			}
			b.pass()
			for _, s := range tc.specs {
				for _, id := range []string{"t1", "t2"} {
					// t2 keeps at the new name the folder a user made there.
					users := id == "t2" && s.to == tc.users
					if !b.exists(id, "media/"+s.from) || b.exists(id, "media/"+s.to) && !users {
						t.Errorf("%s does not hold %s alone", id, s.from)
					}
				}
			}
		})
	}
}

// A pass makes a folder's rename back through the view on a disk that missed it only where that disk holds, at the old
// name, the folder its entry records at either name: never a folder a user renamed to that name there, nor a symbolic
// link a user made there (specs.md §15.12, §21.2; conformance/models/README.md, flaw 23).
func TestARenameBackLeavesWhatTheDiskNeverHeld(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(b *bench)
	}{
		{"a folder renamed to the old name", func(b *bench) { b.rename("t2", "Other", "Shows/E") }},
		{"a symbolic link at the old name", func(b *bench) {
			if err := os.Symlink("../Other", filepath.Join(b.dirs["t2"], "media", "Shows", "E")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
			b.write("t1", "Shows/D/e1.mkv", "the episode")
			b.write("t2", "Other/k.mkv", "k")
			b.mkdir("t2", "Shows")
			b.scan(true)
			b.now += 60_000_000_000
			w := b.viewOf()
			if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
				t.Fatal(err)
			}
			if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
				t.Fatal(err)
			}
			tc.make(b)
			b.pass()
			if !b.exists("t2", "media/Shows/E") || b.exists("t2", "media/Shows/D") {
				t.Error("the rename back took what t2 holds at the old name")
			}
		})
	}
}

// A folder's rename through the view that a user undid directly is taken in as it is, at the first pass that looks,
// and moves nothing: once no disk that holds the folder holds it at the new name, the disk the journal names by the
// inode it names; or once a disk that held the folder holds a folder at the old name again that no job of its own
// moves and that the catalog records there, on the disk the journal names another folder than the one of its inode,
// elsewhere one the catalog holds nothing of that disk below. Undone on one disk alone, or with a file a user made at
// the old name, it waits for what the passes decide. A folder made again at the old name on the disk the journal
// names waits for the move of the folder the view renamed, which the walk found there, to be decided, and the passes
// after take the rename in; a folder made there on a disk that held none of the folder undid nothing, and the rename
// is taken in once the passes decide that move (specs.md §21.2; conformance/models/README.md, flaws 20 and 21; the
// maintainer's remedy of 2026-12-04, "Journal the holders").
func TestAFolderRenameThroughTheViewUndoneDirectly(t *testing.T) {
	for _, tc := range []struct {
		name string
		// only says that t1 alone holds the folder; spare, that the pass walks t1 alone.
		only, spare bool
		undo        func(b *bench)
		open        int
		// kept is what t2 still holds after the pass, if anything; settles, that three more passes take the rename in,
		// t2 still holding it.
		kept    string
		settles bool
	}{
		{"undone on t1 alone", false, false, func(b *bench) { b.rename("t1", "Shows/E", "Shows/D") }, 1, "", false},
		{"undone on t2 alone", false, false, func(b *bench) { b.rename("t2", "Shows/E", "Shows/D") }, 1, "", false},
		{"undone on both, a file at the new name on t2", false, false, func(b *bench) {
			b.rename("t1", "Shows/E", "Shows/D")
			b.rename("t2", "Shows/E", "Shows/D")
			b.write("t2", "Shows/E", "a file")
		}, 0, "Shows/D/e1.mkv", false},
		{"undone on both, another folder at the new name on t1", false, false, func(b *bench) {
			b.rename("t1", "Shows/E", "Shows/D")
			b.rename("t2", "Shows/E", "Shows/D")
			b.mkdir("t1", "Shows/E")
		}, 0, "Shows/D/e1.mkv", false},
		{"a file a user made at the old name on t2", false, false, func(b *bench) { b.write("t2", "Shows/D", "a file") }, 1, "", false},
		{"a file a user made at the old name on t2, which held none of it", true, false, func(b *bench) {
			b.write("t2", "Shows/D", "a file")
		}, 1, "Shows/D", false},
		{"a folder a user made at the old name on t2, which held none of it, spared", true, true, func(b *bench) {
			b.mkdir("t2", "Shows/D")
		}, 1, "Shows/D", true},
		{"another folder a user made at the old name on t1", false, false, func(b *bench) {
			b.mkdir("t1", "Shows/D")
		}, 1, "Shows/E/e1.mkv", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
			b.write("t1", "Shows/D/e1.mkv", "the episode")
			if tc.only {
				b.write("t2", "Other/k.mkv", "k")
				b.mkdir("t2", "Shows")
			} else {
				b.write("t2", "Shows/D/e1.mkv", "the episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
				t.Fatal(err)
			}
			tc.undo(b)
			if tc.spare {
				b.passOn("t1")
			} else {
				b.pass()
			}
			if open := b.openViewOps(); len(open) != tc.open {
				t.Errorf("open: %+v", open)
			}
			if tc.kept != "" && !b.exists("t2", "media/"+tc.kept) {
				t.Errorf("t2 no longer holds %s", tc.kept)
			}
			if !tc.settles {
				return
			}
			b.passes(3)
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("open after more passes: %+v", open)
			}
			if !b.exists("t2", "media/"+tc.kept) {
				t.Errorf("t2 no longer holds %s after more passes", tc.kept)
			}
		})
	}
}

// A rename back through the view of empty folders, made on t1 alone, waits while t3, read-only, has not followed, past
// t2, which missed it too but holds a folder a user made at its new name: t2 has nothing of it to follow, and t3 still
// has (specs.md §21.2; conformance/models/README.md, observation 5).
func TestARenameBackOfEmptyFoldersWaitsPastADiskHoldingBothNames(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.mkdir(id, "Shows/D")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"t2", "t3"} {
		b.fail[b.dirs[id]] = func(call, name string) error {
			if call == "rename" && name == "D" {
				return syscall.EIO
			}
			return nil
		}
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"t2", "t3"} {
		b.fail[b.dirs[id]] = nil
		if !b.exists(id, "media/Shows/E") || b.exists(id, "media/Shows/D") {
			t.Fatalf("the rename back is made on %s", id)
		}
	}
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.mkdir("t2", "Shows/D")
	b.ro[b.dirs["t3"]] = true
	b.passes(3)
	if open := b.openViewOps(); len(open) == 0 || open[len(open)-1].Path != "Shows/E" {
		t.Errorf("open: %+v", open)
	}
}

// An operation of the view on a disk lost during a pass, which spared it, waits: the take-in has no look at that disk
// to compare what the view presents with (specs.md §15.13, §21.2). t1 goes while the pass walks t2.
func TestAViewOperationOnADiskLostDuringThePassWaits(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Films/x.mkv", "x")
	b.write("t2", "Other/k.mkv", "k")
	b.scan(true)
	b.now += 60_000_000_000
	b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, state, at_ns) VALUES ('create', 't1', CAST('Films/x.mkv' AS BLOB), 0, 'done', ?)", b.now)
	b.walkFail[b.dirs["t2"]] = func(string, string) error {
		b.gone[b.dirs["t1"]] = true
		return nil
	}
	b.passOn("t2")
	if !b.gone[b.dirs["t1"]] {
		t.Fatal("the pass did not walk t2")
	}
	if open := b.openViewOps(); len(open) != 1 || open[0].Path != "Films/x.mkv" {
		t.Errorf("open: %+v", open)
	}
	delete(b.walkFail, b.dirs["t2"])
	delete(b.gone, b.dirs["t1"])
	b.passes(1)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("open once t1 is back: %+v", open)
	}
}
