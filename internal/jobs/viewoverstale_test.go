package jobs

import (
	"fmt"
	"testing"
)

// holdsEverywhere checks that every disk that holds a name holds the text given there, that at least n do, and that
// the file is in no conflict.
func (b *bench) holdsEverywhere(name, text string, n int) {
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
	if held < n {
		b.t.Errorf("%d disks hold %q at %s, not %d", held, text, name, n)
	}
	if st := b.text("SELECT COALESCE(max(state), 'none') FROM files WHERE lpath = ?", []byte(name)); st != "ok" {
		b.t.Errorf("%s is %s: %s", name, st, b.filesLine())
	}
}

// A file saved through the view, then saved again through it while the pass that takes the first save in runs, the
// second save landing on a disk whose copy that pass makes, or made, stale: the view presented the first version, which
// the second replaced, a modification (specs.md §15.4, §21.2; flaw 144 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-20, "the last counts"). Before, the copy stale replaced read as a version of its own,
// and the file a conflict, though one user saved it twice through the view alone. A rename of another file onto it
// through the view, at that time, is the same replacement, and so is the second save while a disk is away.
func TestASaveThroughTheViewOverACopyMadeStaleIsAModification(t *testing.T) {
	const name, other = "A/a.txt", "A/b.txt"
	for _, form := range []string{"save on t3", "save on t1", "rename onto it on t3", "save on t3 with t1 away", "save on t3, journaled before migration 0039"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, name, "the first version")
				b.write(id, "A/rest.txt", "the rest")
			}
			b.scan(true)
			b.duePasses(2)
			pastTick()
			first, second, last := "t2", "t3", "the version saved last"
			save := saveThroughView
			switch form {
			case "save on t1":
				second = "t1"
			case "save on t3, journaled before migration 0039":
				// Rows that name no file presented: the pass reads it from the journal and the catalog, as before (flaw 148).
				save = func(t *testing.T, b *bench, disk, name, text string) {
					t.Helper()
					saveThroughView(t, b, disk, name, text)
					if _, err := b.db.ExecContext(t.Context(), "UPDATE view_ops SET presented_id = NULL"); err != nil {
						t.Fatal(err)
					}
				}
			case "save on t3 with t1 away":
				// t1 unplugged, the view and the daemon without it, until the passes that follow.
				first, second = "t3", "t2"
				b.gone = map[string]bool{b.dirs["t1"]: true}
				save = func(t *testing.T, b *bench, disk, name, text string) {
					t.Helper()
					b.spaces = map[string][2]int64{b.dirs["t2"]: {1 << 41, 1 << 39}, b.dirs["t3"]: {1 << 41, 1 << 39}}
					b.spaces[b.dirs[disk]] = [2]int64{1 << 41, 1 << 40}
					b.realClock()
					w := b.viewWithout("t1")
					f, _, err := w.Create(t.Context(), name+".save", 0o644, viewer)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := fmt.Fprint(f, text); err != nil {
						t.Fatal(err)
					}
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					pastTick()
					b.realClock()
					if err := w.Rename(t.Context(), name+".save", name, false, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
				}
			}
			save(t, b, first, name, "the version saved first")
			if form == "rename onto it on t3" {
				save(t, b, second, other, last)
			}
			b.duringAPass("t2", func() {
				if form == "rename onto it on t3" {
					pastTick()
					b.realClock()
					if err := b.gatedView().Rename(t.Context(), other, name, false, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
					return
				}
				save(t, b, second, name, last)
			})
			pastTick()
			b.duePasses(1)
			b.gone = map[string]bool{}
			b.duePasses(4)
			b.holdsEverywhere(name, last, 2)
			if form == "rename onto it on t3" {
				for _, id := range b.ids() {
					if got := b.readMedia(id, other); got != "absent" {
						t.Errorf("%s holds %q at %s, which the view renamed", id, got, other)
					}
				}
			}
			if n := b.count("SELECT count(*) FROM trash WHERE reason = 'overwritten'"); n == 0 {
				t.Errorf("no version the save replaced is in the trash: %s", b.text("SELECT COALESCE(group_concat(disk_id || ' ' || reason), '') FROM trash"))
			}
		})
	}
}

