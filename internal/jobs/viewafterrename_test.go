package jobs

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
)

func TestAFilmTheViewRenamedKeepsItsNameWhateverIsSavedAtItsOldOne(t *testing.T) {
	const film, to = "A/g.mkv", "F/g.mkv"
	for _, form := range []string{"save save", "save pass save", "save delete save", "over save save", "save", "over save", "folder save save"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			b.write("t2", film, "the film")
			for _, id := range b.ids() {
				b.write(id, "A/rest.txt", "the rest")
				b.write(id, "F/rest.txt", "the rest")
			}
			over, folder := strings.HasPrefix(form, "over"), strings.HasPrefix(form, "folder")
			if over {
				b.write("t2", to, "the film before")
			}
			b.scan(true)
			b.passesLater(2)
			b.realClock()
			pastTick()
			view, name, old := b.gatedView(), to, film
			if folder {
				name, old = "G/g.mkv", film
				if err := view.Rename(t.Context(), "A", "G", false, viewer); err != nil {
					t.Fatal(err)
				}
				if _, err := b.gatedView().Mkdir(t.Context(), "A", 0o755, viewer); err != nil {
					t.Fatal(err)
				}
			} else if err := view.Rename(t.Context(), film, to, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			for _, step := range strings.Fields(form) {
				switch step {
				case "save":
					saveThroughView(t, b, "t1", old, "a new file")
				case "delete":
					if err := b.gatedView().Unlink(t.Context(), old, viewer); err != nil {
						t.Fatal(err)
					}
				case "pass":
					b.gone[b.dirs["t2"]] = true
					b.realClock()
					b.pass()
					delete(b.gone, b.dirs["t2"])
				}
				pastTick()
			}
			b.gone[b.dirs["t2"]] = true
			b.realClock()
			b.pass()
			delete(b.gone, b.dirs["t2"])
			b.passesLater(6)
			b.oneFileAt(name, "the film")
			b.oneFileAt(old, "a new file")
			b.allTakenIn()
		})
	}
}

func TestAFilmRenamedToTheNameTheViewTookAnotherFromWaitsForItsDisk(t *testing.T) {
	const first, to, second = "A/g.mkv", "B/m.mkv", "F/h.mkv"
	for _, form := range []string{"away", "away then retired", "retired", "away, second on two disks"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
			b.write("t1", first, "the first film")
			b.write("t3", first, "the first film")
			b.write("t2", second, "the second film")
			if form == "away, second on two disks" {
				b.write("t3", second, "the second film")
			}
			for _, id := range b.ids() {
				b.write(id, "A/rest.txt", "the rest")
				b.write(id, "B/rest.txt", "the rest")
				b.write(id, "F/rest.txt", "the rest")
			}
			b.scan(true)
			b.passesLater(2)
			b.realClock()
			pastTick()
			for _, act := range [][2]string{{first, to}, {second, first}} {
				if err := b.gatedView().Rename(t.Context(), act[0], act[1], false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
			}
			if form != "retired" {
				b.gone[b.dirs["t1"]] = true
				b.passesLater(2)
			}
			delete(b.gone, b.dirs["t1"])
			if strings.Contains(form, "retired") {
				b.withoutDisk("t1")
			}
			b.passesLater(6)
			b.oneFileAt(to, "the first film")
			b.oneFileAt(first, "the second film")
			for _, id := range b.ids() {
				if got := b.readMedia(id, second); got != "absent" {
					t.Errorf("%s still holds %q at %s", id, got, second)
				}
			}
			b.allTakenIn()
		})
	}
}

