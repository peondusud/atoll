package jobs

import (
	"fmt"
	"syscall"
	"testing"
)

// A folder renamed through the view whose rename failed on one of its disks, then a file of it saved through the view at
// its new name: the pass that takes the save in frees what held the rename back on the disk that missed it, and asks
// for the next pass at once, which makes it there (specs.md §15.12, §21.2; conformance/models/README.md, flaw 151, the
// maintainer's remedy of 2026-12-21, "rename at once"). Before, that rename's job went, held by the operations of the
// view below the new name that the pass had not taken in yet, and the passes came to rest: the disk kept the folder at
// its old name, empty, which mergerfs presented, until the next whole pass, the rescan; found by the random test of the
// passes, seed 73580.
func TestAFolderRenameTheViewMissedOnADiskIsMadeThereAtOnce(t *testing.T) {
	const ah, ch = "Shows/A/h.mkv", "Shows/C/h.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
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
	b.fail = map[string]func(call, name string) error{b.dirs["t3"]: func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}}
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail = map[string]func(call, name string) error{}
	if got := b.readMedia("t3", ah); got != "film h" {
		t.Fatalf("t3 holds %q at %s: the rename did not fail there", got, ah)
	}
	pastTick()
	saveWithout(t, b, "", "t2", ch, "saved 1")
	pastTick()
	restsAsTheDaemon(t, b)
	for _, id := range b.ids() {
		if b.exists(id, "media/Shows/A") {
			t.Errorf("%s still holds the folder at its old name: %s", id, b.filesLine())
		}
	}
	if got := b.readMedia("t2", ch); got != "saved 1" {
		t.Errorf("t2 holds %q at %s: %s", got, ch, b.filesLine())
	}
}
