package jobs

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A film renamed through the view, itself or its folder, then another renamed through the view onto its new name, whose
// disk fails once the copy it replaces, on another disk, is in the trash there: the replacement stays planned. Before
// any pass followed the first rename, the row of that copy is at the film's old name still, and the copy at none. Only
// that replacement can say what becomes of the film: its copy says nothing yet, and the copies on the other disks stay
// (specs.md §15.12, §21.2; flaw 45 of conformance/models/README.md, a gap in its rule). The disk back, the replacement
// ends, and the film goes everywhere; taken out of the pool, the replacement is undone, its copy comes back, and the
// film goes to its new name on every disk. Before, the pass read that copy as deleted and sent the others to the trash,
// for a replacement not made: with the name taken since on that disk, no disk held the film any more but in its trash
// (in v0.1.1 too; found by TLC in ViewFailedReplaceOnwardLive).
func TestAFileWhoseReplacementThroughTheViewIsHalfDoneKeepsItsCopies(t *testing.T) {
	const dy = "Other/y.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, form := range []string{"the file renamed", "its folder renamed", "its old name saved since"} {
			for _, then := range []string{"back", "taken out"} {
				t.Run(direct+", "+form+", "+then, func(t *testing.T) {
					b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
					from, to, was, is := "Films/x.mkv", "Shows/x.mkv", "Films/x.mkv", "Shows/x.mkv"
					if form == "its folder renamed" {
						from, to, was, is = "Films", "Shows", "Films/x.mkv", "Shows/x.mkv"
					}
					b.write("t1", dy, "film y")
					for _, id := range b.ids() {
						for i := range 8 {
							b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
						}
						if form != "its folder renamed" {
							b.write(id, "Shows/keep.mkv", "kept")
						}
					}
					b.write("t2", was, "film x")
					b.write("t2", dy, "film y")
					b.write("t3", was, "film x")
					b.scan(true)
					b.passesLater(2)
					if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
						t.Fatal(err)
					}
					w := b.gatedView()
					b.fail[b.dirs["t1"]] = func(call, _ string) error {
						if call == "rename" {
							return syscall.EIO
						}
						return nil
					}
					if err := w.Rename(t.Context(), dy, is, false, viewer); err == nil {
						t.Fatal("the rename the disk fails is made")
					}
					delete(b.fail, b.dirs["t1"])
					open := b.openViewOps()
					if last := open[len(open)-1]; last.State != catalog.OpPlanned || last.TrashDisk() != "t2" || b.readMedia("t2", is) != "absent" {
						t.Fatalf("no replacement is half done: %+v", open)
					}
					b.gone[b.dirs["t1"]] = true
					if form == "its old name saved since" {
						saveThroughView(t, b, "t2", was, "film z")
					}
					for range 3 {
						out := b.passesLater(1)
						if i := slices.IndexFunc(out.Decisions, func(d Decision) bool { return d.Kind == "deleted" }); i >= 0 {
							t.Errorf("a pass decides %+v while the replacement is half done", out.Decisions[i])
						}
					}
					if got := b.readMedia("t3", was); got != "film x" {
						if got := b.readMedia("t3", is); got != "film x" {
							t.Errorf("t3 no longer holds the film: %s", b.filesLine())
						}
					}
					want, lost := "film x", []string{"t1"}
					if then == "back" {
						want, lost = "film y", nil
						b.gone = map[string]bool{}
						if err := b.gatedView().Reprise(t.Context()); err != nil {
							t.Fatal(err)
						}
					} else {
						b.neverReadAgain("failed", "t1")
						b.passesLater(2)
						if _, err := catalog.DropPlannedOn(t.Context(), b.db, "t1", b.now); err != nil {
							t.Fatal(err)
						}
						b.neverReadAgain("retired", "t1")
					}
					restsAsTheDaemon(t, b, lost...)
					held := 0
					for _, id := range b.ids() {
						if id == "t1" && then != "back" {
							continue
						}
						switch got := b.readMedia(id, is); got {
						case want:
							held++
						case "absent":
						default:
							t.Errorf("%s holds %q at %s: %s", id, got, is, b.filesLine())
						}
						if got := b.readMedia(id, was); got != "absent" && got != "film z" {
							t.Errorf("%s holds %q at %s: %s", id, got, was, b.filesLine())
						}
					}
					if held != 2 {
						t.Errorf("%d disks hold %q at %s, want 2: %s", held, want, is, b.filesLine())
					}
					if left := b.openViewOps(); len(left) > 0 {
						t.Errorf("operations of the view never taken in: %+v", left)
					}
				})
			}
		}
	}
}

