package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renameSourcePool makes three disks with the rest every disk holds, under deletes.direct = restore and one replica,
// writes each file given on t1 and t3, scans them and lets two passes take them in.
func renameSourcePool(t *testing.T, files map[string]string) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
	}
	for name, text := range files {
		b.write("t1", name, text)
		b.write("t3", name, text)
	}
	b.scan(true)
	b.passesLater(2)
	return b
}

// passesLater runs passes each past the settle of the one before, as the daemon's whole passes come.
func (b *bench) passesLater(n int) *Outcome {
	b.t.Helper()
	var out *Outcome
	for range n {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		out = b.pass()
	}
	return out
}

// renamesOf gives the renames a pass made or tried on a disk, as "from>to outcome".
func renamesOf(out *Outcome, disk string) []string {
	var list []string
	for _, o := range out.Operations {
		if o.Disk == disk && o.Kind == KindRename {
			list = append(list, o.Path+">"+o.To+" "+o.Outcome)
		}
	}
	return list
}

// A copy renamed directly on one disk, then removed there at its new name, a folder made at its old name, while the
// other disks rename the file: nothing of the copy is at its old name, nor anywhere on its disk. It leaves that disk's
// catalog when its rename looks for it, no deletion taken anywhere: the file keeps its other copies, a replica is made
// again, and the folder stays where it was made (specs.md §15.12; conformance/models/README.md, flaw 146, the
// maintainer's remedy, 2026-12-20, "gone from the disk"). Before, the rename found the folder at each pass and ended
// changed, for good: the file was held, a change on another disk never taken in, and the copy gone still counted, so no
// replica was made again.
func TestACopyWhoseOldNameHoldsAFolderLeavesItsDisk(t *testing.T) {
	for _, form := range []string{"direct only", "view rename, view folder", "view rename, direct folder", "no change"} {
		t.Run(form, func(t *testing.T) {
			b := renameSourcePool(t, map[string]string{"Films/g.mkv": "film g"})
			b.rename("t1", "Films/g.mkv", "Films/h.mkv")
			b.passesLater(1)
			w := b.gatedView()
			if strings.HasPrefix(form, "view rename") {
				pastTick()
				b.realClock()
				if err := w.Rename(t.Context(), "Films/g.mkv", "Films/h.mkv", false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
			} else {
				b.rename("t3", "Films/g.mkv", "Films/h.mkv")
			}
			want := "film g"
			if form != "no change" {
				want = "edited h"
				b.write("t3", "Films/h.mkv", want)
			}
			if form == "view rename, view folder" {
				// The view makes the folder on t1, the disk with the most room.
				b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 41, 1 << 40}, b.dirs["t2"]: {1 << 41, 1 << 38}, b.dirs["t3"]: {1 << 41, 1 << 38}}
				b.realClock()
				if _, err := w.Mkdir(t.Context(), "Films/g.mkv", 0o755, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
			} else {
				b.mkdir("t1", "Films/g.mkv")
			}
			b.remove("t1", "Films/h.mkv")
			// As the daemon runs them, then a whole pass with nothing left to do.
			restsAsTheDaemon(t, b)
			b.holdsEverywhere("Films/h.mkv", want, 2)
			if st, err := os.Stat(filepath.Join(b.dirs["t1"], "media", "Films/g.mkv")); err != nil || !st.IsDir() {
				t.Errorf("the folder at the old name on t1 is gone: %v", err)
			}
			if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = 'Films/h.mkv' AND c.old_lpath IS NOT NULL"); n != 0 {
				t.Errorf("%d copies of Films/h.mkv still wait for a rename: %s", n, b.filesLine())
			}
		})
	}
}

