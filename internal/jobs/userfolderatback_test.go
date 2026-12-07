package jobs

import (
	"syscall"
	"testing"
	"time"
)

// Why flaw 55's remedy, "born-before", is kept out of the code (conformance/models/README.md, flaw 55, to confirm by
// the maintainer): a user's folder at Shows/E on t2, Shows/D/x.mkv on t1 and t2. The view fails to remove Shows/E on
// t2, the disk lost at its turn, and renames Shows/D to Shows/E and back while t2 misses both. Back, t2 holds its
// folder at Shows/D and the user's at Shows/E, the rename back's old name, born before the renames. Read as an undoing,
// as the code does, the two renames are taken in and the view presents both folders; read as no undoing, born before,
// neither was ever taken in, and the view laid them over the user's folder, which it never presented again.
func TestAUsersFolderAtARenameBacksOldNameOnADiskThatMissedBothRenamesIsPresented(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.realClock()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.mkdir("t2", "Shows/E")
	b.scan(true)
	b.now += 60_000_000_000
	time.Sleep(2 * time.Millisecond)
	b.realClock()
	w := b.viewOf()
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rmdir" && name == "E" {
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rmdir(t.Context(), "Shows/E", viewer); err == nil {
		t.Fatal("the removal of Shows/E went through on a disk lost")
	}
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}
	for _, names := range [][2]string{{"Shows/D", "Shows/E"}, {"Shows/E", "Shows/D"}} {
		if err := w.Rename(t.Context(), names[0], names[1], false, viewer); err != nil {
			t.Fatal(err)
		}
	}
	b.fail[b.dirs["t2"]] = nil
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/E") {
		t.Fatalf("the disks do not hold what the view left: %+v", b.openViewOps())
	}
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(8)
	if got := b.filesOf(); got != "Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/x.mkv", got)
	}
	for _, path := range []string{"Shows/D/x.mkv", "Shows/E"} {
		if n, err := b.viewOf().Tree().Lookup(t.Context(), path); err != nil || n == nil {
			t.Errorf("the view presents nothing at %s (%v)", path, err)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}
