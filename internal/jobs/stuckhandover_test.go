package jobs

import (
	"reflect"
	"testing"
)

// A file moved out of a folder onto another file's name, a file another copy of which changed, is decided a deletion,
// its moved copy staying at that name, which it cannot leave (noteStuck): a rename of the folder it left, on its disk,
// does not wait for it, and its entry follows the rename in that very pass (cannotLeave; specs.md §15.12).
func TestAFolderRenamedPastACopyHandedOverIsTakenInAtOnce(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/m.mkv", "film m")
		b.write(id, "Films/h.mkv", "film h")
	}
	b.scan(true)
	b.rename("t1", "Shows/D/m.mkv", "Films/h.mkv")
	b.rename("t1", "Shows/D", "Shows/E")
	b.write("t2", "Films/h.mkv", "film h, edited")
	b.pass()
	b.now += settleNS + 60_000_000_000
	out := b.pass()
	if want := []Decision{{Path: "Shows/D/m.mkv", Kind: "deleted"}}; !reflect.DeepEqual(out.Decisions, want) {
		t.Fatalf("decisions %+v, want %+v", out.Decisions, want)
	}
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM entries WHERE disk_id = 't1' ORDER BY lpath"); got != "Films Shows Shows/E" {
		t.Errorf("t1's entries are %q, want the folder's at its new name, Films Shows Shows/E", got)
	}
}