// On one disk, a copy moved directly onto the name of another file, which another disk moved a third file onto, and
// which that file holds by the passes since; then the other disk renames the first file elsewhere, and a new file is put
// at its old name on the first disk: the walk finds the first file's copy at the name the third holds. The file the
// two moves landed on was on those two disks alone: the user's moves took it, as they would without Atoll. Its rename waits
// for its file's decision, as a source does, and runs nothing at its old name, which holds another file (specs.md
// §13.4, §15.12; conformance/models/README.md, flaw 147, the maintainer's remedy, 2026-12-20, "wait"). Before, the
// rename read its old name at each pass and ended changed there, for good.
func TestARenameWaitsForACopyTheWalkFoundElsewhere(t *testing.T) {
	b := renameSourcePool(t, map[string]string{"Films/a.mkv": "film a", "Films/b.mkv": "film b", "Films/f.mkv": "film f"})
	b.rename("t1", "Films/a.mkv", "Films/f.mkv")
	b.rename("t3", "Films/b.mkv", "Films/f.mkv")
	b.passesLater(2)
	b.rename("t3", "Films/a.mkv", "Films/b.mkv")
	b.write("t1", "Films/a.mkv", "a new film at a")
	b.passesLater(5)
	out := b.passesLater(1)
	for _, r := range renamesOf(out, "t1") {
		if strings.HasSuffix(r, " changed") {
			t.Errorf("the last pass still reads a rename's old name on t1: %s; %s", r, b.filesLine())
		}
	}
	for _, text := range []string{"film a", "film b", "a new film at a"} {
		if !b.holdsSomewhere(text) {
			t.Errorf("%q is on no disk: %s", text, b.filesLine())
		}
	}
}

// On one disk, a copy moved directly onto another file's name; then, before a pass follows that move, another disk moves
// the same file elsewhere, a third disk moves a second file onto the name the first copy took, and a third file takes
// the second's name: the passes follow those last moves. The walk finds the first copy at the name the second file
// holds by then, and its own file's name free on its disk: its rename goes from there, which frees that name for the
// second file's copy, and the second's name for the third's (specs.md §15.12; conformance/models/README.md, flaw 161,
// the maintainer's remedy, 2026-12-22, "from where it is"). Before, it waited there, as a copy found at a third name
// does (flaw 147), and the two renames it held ended path-taken at each pass, for good: the disk kept the three files
// at shifted names (the random test of the passes, seed 121013; in v0.1.1 too).
func TestARenameGoesFromWhereTheWalkFoundItsCopy(t *testing.T) {
	for _, form := range []string{"overwrite", "free"} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(form+"/"+direct, func(t *testing.T) {
				const fh, ag, ah, bh, bg = "Films/h.mkv", "Shows/A/g.mkv", "Shows/A/h.mkv", "Shows/B/h.mkv", "Shows/B/g.mkv"
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				for _, id := range []string{"t1", "t2", "t3"} {
					for i := range 8 {
						b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
					}
					b.write(id, fh, "film F")
					b.write(id, ag, "film G")
					if form == "overwrite" {
						b.write(id, ah, "film H")
					}
				}
				b.write("t1", bh, "film B")
				b.write("t2", bh, "film B")
				b.scan(true)
				b.passesLater(2)
				b.rename("t2", ag, ah)
				if form == "overwrite" {
					b.passesLater(2)
				}
				b.rename("t1", ag, bg)
				b.rename("t3", fh, ah)
				b.rename("t1", bh, fh)
				restsAsTheDaemon(t, b)
				for _, id := range []string{"t1", "t2", "t3"} {
					for name, wrong := range map[string]string{fh: "film F", ah: "film G", bh: "film B", ag: "film G"} {
						if got := b.readMedia(id, name); got == wrong {
							t.Errorf("%s still holds %q at %s: %s", id, got, name, b.filesLine())
						}
					}
				}
				for _, text := range []string{"film F", "film G", "film B"} {
					if !b.holdsSomewhere(text) {
						t.Errorf("%q is on no disk: %s", text, b.filesLine())
					}
				}
			})
		}
	}
}

// holdsSomewhere says that a disk holds a text at some name under its root, or in its trash.
func (b *bench) holdsSomewhere(text string) bool {
	b.t.Helper()
	found := false
	for _, id := range []string{"t1", "t2", "t3"} {
		_ = filepath.WalkDir(b.dirs[id], func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || found {
				return nil //nolint:nilerr // a name that cannot be read holds nothing to find
			}
			if data, err := os.ReadFile(path); err == nil && string(data) == text {
				found = true
			}
			return nil
		})
	}
	return found
}