func TestASaveOverAVersionTheViewMadeOnADiskThenRetiredIsReplicated(t *testing.T) {
	const film, to, name = "A/g.mkv", "B/g.mkv", "A/g.mkv.save"
	for _, form := range []string{"retired", "retired, deleted since", "there"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
			b.write("t1", film, "the film")
			b.write("t2", film, "the film")
			for _, id := range b.ids() {
				b.write(id, "A/rest.txt", "the rest")
				b.write(id, "B/rest.txt", "the rest")
			}
			b.scan(true)
			b.passesLater(2)
			b.realClock()
			pastTick()
			saveThroughView(t, b, "t3", film, "the film saved")
			if err := b.gatedView().Rename(t.Context(), film, to, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.madeThroughView("t2", name, "a file saved")
			b.realClock()
			b.pass()
			pastTick()
			saveThroughView(t, b, "t1", name, "the file saved again")
			if form == "retired, deleted since" {
				if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
			}
			if form != "there" {
				b.withoutDisk("t2")
			}
			b.passesLater(8)
			if form == "retired, deleted since" {
				if got := b.readMedia("t1", name); got != "absent" {
					t.Errorf("t1 holds %q at %s, deleted through the view", got, name)
				}
			} else if b.readMedia("t1", name) != "the file saved again" || b.readMedia("t3", name) != "the file saved again" && b.readMedia("t2", name) != "the file saved again" {
				t.Errorf("the file saved again is not on two disks: %s", b.filesLine())
			}
			b.allTakenIn()
		})
	}
}

func TestASaveOverAFilmRenamedToTheNameOfOneTheViewDeletedEndsInNoConflict(t *testing.T) {
	const name, other = "A/h.mkv", "B/h.mkv"
	for _, disk := range []string{"t1", "t2", "t3"} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(disk+" "+direct, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				b.write("t3", name, "the film deleted")
				b.write("t3", other, "the other film")
				for _, id := range b.ids() {
					b.write(id, "A/rest.txt", "the rest")
					b.write(id, "B/rest.txt", "the rest")
				}
				b.scan(true)
				b.passesLater(3)
				b.realClock()
				pastTick()
				if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				if err := b.gatedView().Rename(t.Context(), other, name, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				saveThroughView(t, b, disk, name, "saved")
				b.passesLater(6)
				b.holdsEverywhere(name, "saved", 2)
				for _, id := range b.ids() {
					if got := b.readMedia(id, other); got != "absent" {
						t.Errorf("%s still holds %q at %s", id, got, other)
					}
				}
				b.allTakenIn()
			})
		}
	}
}

func TestSavesAtBothNamesOfAFilmRenamedOntoAnotherAreTwoFiles(t *testing.T) {
	const from, to = "A/h.mkv", "B/h.mkv"
	for _, first := range []string{from, to} {
		for _, disk := range []string{"t1", "t2", "t3"} {
			t.Run(first+" "+disk, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				b.write("t3", from, "the film renamed")
				b.write("t3", to, "the film replaced")
				for _, id := range b.ids() {
					b.write(id, "A/rest.txt", "the rest")
					b.write(id, "B/rest.txt", "the rest")
				}
				b.scan(true)
				b.passesLater(3)
				b.realClock()
				pastTick()
				if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
					t.Fatal(err)
				}
				second := map[string]string{from: to, to: from}[first]
				on := map[string]string{to: disk, from: "t3"}
				for _, name := range []string{first, second} {
					pastTick()
					saveThroughView(t, b, on[name], name, "saved at "+name)
				}
				b.passesLater(6)
				b.holdsEverywhere(from, "saved at "+from, 2)
				b.holdsEverywhere(to, "saved at "+to, 2)
				b.allTakenIn()
			})
		}
	}
}

func TestAFilmRenamedAwayStaysWhateverTheViewRenamesToItsOldName(t *testing.T) {
	const old, renamed, first, second = "B/g.mkv", "B/h.mkv", "F/g.mkv", "F/h.mkv"
	for _, on := range [][]string{{"t1", "t2"}, {"t1", "t2", "t3"}} {
		for _, away := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v, unplugged %v", on, away), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
				for _, id := range on {
					b.write(id, old, "the film renamed")
				}
				b.write("t1", first, "the first film")
				b.write("t2", second, "the second film")
				for _, id := range b.ids() {
					b.write(id, "B/rest.txt", "the rest")
					b.write(id, "F/rest.txt", "the rest")
				}
				b.scan(true)
				b.passesLater(3)
				b.realClock()
				for _, r := range [][2]string{{old, renamed}, {first, old}, {second, old}} {
					pastTick()
					if err := b.gatedView().Rename(t.Context(), r[0], r[1], false, viewer); err != nil {
						t.Fatal(err)
					}
				}
				b.gone = map[string]bool{b.dirs["t1"]: away}
				b.passesLater(4)
				b.gone = map[string]bool{}
				b.passesLater(5)
				b.oneFileAt(renamed, "the film renamed")
				b.oneFileAt(old, "the second film")
				b.allTakenIn()
			})
		}
	}
}

