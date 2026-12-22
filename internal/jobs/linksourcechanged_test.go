package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// A file whose copy on one disk is now a symbolic link the view made at its name, the copy overwritten and deleted there
// directly before, and whose copy on another disk a user replaced directly by another file: the replica the plan wants
// made from the link finds no regular file there, and no other copy is as its row says. The copy so replaced leaves its
// disk's catalog, the change found on the other disk becomes the file's version, and its replica is made (specs.md
// §14.2, §15.4; conformance/models/README.md, flaw 158, the maintainer's remedy of 2026-12-22, "as observation 36").
// Before, the copy that changed there still counted as another source, and the replica ended changed at each pass, for
// good, the file a copy short; found by the random test of the passes, seed 105083, in v0.1.1 too.
func TestACopyReplacedByALinkLeavesItsDiskWhenTheOtherCopiesChanged(t *testing.T) {
	const fh, ag = "Films/h.mkv", "Shows/A/g.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
		b.write(id, fh, "film h")
	}
	b.write("t3", ag, "film g")
	b.scan(true)
	b.passesLater(2)
	// On t3, the film g moved onto h's name, then removed there.
	b.rename("t3", ag, fh)
	b.remove("t3", fh)
	b.passesLater(1)
	// Through the view, a save at h's name, which lands on t3.
	b.spaces = map[string][2]int64{}
	for _, id := range b.ids() {
		b.spaces[b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
	}
	b.spaces[b.dirs["t3"]] = [2]int64{1 << 41, 1 << 40}
	b.realClock()
	w := b.gatedView()
	f, _, err := w.Create(t.Context(), fh+".save", 0o644, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("saved h"), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	pastTick()
	b.realClock()
	if err := w.Rename(t.Context(), fh+".save", fh, false, viewer); err != nil {
		t.Fatal(err)
	}
	// On t2, g's copy moved onto h's name directly; then, through the view, the save renamed onto g, and a link made at
	// h's name.
	b.rename("t2", ag, fh)
	if err := b.gatedView().Rename(t.Context(), fh, ag, false, viewer); err != nil {
		t.Fatal(err)
	}
	if _, err := b.gatedView().Symlink(t.Context(), fh, "nowhere", viewer); err != nil {
		t.Fatal(err)
	}
	restsAsTheDaemon(t, b)
	if target, err := os.Readlink(filepath.Join(b.dirs["t3"], "media", fh)); err != nil || target != "nowhere" {
		t.Errorf("the link on t3 is %q, %v", target, err)
	}
	if held := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.disk_id = 't3'", fh); held != 0 {
		t.Errorf("t3 holds %d copies of %s in the catalog: %s", held, fh, b.filesLine())
	}
	for _, id := range []string{"t1", "t2"} {
		if got := b.readMedia(id, fh); got != "film g" {
			t.Errorf("%s holds %q at %s, want t2's change, %q", id, got, fh, "film g")
		}
	}
	for _, id := range b.ids() {
		if got := b.readMedia(id, ag); got != "saved h" {
			t.Errorf("%s holds %q at %s, want the save", id, got, ag)
		}
	}
}