// A folder renamed through the view, then a film of it deleted through the view, its disk failing right after the copy
// reached the trash, before the journal said so. The pass finds that copy nowhere, says nothing of it, and takes the
// film to its new name from another disk. Once the disk is back, the deletion ends, and stands on every disk, whatever
// deletes.direct says (specs.md §15.12, §21.2). Before, that copy, behind its film by then, read as gone from a name the
// film had left: the film was made again where its user had deleted it.
func TestADeletionThroughTheViewHalfDoneInAFolderRenamedStands(t *testing.T) {
	for _, form := range []string{"propagate", "restore", "propagate, a new film at the old name", "restore, a new film at the old name"} {
		direct, _, again := strings.Cut(form, ", ")
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Films/x.mkv", "film x")
				b.write(id, "Films/keep.mkv", "kept")
			}
			b.scan(true)
			b.passesLater(2)
			if err := b.gatedView().Rename(t.Context(), "Films", "Shows", false, viewer); err != nil {
				t.Fatal(err)
			}
			w, cut := b.gatedView(), ""
			for _, id := range b.ids() {
				dir := b.dirs[id]
				b.fail[dir] = func(call, _ string) error {
					if cut == dir {
						return syscall.EIO
					}
					if !b.exists(id, "media/Shows/x.mkv") {
						cut, b.gone[dir] = dir, true
						return syscall.EIO
					}
					return nil
				}
			}
			if err := w.Unlink(t.Context(), "Shows/x.mkv", viewer); err == nil {
				t.Fatal("the deletion the disk cuts is done")
			}
			clear(b.fail)
			b.gone = map[string]bool{}
			if open := b.openViewOps(); cut == "" || open[len(open)-1].State != catalog.OpPlanned {
				t.Fatalf("no deletion is half done: %+v", open)
			}
			b.passesLater(3)
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"Films/x.mkv": "absent", "Shows/x.mkv": "absent"}
			if again {
				for _, id := range b.ids() {
					if b.dirs[id] == cut {
						b.write(id, "Films/x.mkv", "a new film")
					}
				}
				want["Films/x.mkv"] = "a new film"
			}
			restsAsTheDaemon(t, b)
			for _, id := range b.ids() {
				for name, content := range want {
					if got := b.readMedia(id, name); got != content {
						t.Errorf("%s holds %q at %s, want %q: %s", id, got, name, content, b.filesLine())
					}
				}
			}
			if left := b.openViewOps(); len(left) > 0 {
				t.Errorf("operations of the view never taken in: %+v", left)
			}
		})
	}
}