func TestSavesAtBothNamesOfAFilmRenamedWhoseDiskIsTakenOutEndInNoConflict(t *testing.T) {
	const from, to = "A/h.mkv", "B/h.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
	b.write("t3", from, "the film renamed")
	b.write("t3", to, "the film replaced")
	for _, id := range b.ids() {
		b.write(id, "A/rest.txt", "the rest")
		b.write(id, "B/rest.txt", "the rest")
	}
	b.scan(true)
	b.passesLater(3)
	other := b.text("SELECT disk_id FROM copies JOIN files ON files.id = file_id WHERE lpath = ? AND disk_id <> 't3'", []byte(from))
	b.realClock()
	pastTick()
	if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	saveThroughView(t, b, other, to, "saved over it")
	pastTick()
	saveThroughView(t, b, "t3", from, "saved where it was")
	b.passesLater(1)
	b.withoutDisk("t3")
	b.passesLater(6)
	b.holdsEverywhere(to, "saved over it", 2)
}

func TestAFilmSavedThenRenamedIsNoVersionOfWhatIsSavedAtItsOldName(t *testing.T) {
	const old, renamed = "A/h.mkv", "F/h.mkv"
	for _, on := range [][2]string{{"t2", "t3"}, {"t1", "t2"}, {"t1", "t3"}} {
		for passes := range 3 {
			for _, away := range []bool{false, true} {
				t.Run(fmt.Sprintf("%v, %d passes, unplugged %v", on, passes, away), func(t *testing.T) {
					b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
					b.write(on[0], old, "the film")
					b.write(on[1], old, "the film")
					for _, id := range b.ids() {
						b.write(id, "A/rest.txt", "the rest")
						b.write(id, "F/rest.txt", "the rest")
					}
					b.scan(true)
					b.passesLater(3)
					first := slices.DeleteFunc(b.ids(), func(id string) bool { return id == on[0] || id == on[1] })[0]
					b.realClock()
					pastTick()
					saveThroughView(t, b, first, old, "the film, saved")
					if passes > 0 {
						b.passesLater(passes)
						b.realClock()
					}
					pastTick()
					if err := b.gatedView().Rename(t.Context(), old, renamed, false, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
					saveThroughView(t, b, on[0], old, "another film")
					b.gone = map[string]bool{b.dirs[on[1]]: away}
					b.passesLater(4)
					b.gone = map[string]bool{}
					b.passesLater(4)
					b.holdsEverywhere(renamed, "the film, saved", 2)
					b.holdsEverywhere(old, "another film", 2)
					b.allTakenIn()
				})
			}
		}
	}
}

func TestAFilmRenamedOverASaveIsNoVersionOfTheFilmSaved(t *testing.T) {
	const film, other = "A/h.mkv", "F/h.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
	for _, at := range []struct {
		id    string
		names []string
	}{{"t1", []string{other}}, {"t2", []string{other, film}}, {"t3", []string{film}}} {
		for _, name := range append(at.names, "A/rest.txt", "F/rest.txt") {
			b.write(at.id, name, "first "+name)
		}
	}
	b.scan(true)
	b.passesLater(3)
	b.realClock()
	pastTick()
	saveThroughView(t, b, "t1", film, "saved")
	pastTick()
	if err := b.gatedView().Rename(t.Context(), other, film, false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	saveThroughView(t, b, "t1", film, "saved again")
	pastTick()
	if err := b.gatedView().Rename(t.Context(), film, other, false, viewer); err != nil {
		t.Fatal(err)
	}
	b.now = time.Now().Add(time.Hour).UnixNano()
	for _, out := range b.asTheDaemon(t) {
		for _, o := range out.Operations {
			if o.Outcome == "changed" {
				t.Errorf("%+v", o)
			}
		}
	}
	b.holdsEverywhere(other, "saved again", 2)
	b.allTakenIn()
	if n := b.count("SELECT count(*) FROM files WHERE lpath = ?", []byte(film)); n != 0 {
		t.Errorf("%s is still in the catalog: %s", film, b.filesLine())
	}
}

func TestAFilmRenamedBackOverSavesIsNoDeletionOfTheCopyTheySwept(t *testing.T) {
	const film, aside = "A/h.mkv", "A/z.mkv"
	for passed := range 4 {
		t.Run(fmt.Sprintf("a pass after act %d", passed), func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
			b.write("t2", film, "the film")
			b.write("t3", film, "the film")
			for _, id := range b.ids() {
				b.write(id, "A/rest.txt", "the rest")
			}
			b.scan(true)
			b.passesLater(3)
			b.realClock()
			rename := func(from, to string) {
				if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
					t.Fatal(err)
				}
			}
			for i, act := range []func(){
				func() { rename(film, aside) },
				func() { saveThroughView(t, b, "t1", film, "saved") },
				func() { saveThroughView(t, b, "t3", film, "saved again") },
				func() { rename(aside, film) },
			} {
				pastTick()
				act()
				if i+1 == passed {
					b.passesLater(1)
					b.realClock()
				}
			}
			b.gone = map[string]bool{b.dirs["t3"]: true}
			b.passesLater(3)
			b.gone = map[string]bool{}
			b.passesLater(4)
			b.holdsEverywhere(film, "the film", 2)
			b.allTakenIn()
		})
	}
}

