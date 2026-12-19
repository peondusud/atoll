//go:build flaws

package jobs

import (
	"fmt"
	"testing"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// A file deleted through the view, or renamed, then deleted, while another disk that holds it is away, with
// deletes.direct = "restore": once that disk is back, the file comes back with it, on every disk (flaw 115).
func TestFlawADeletionThroughTheViewIsForgottenWhileADiskIsAway(t *testing.T) {
	for _, tc := range []struct {
		name string
		acts []viewAct
	}{
		{"deleted", []viewAct{{"A/g.mkv", ""}}},
		{"renamed, then deleted", []viewAct{{"A/g.mkv", "A/x.mkv"}, {"A/x.mkv", ""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := actsBench(t, "restore")
			b.gone[b.dirs["t3"]] = true
			actThroughView(t, b, tc.acts...)
			for range 3 {
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.pass()
			}
			delete(b.gone, b.dirs["t3"])
			settlesThroughView(t, b, "A/g.mkv", "A/x.mkv")
		})
	}
}

// A file deleted through the view, then a folder made, or a symbolic link, at its name through it: the deletion is never
// decided, the file stays in the catalog and on the other disks, and no operation there is taken in (flaw 116).
func TestFlawAFolderOrALinkAtTheNameOfAFileTheViewDeletedHoldsItForGood(t *testing.T) {
	for _, link := range []bool{false, true} {
		t.Run(fmt.Sprintf("a link: %v", link), func(t *testing.T) {
			b := actsBench(t, "propagate")
			actThroughView(t, b, viewAct{"A/g.mkv", ""})
			var err error
			if link {
				_, err = b.gatedView().Symlink(t.Context(), "A/g.mkv", "../B/g.mkv", viewer)
			} else {
				_, err = b.gatedView().Mkdir(t.Context(), "A/g.mkv", 0o755, viewer)
			}
			if err != nil {
				t.Fatal(err)
			}
			settlesThroughView(t, b)
			if n := b.count("SELECT count(*) FROM files WHERE lpath = CAST('A/g.mkv' AS BLOB)"); n != 0 {
				t.Error("the catalog still holds the file deleted")
			}
		})
	}
}

// A file renamed through the view, which a pass takes in, then deleted through it: kept, and made again on the disk the
// deletion emptied, when its copies are a user's, or when a disk was away as the pass took in its folder's rename, which
// made Atoll's copies the user's (observation 28): a rule of specs.md §15.12 as it is written, for a deletion made
// directly on a disk.
func TestObservationAFileDeletedThroughTheViewAfterARenameIsKept(t *testing.T) {
	t.Run("a user's copies, the file renamed", func(t *testing.T) {
		b := actsBench(t, "propagate")
		actThroughView(t, b, viewAct{"A/g.mkv", "A/x.mkv"})
		settlesThroughView(t, b, "A/g.mkv")
		pastTick()
		actThroughView(t, b, viewAct{"A/x.mkv", ""})
		settlesThroughView(t, b, "A/x.mkv")
	})
	t.Run("Atoll's copies, the folder renamed, a disk away for a pass", func(t *testing.T) {
		b := atollsBench(t, "propagate")
		actThroughView(t, b, viewAct{"B", "C"})
		b.gone[b.dirs["t1"]] = true
		for range 2 {
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
		}
		delete(b.gone, b.dirs["t1"])
		settlesThroughView(t, b, "B")
		pastTick()
		actThroughView(t, b, viewAct{"C/g.mkv", ""})
		settlesThroughView(t, b, "C/g.mkv")
	})
}

// A file saved twice through the view before a pass, by a temporary file renamed onto it, each on another disk, and two
// files renamed one after the other onto a third, from two disks: a conflict, where the view presents the last, and where
// no disk had but one version a save replaced (flaw 117).
func TestFlawTwoReplacementsThroughTheViewFromTwoDisksMakeAConflict(t *testing.T) {
	settled := func(t *testing.T, b *bench, name, want string) {
		t.Helper()
		settlesThroughView(t, b)
		for _, id := range b.ids() {
			if got := b.readMedia(id, name); got != want {
				t.Errorf("%s holds at %s %q, want %q", id, name, got, want)
			}
		}
		if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
			t.Error("a file is in conflict")
		}
	}
	t.Run("two saves", func(t *testing.T) {
		b := actsBench(t, "propagate")
		b.spaces = map[string][2]int64{}
		for i, disk := range []string{"t1", "t2"} {
			for _, id := range b.ids() {
				b.spaces[b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
			}
			b.spaces[b.dirs[disk]] = [2]int64{1 << 41, 1 << 40}
			w, name := b.gatedView(), fmt.Sprintf("A/.save%d", i)
			f, _, err := w.Create(t.Context(), name, 0o644, viewer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fmt.Fprintf(f, "the version saved %d", i); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if !b.exists(disk, "media/"+name) {
				t.Fatalf("%s was not made on %s", name, disk)
			}
			pastTick()
			if err := w.Rename(t.Context(), name, "A/g.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
		}
		settled(t, b, "A/g.mkv", "the version saved 1")
	})
	t.Run("two files renamed onto a third", func(t *testing.T) {
		b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
		b.write("t1", "B/g.mkv", "the film B/g")
		b.write("t2", "B/h.mkv", "the long film B/h")
		b.write("t3", "A/g.mkv", "film A/g")
		b.scan(true)
		settlesThroughView(t, b)
		pastTick()
		actThroughView(t, b, viewAct{"B/h.mkv", "A/g.mkv"}, viewAct{"B/g.mkv", "A/g.mkv"})
		settled(t, b, "A/g.mkv", "the film B/g")
	})
}

// A symbolic link renamed through the view, as `ln -sf` does with a temporary name, or `mv`: refused, ESTALE, whatever
// the new name holds; and a file at that name goes to the trash first, back at the next reprise (flaw 118).
func TestFlawASymbolicLinkIsNeverRenamedThroughTheView(t *testing.T) {
	for _, tc := range []struct{ name, to string }{
		{"to a free name", "A/new"},
		{"onto a file", "A/g.mkv"},
		{"onto another link", "A/link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := actsBench(t, "propagate")
			w := b.gatedView()
			for name, target := range map[string]string{"A/link": "../B/g.mkv", "A/tmp": "../B/h.mkv"} {
				if _, err := w.Symlink(t.Context(), name, target, viewer); err != nil {
					t.Fatal(err)
				}
			}
			pastTick()
			if err := w.Rename(t.Context(), "A/tmp", tc.to, false, viewer); err != nil {
				t.Errorf("the link is not renamed: %v", err)
			}
			if n := b.count("SELECT count(*) FROM trash"); tc.to != "A/g.mkv" && n != 0 {
				t.Errorf("%d copies are in the trash", n)
			}
			settlesThroughView(t, b, "A/tmp")
			if got := b.readMedia("t1", tc.to); got != "the long film B/h" {
				t.Errorf("the new name leads to %q", got)
			}
		})
	}
}