// A folder is renamed through the view, on both disks or on the one there; then a film of it is deleted through the view,
// or another film renamed onto it, and a new film put at the old name, directly or through the view, before a pass
// decides anything. The new film is a file of its own at the name its user gave it, and the first is gone from every
// disk (specs.md §15.12, §21.2; flaw 145 of conformance/models/README.md, "two files"; in v0.1.1 too). Before, the copy
// the view had sent to the trash read as replaced by the new film, which took the name the folder's rename had given
// the first, nothing left where its user had put it, or the film replaced came back, in conflict with the other.
func TestANewFilmAtTheNameAFolderRenamedAndAFilmDeletedLeftIsItsOwn(t *testing.T) {
	type form struct{ direct, act, by, away string }
	var forms []form
	for _, act := range []string{"deleted", "replaced"} {
		for _, by := range []string{"t1", "both", "the view"} {
			for _, away := range []string{"", "t2"} {
				forms = append(forms, form{"restore", act, by, away})
			}
		}
		forms = append(forms, form{"propagate", act, "t1", ""})
	}
	for _, tc := range forms {
		t.Run(tc.direct+", "+tc.act+", "+tc.by+", "+tc.away, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+tc.direct+"\"\n", "t1", "t2")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Films/x.mkv", "film x")
				b.write(id, "Films/keep.mkv", "kept")
				b.write(id, "Other/y.mkv", "film y")
			}
			b.scan(true)
			b.passesLater(2)
			do := func(err error) {
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.away != "" {
				b.gone[b.dirs[tc.away]] = true
			}
			do(b.gatedView().Rename(t.Context(), "Films", "Shows", false, viewer))
			if tc.away != "" {
				b.passesLater(1)
			}
			b.gone = map[string]bool{}
			want := map[string]string{"Films/x.mkv": "a new film", "Shows/x.mkv": "absent", "Other/y.mkv": "film y"}
			if tc.act == "deleted" {
				do(b.gatedView().Unlink(t.Context(), "Shows/x.mkv", viewer))
			} else {
				do(b.gatedView().Rename(t.Context(), "Other/y.mkv", "Shows/x.mkv", false, viewer))
				want["Shows/x.mkv"], want["Other/y.mkv"] = "film y", "absent"
			}
			if tc.by == "the view" {
				_, err := b.gatedView().Mkdir(t.Context(), "Films", 0o755, viewer)
				do(err)
				saveThroughView(t, b, "t1", "Films/x.mkv", "a new film")
			} else {
				b.write("t1", "Films/x.mkv", "a new film")
				if tc.by == "both" {
					b.write("t2", "Films/x.mkv", "a new film")
				}
			}
			b.passesLater(6)
			for _, id := range b.ids() {
				for name, content := range want {
					if got := b.readMedia(id, name); got != content {
						t.Errorf("%s holds %q at %s, want %q: %s", id, got, name, content, b.filesLine())
					}
				}
			}
			if left := b.openViewOps(); len(left) > 0 {
				t.Errorf("operations of the view never taken in: %+v", left)
			}
		})
	}
}

// A film moved directly onto another's name on a disk that held no copy of that one, where the view then replaces that
// other one: the view sends the film's copy to the trash from a name that was never its file's. A new film put at the
// first one's name since is the next version of that one, a modification, never a deletion, as after a direct
// replacement (specs.md §15.12, §21.2).
func TestAFilmSweptAtAnothersNameHasTheFilmPutAtItsOwnAsItsNextVersion(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		b.write(id, "Films/x.mkv", "film x")
		b.write(id, "Films/v.mkv", "film v")
	}
	b.scan(true)
	b.passesLater(2)
	b.write("t2", "Films/w.mkv", "film w")
	b.scan(true)
	b.rename("t1", "Films/x.mkv", "Films/w.mkv")
	if err := b.gatedView().Rename(t.Context(), "Films/v.mkv", "Films/w.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.write("t1", "Films/x.mkv", "a new film")
	var kinds []string
	for range 6 {
		for _, d := range b.passesLater(1).Decisions {
			if d.Path == "Films/x.mkv" {
				kinds = append(kinds, d.Kind)
			}
		}
	}
	if !slices.Equal(kinds, []string{"modified"}) {
		t.Errorf("the passes decided %q of the film, want it modified once", kinds)
	}
	for _, id := range b.ids() {
		if got := b.readMedia(id, "Films/x.mkv"); got != "a new film" {
			t.Errorf("%s holds %q at the film's name: %s", id, got, b.filesLine())
		}
	}
	if left := b.openViewOps(); len(left) > 0 {
		t.Errorf("operations of the view never taken in: %+v", left)
	}
}