func TestAFilmSavedThenDeletedThroughTheViewStaysDeletedWhateverBecomesOfItsDisk(t *testing.T) {
	const film, renamed = "F/h.mkv", "A/h.mkv"
	for _, end := range []string{"back", "retired"} {
		for _, away := range []string{"", renamed} {
			t.Run(end+" "+away, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				b.write("t1", film, "the film")
				b.write("t2", film, "the film")
				for _, id := range b.ids() {
					b.write(id, "A/rest.txt", "the rest")
					b.write(id, "F/rest.txt", "the rest")
				}
				b.scan(true)
				b.passesLater(3)
				b.realClock()
				pastTick()
				saveThroughView(t, b, "t3", film, "the film, saved")
				b.passesLater(1)
				b.realClock()
				pastTick()
				last := film
				if away != "" {
					if err := b.gatedView().Rename(t.Context(), film, away, false, viewer); err != nil {
						t.Fatal(err)
					}
					last = away
					pastTick()
				}
				if err := b.gatedView().Unlink(t.Context(), last, viewer); err != nil {
					t.Fatal(err)
				}
				b.gone = map[string]bool{b.dirs["t3"]: true}
				b.passesLater(3)
				if n := b.count("SELECT count(*) FROM jobs"); n != 0 {
					t.Errorf("%d jobs with the disk of the save away: %s", n, b.filesLine())
				}
				if end == "retired" {
					b.neverReadAgain("retired", "t3")
					b.withoutDisk("t3")
				} else {
					b.gone = map[string]bool{}
				}
				b.passesLater(4)
				for _, id := range []string{"t1", "t2"} {
					for _, name := range []string{film, renamed} {
						if got := b.readMedia(id, name); got != "absent" {
							t.Errorf("%s holds %q at %s, which the view deleted", id, got, name)
						}
					}
				}
				b.allTakenIn()
			})
		}
	}
}

