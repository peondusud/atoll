package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// A file whose copy on one disk a user replaced directly by a symbolic link, its other copy then on a disk never read
// again: the replica the plan wants made from that copy, its only source left, finds no regular file there, and the
// copy, found nowhere else on its disk, leaves that disk's catalog; no deletion is taken anywhere, the link stays, and
// nothing is tried again (specs.md §14.2, §15.4; conformance/models/README.md, observation 36, the maintainer's remedy of
// 2026-12-21, "gone from the disk", as for flaw 146). Before, the replica ended changed at each pass, for good; found by
// the random test of the passes, seed 61305. While another source holds the file, the copy so replaced is only
// reported, and still counts (§15.4's limit).
func TestACopyReplacedByALinkThatIsTheLastSourceLeavesItsDisk(t *testing.T) {
	const ah = "Shows/A/h.mkv"
	for _, how := range []string{"retired", "failed", "there"} {
		t.Run(how, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
			}
			b.write("t1", ah, "film h")
			b.write("t3", ah, "film h")
			b.scan(true)
			b.passesLater(2)
			pastTick()
			link := filepath.Join(b.dirs["t3"], "media", ah)
			if err := os.Symlink("nowhere", link+".save"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(link+".save", link); err != nil {
				t.Fatal(err)
			}
			pastTick()
			var lost []string
			if how != "there" {
				b.neverReadAgain(how, "t1")
				lost = []string{"t1"}
			}
			restsAsTheDaemon(t, b, lost...)
			if target, err := os.Readlink(link); err != nil || target != "nowhere" {
				t.Errorf("the link on t3 is %q, %v", target, err)
			}
			held := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.disk_id = 't3'", ah)
			if want := map[bool]int{true: 1, false: 0}[how == "there"]; held != want {
				t.Errorf("t3 holds %d copies of %s in the catalog, want %d: %s", held, ah, want, b.filesLine())
			}
		})
	}
}
