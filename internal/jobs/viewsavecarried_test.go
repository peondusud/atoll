package jobs

import (
	"fmt"
	"testing"
)

// saveWithout saves a file through the view without a disk, as a program saves: a temporary file, made on the disk on,
// which has the most room, then renamed onto the name.
func saveWithout(t *testing.T, b *bench, away, on, name, text string) {
	t.Helper()
	b.spaces = map[string][2]int64{}
	for _, id := range b.ids() {
		b.spaces[b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
	}
	b.spaces[b.dirs[on]] = [2]int64{1 << 41, 1 << 40}
	b.realClock()
	w, tmp := b.viewWithout(away), name+".save"
	f, _, err := w.Create(t.Context(), tmp, 0o644, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(text), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	pastTick()
	b.realClock()
	if err := w.Rename(t.Context(), tmp, name, false, viewer); err != nil {
		t.Fatal(err)
	}
}

// A film F renamed through the view onto G, which goes to the trash, then saved at G, the save made on a disk that
// held no copy of F, then renamed back to F, all before a pass: the save replaced F's version, which the view brought
// back to F, a change of F made through the view (specs.md §15.10; flaw 149 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-21, "follow the save", as flaw 133's "as on one disk"). Before, the walk of that disk
// found a copy new to it at F, of another size than F's: a conflict between the save and F's old copy on the third
// disk, away meanwhile, which the user had to resolve.
func TestASaveThroughTheViewCarriedBackToItsFilesNameIsItsChange(t *testing.T) {
	const f, g = "Films/h.mkv", "Shows/B/h.mkv"
	for _, form := range []string{"t3 away, a pass before it is back", "t3 away, no pass before it is back", "every disk there"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
			}
			b.write("t2", f, "film F")
			b.write("t3", f, "film F")
			b.write("t1", g, "film G")
			b.scan(true)
			b.passesLater(2)
			away := "t3"
			if form == "every disk there" {
				away = ""
			}
			b.gone = map[string]bool{b.dirs[away]: away != ""}
			pastTick()
			b.realClock()
			if err := b.viewWithout(away).Rename(t.Context(), f, g, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			saveWithout(t, b, away, "t1", g, "saved")
			pastTick()
			b.realClock()
			if err := b.viewWithout(away).Rename(t.Context(), g, f, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			if form == "t3 away, a pass before it is back" {
				b.passesLater(1)
			}
			b.gone = map[string]bool{}
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			restsAsTheDaemon(t, b)
			// replicas = 0: the save, on one disk, is unprotected, and no disk holds anything else at its name.
			held := 0
			for _, id := range b.ids() {
				switch got := b.readMedia(id, f); got {
				case "absent":
				case "saved":
					held++
				default:
					t.Errorf("%s holds %q at %s, where the view's user left the save", id, got, f)
				}
			}
			if st := b.text("SELECT COALESCE(max(state), 'none') FROM files WHERE lpath = ?", []byte(f)); held == 0 || st != "unprotected" {
				t.Errorf("%d disks hold the save, its file %s: %s", held, st, b.filesLine())
			}
			for _, id := range b.ids() {
				if got := b.readMedia(id, g); got != "absent" {
					t.Errorf("%s holds %q at %s, which the view renamed away", id, got, g)
				}
			}
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
				t.Errorf("%d files in conflict: %s", n, b.filesLine())
			}
		})
	}
}