// A film put directly at the very name another was deleted from through the view, or at the one a folder's rename and a
// deletion of the view left: the first is that film made again, its next version, never a deletion (specs.md §15.12);
// the second the deletion of the one and a film of its own. A dry run of the pass that finds either writes nothing.
func TestAFilmPutWhereTheViewDeletedOneIsThatFilmMadeAgainAtItsVeryName(t *testing.T) {
	for _, tc := range []struct {
		name, at string
		want     []string
	}{
		{"its very name", "Films/x.mkv", []string{"Films/x.mkv modified"}},
		{"the name its folder left", "Shows/x.mkv", []string{"Shows/x.mkv deleted"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Films/x.mkv", "film x")
				b.write(id, "Films/keep.mkv", "kept")
			}
			b.scan(true)
			b.passesLater(2)
			if tc.at != "Films/x.mkv" {
				if err := b.gatedView().Rename(t.Context(), "Films", "Shows", false, viewer); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.gatedView().Unlink(t.Context(), tc.at, viewer); err != nil {
				t.Fatal(err)
			}
			b.write("t1", "Films/x.mkv", "a new film")
			before := b.text("SELECT group_concat(disk_id || file_id || COALESCE(gone_kind, '-') || COALESCE(gone_ns, 0) || state, ' ') FROM copies")
			b.dryPass()
			if after := b.text("SELECT group_concat(disk_id || file_id || COALESCE(gone_kind, '-') || COALESCE(gone_ns, 0) || state, ' ') FROM copies"); after != before {
				t.Errorf("a dry run wrote in the catalog: %s, before it %s", after, before)
			}
			var got []string
			for range 6 {
				for _, d := range b.passesLater(1).Decisions {
					if d.Kind == "modified" || d.Kind == "deleted" {
						got = append(got, d.Path+" "+d.Kind)
					}
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("the passes decided %q, want %q", got, tc.want)
			}
			for _, id := range b.ids() {
				if got := b.readMedia(id, "Films/x.mkv"); got != "a new film" {
					t.Errorf("%s holds %q at Films/x.mkv: %s", id, got, b.filesLine())
				}
			}
			if left := b.openViewOps(); len(left) > 0 {
				t.Errorf("operations of the view never taken in: %+v", left)
			}
		})
	}
}

// A film renamed directly on one disk while another is away stays behind there, at its old name, where the view presents
// nothing any more. A new film is saved there through the view, taken in by a pass or not, then saved again once the
// disk is back, on it, which sweeps the copy behind to the trash; it is renamed since, or not. That copy is gone from a
// name its film has left, for another file: two films, each at its name on two disks (specs.md §15.12, §21.2; flaw 145
// of conformance/models/README.md, whose remedy left this form, in v0.1.1 too: before, the copy behind read as the
// version the view presented, the new film took the name of the first on every disk, which went to the trash, and
// nothing was left where its user had saved it).
func TestACopyBehindSweptByTheViewForAnotherFileKeepsItsFilm(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, form := range []string{
			"saved twice", "saved twice, then renamed", "saved twice, then deleted",
			"taken in, then saved", "taken in, then saved and renamed", "taken in, then saved and deleted",
		} {
			t.Run(direct+", "+form, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					for i := range 8 {
						b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
					}
					b.write(id, "Shows/keep.mkv", "kept")
					b.write(id, "Films/keep.mkv", "kept too")
				}
				b.write("t1", "Films/x.mkv", "film x")
				b.write("t2", "Films/x.mkv", "film x")
				b.scan(true)
				b.passesLater(2)
				b.gone[b.dirs["t2"]] = true
				b.rename("t1", "Films/x.mkv", "Shows/x.mkv")
				b.passesLater(3)
				first := strings.HasPrefix(form, "taken in")
				if first {
					saveThroughView(t, b, "t1", "Films/x.mkv", "film z")
					b.passesLater(3)
				}
				b.gone = map[string]bool{}
				at, saved := "Films/x.mkv", false
				// As the job that renames the copy behind starts, once the pass found its disk back.
				b.fail[b.dirs["t2"]] = func(call, name string) error {
					if saved || call != "info" || name != "media" {
						return nil
					}
					saved = true
					if !first {
						saveThroughView(t, b, "t1", "Films/x.mkv", "film z")
					}
					saveThroughView(t, b, "t2", "Films/x.mkv", "film z, again")
					if strings.HasSuffix(form, "renamed") {
						at = "Shows/z.mkv"
						if err := b.gatedView().Rename(t.Context(), "Films/x.mkv", at, false, viewer); err != nil {
							t.Error(err)
						}
					}
					if strings.HasSuffix(form, "deleted") {
						if err := b.gatedView().Unlink(t.Context(), "Films/x.mkv", viewer); err != nil {
							t.Error(err)
						}
					}
					return nil
				}
				b.passesLater(1)
				delete(b.fail, b.dirs["t2"])
				if swept := b.openViewOps(); !saved || len(swept) == 0 || b.readMedia("t2", "Films/x.mkv") == "film x" {
					t.Fatalf("the copy behind was not swept: %+v, %s", swept, b.filesLine())
				}
				restsAsTheDaemon(t, b)
				for name, want := range map[string]string{"Shows/x.mkv": "film x", at: "film z, again"} {
					held := 0
					for _, id := range b.ids() {
						if got := b.readMedia(id, name); got == want {
							held++
						} else if got != "absent" {
							t.Errorf("%s holds %q at %s: %s", id, got, name, b.filesLine())
						}
					}
					copies := 2
					if name == "Films/x.mkv" && strings.HasSuffix(form, "deleted") {
						copies = 0
					}
					if held != copies {
						t.Errorf("%d disks hold %q at %s, want %d: %s", held, want, name, copies, b.filesLine())
					}
				}
			})
		}
	}
}