func TestCarriedAwaySince(t *testing.T) {
	op := func(id int64, kind, disk, from, to, key string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Disk: disk, Path: from, Path2: to, State: catalog.OpDone, FileKey: key}
	}
	save := op(1, catalog.ViewReplace, "t1", "tmp", "A/a", "k")
	folder := catalog.ViewOp{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "A", Path2: "B", State: catalog.OpDone, Folder: true, Holders: []string{"t1"}}
	planned := op(2, catalog.ViewRename, "t1", "A/a", "b", "k")
	planned.State = catalog.OpPlanned
	for _, tc := range []struct {
		name string
		ops  []catalog.ViewOp
		want bool
	}{
		{"nothing since", []catalog.ViewOp{save}, false},
		{"renamed", []catalog.ViewOp{save, op(2, catalog.ViewRename, "t1", "A/a", "b", "k")}, true},
		{"renamed over another", []catalog.ViewOp{save, op(2, catalog.ViewReplace, "t1", "A/a", "b", "k")}, true},
		{"its folder renamed", []catalog.ViewOp{save, folder}, true},
		{"renamed and back", []catalog.ViewOp{save, op(2, catalog.ViewRename, "t1", "A/a", "b", "k"), op(3, catalog.ViewRename, "t1", "b", "A/a", "k")}, false},
		{"being renamed", []catalog.ViewOp{save, planned}, false},
		{"another file renamed from there", []catalog.ViewOp{save, op(2, catalog.ViewRename, "t1", "A/a", "b", "l")}, false},
		{"renamed on another disk", []catalog.ViewOp{save, op(2, catalog.ViewRename, "t2", "A/a", "b", "k")}, false},
		{"replaced there from another disk", []catalog.ViewOp{save, op(2, catalog.ViewReplace, "t2", "tmp", "A/a", "l")}, false},
		{"replaced there from another disk, then renamed", []catalog.ViewOp{save, op(2, catalog.ViewReplace, "t2", "tmp", "A/a", "l"), op(3, catalog.ViewRename, "t2", "A/a", "b", "l")}, true},
		{"replaced there with no inode, then renamed", []catalog.ViewOp{save, op(2, catalog.ViewReplace, "t2", "tmp", "A/a", ""), op(3, catalog.ViewRename, "t2", "A/a", "b", "l")}, false},
		{"replaced where it was renamed, then back", []catalog.ViewOp{save, op(2, catalog.ViewRename, "t1", "A/a", "b", "k"), op(3, catalog.ViewReplace, "t2", "tmp", "b", "l"), op(4, catalog.ViewRename, "t2", "b", "A/a", "l")}, true},
		{"a rename, no replacement", []catalog.ViewOp{op(1, catalog.ViewRename, "t1", "tmp", "A/a", "k"), op(2, catalog.ViewRename, "t1", "A/a", "b", "k")}, false},
		{"a replacement with no inode", []catalog.ViewOp{op(1, catalog.ViewReplace, "t1", "tmp", "A/a", ""), op(2, catalog.ViewRename, "t1", "A/a", "b", "")}, false},
	} {
		if got := carriedAwaySince(tc.ops, 0); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func (b *bench) madeThroughView(disk, name, text string) {
	b.t.Helper()
	for _, id := range b.ids() {
		b.spaces[b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
	}
	b.spaces[b.dirs[disk]] = [2]int64{1 << 41, 1 << 40}
	b.realClock()
	f, _, err := b.gatedView().Create(b.t.Context(), name, 0o644, viewer)
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(text), 0); err != nil {
		b.t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		b.t.Fatal(err)
	}
	pastTick()
}

func (b *bench) oneFileAt(name, text string) {
	b.t.Helper()
	held := 0
	for _, id := range b.ids() {
		switch got := b.readMedia(id, name); got {
		case "absent":
		case text:
			held++
		default:
			b.t.Errorf("%s holds %q at %s, where the view's user left %q", id, got, name, text)
		}
	}
	if held == 0 {
		b.t.Errorf("no disk holds %q at %s: %s", text, name, b.filesLine())
	}
	if st := b.text("SELECT COALESCE(max(state), 'none') FROM files WHERE lpath = ?", []byte(name)); st == "none" || st == "conflict" {
		b.t.Errorf("%s is %s: %s", name, st, b.filesLine())
	}
}

func (b *bench) allTakenIn() {
	b.t.Helper()
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = ?", "done"); n != 0 {
		b.t.Errorf("%d operations of the view not taken in", n)
	}
	if out := b.passesLater(1); len(out.Decisions)+len(out.Operations) != 0 {
		b.t.Errorf("the passes do not come to rest: %v %v", out.Decisions, out.Operations)
	}
}