// A film renamed through the view on one disk, then a new file saved at its old name through the view, before the
// passes carried the rename to the film's other copies: a save that lands on a disk where the film's copy still waits
// at the old name replaces that copy, which the view presented nowhere, by the new file. What is at the old name is
// the new file, and the film stays the file renamed (specs.md §21.2; flaw 145 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-20, "two files"). Before, the new file read as the film modified: it took the film's
// new name on every disk, nothing was left at the old one, and the film went to the trash.
func TestANewFileSavedAtTheOldNameOfAFilmTheViewRenamedIsAnotherFile(t *testing.T) {
	const film, to = "A/a.mkv", "A/b.mkv"
	for _, over := range []bool{false, true} {
		for _, saves := range [][]string{{"t1", "t2"}, {"t1", "t3"}, {"t1", "pass", "t2"}, {"t1", "t2", "t3"}, {"pass", "t1", "t3"},
			{"t1", "t2", "delete"}, {"t1", "t2", "pass", "delete"}, {"t1", "t2", "t3", "delete"}, {"t1", "t3", "delete", "pass"}} {
			t.Run(fmt.Sprintf("over %v saves %v", over, saves), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"30s\"\nreplicas = 2\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, film, "the film")
					b.write(id, "A/rest.txt", "the rest")
					if over {
						b.write(id, to, "another film")
					}
				}
				b.scan(true)
				b.duePasses(2)
				pastTick()
				b.spaces = map[string][2]int64{}
				for _, id := range b.ids() {
					b.spaces[b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
				}
				b.spaces[b.dirs["t1"]] = [2]int64{1 << 41, 1 << 40}
				b.realClock()
				if err := b.gatedView().Rename(t.Context(), film, to, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				last := ""
				for i, disk := range saves {
					if disk == "pass" {
						b.realClock()
						b.pass()
						pastTick()
						continue
					}
					if disk == "delete" {
						b.realClock()
						if err := b.gatedView().Unlink(t.Context(), film, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
						last = ""
						continue
					}
					last = fmt.Sprintf("a new file, save %d", i)
					saveThroughView(t, b, disk, film, last)
				}
				b.duePasses(6)
				b.holdsEverywhere(to, "the film", 2)
				if last != "" {
					b.holdsEverywhere(film, last, 2)
				} else {
					for _, id := range b.ids() {
						if got := b.readMedia(id, film); got != "absent" {
							t.Errorf("%s still holds %q at %s, deleted through the view", id, got, film)
						}
					}
				}
				if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = ?", "done"); n != 0 {
					t.Errorf("%d operations of the view not taken in", n)
				}
			})
		}
	}
}

// A file saved through the view on one disk, while a user renamed it directly on another and no pass had seen that
// yet: the view presented the file at its name, and the save is its new version, which follows the rename the passes
// then decide (flaw 140). What the save sent to the trash is the file's copy behind that rename, not the copy of a file
// the view had moved away: no other file came to that name, through the view or the catalog or a disk (flaw 145's
// remedy, as built on 2026-12-20, read the file's path the passes had given it since, and took the save for another
// file: the rename behind it ended changed at each pass, a day long, until the net let the save go). Found by the
// random test, seed 63919, then reduced.
func TestASaveThroughTheViewBeforeADirectRenameIsDecidedFollowsIt(t *testing.T) {
	const name, to = "Shows/A/g.mkv", "Shows/A/h.mkv"
	for _, on := range []string{"t2", "t3"} {
		t.Run("saved on "+on, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, name, "the film")
				b.write(id, "Shows/A/rest.txt", "the rest")
			}
			b.scan(true)
			b.passesLater(2)
			b.rename("t1", name, to)
			pastTick()
			saveThroughView(t, b, on, name, "saved through the view")
			pastTick()
			restsAsTheDaemon(t, b)
			b.holdsEverywhere(to, "saved through the view", 3)
			for _, id := range b.ids() {
				if got := b.readMedia(id, name); got != "absent" {
					t.Errorf("%s still holds %q at %s", id, got, name)
				}
			}
		})
	}
}

// A film saved through the view, the save landing on t1, then its name swapped directly with another film's on the two
// other disks before a pass: the save replaced the film the view presented at that name when it ran, which the passes
// then follow to the other name, and the other film takes the first (specs.md §21.2; flaw 148 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-21, "journal the file presented"). Before, the
// pass read the save as the other film's, now at that name in the catalog: the rename of t1's copy ended changed at
// every pass, and the save was replicated only once the net let go of the view's operation, a day later.
func TestASaveThroughTheViewBeforeADirectSwapIsTheFilmsChange(t *testing.T) {
	const f, a = "Films/g.mkv", "Shows/A/h.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		for _, name := range []string{f, a, "Shows/B/h.mkv"} {
			b.write(id, name, "film "+name)
		}
	}
	b.scan(true)
	b.passesLater(2)
	saveThroughView(t, b, "t1", f, "saved "+f)
	b.rename("t3", f, a)
	b.rename("t2", a, f)
	restsAsTheDaemon(t, b)
	b.holdsEverywhere(a, "saved "+f, 2)
	b.holdsEverywhere(f, "film "+a, 2)
}