// A copy behind went from its file's own path only by an operation of the view that sent that very copy, by its inode on
// its disk, to the trash from there, at the name the view presented the file at when it ran.
func TestACopyBehindGoesFromItsFilesPathOnlyWhereTheViewHadIt(t *testing.T) {
	folder := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Folder: true, Disk: "t2", Path: "Films", Path2: "Shows", State: catalog.OpDone}
	unlink := func(disk, path, key string) catalog.ViewOp {
		return catalog.ViewOp{ID: 2, Kind: catalog.ViewUnlink, Disk: disk, Path: path, FileKey: key, OpID: 1, State: catalog.OpDone}
	}
	// A replacement of what disk t2 held at Shows/x.mkv, made on t1; presented is the file its journal names, -1 for none.
	replace := func(key string, presented int64) catalog.ViewOp {
		v := catalog.ViewOp{ID: 2, Kind: catalog.ViewReplace, Disk: "t1", OpDisk: "t2", Path: "Other/y.mkv", Path2: "Shows/x.mkv", OpID: 1,
			OpKind: catalog.OpTrash, OpFileKey: key, FileKey: "3", State: catalog.OpDone}
		if presented >= 0 {
			v.Presented = sql.NullInt64{Int64: presented, Valid: true}
		}
		return v
	}
	for _, tc := range []struct {
		name string
		path string
		key  string
		ops  []catalog.ViewOp
		want bool
	}{
		{"deleted at its file's path", "Shows/x.mkv", "7", []catalog.ViewOp{folder, unlink("t2", "Shows/x.mkv", "7")}, true},
		{"deleted where a rename of the view took its file", "Films/x.mkv", "7", []catalog.ViewOp{folder, unlink("t2", "Shows/x.mkv", "7")}, true},
		{"deleted at the name it was left at", "Shows/x.mkv", "7", []catalog.ViewOp{unlink("t2", "Films/x.mkv", "7")}, false},
		{"another copy of that disk", "Shows/x.mkv", "7", []catalog.ViewOp{folder, unlink("t2", "Shows/x.mkv", "8")}, false},
		{"the same inode of another disk", "Shows/x.mkv", "7", []catalog.ViewOp{folder, unlink("t1", "Shows/x.mkv", "7")}, false},
		{"its inode unknown", "Shows/x.mkv", "", []catalog.ViewOp{folder, unlink("t2", "Shows/x.mkv", "")}, false},
		{"no operation of the view", "Shows/x.mkv", "7", nil, false},
		{"replaced at its file's path", "Shows/x.mkv", "7", []catalog.ViewOp{folder, replace("7", 1)}, true},
		{"replaced there, its journal from before it named a file", "Shows/x.mkv", "7", []catalog.ViewOp{folder, replace("7", -1)}, true},
		{"another file replaced there", "Shows/x.mkv", "7", []catalog.ViewOp{folder, replace("7", 9)}, false},
		{"replaced there, the name free", "Shows/x.mkv", "7", []catalog.ViewOp{folder, replace("", 1)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &pass{viewOps: tc.ops}
			if got := p.goneFromItsPath(1, tc.path, "t2", tc.key); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
