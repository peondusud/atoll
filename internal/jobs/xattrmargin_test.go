package jobs

import (
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/view/writer"
)

// xattrPool3 is xattrPool on three disks, a.mkv on each, the view presenting it from t1 or t2.
func xattrPool3(t *testing.T, more string) (b *bench, w *writer.Writer, disk, other string) {
	t.Helper()
	b = newBenchWith(t, "[defaults]\nsettle = \"0s\"\n"+more, "t1", "t2", "t3")
	b.now = time.Now().UnixNano()
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "Films/a.mkv", "a film")
	}
	_ = b.xattrsOf("t1", "media/Films/a.mkv")
	b.scan(true)
	w = b.viewOf()
	n, err := w.Tree().Lookup(t.Context(), "Films/a.mkv")
	if err != nil || n == nil || n.Disk == "t3" {
		t.Fatalf("the file presents %+v, %v", n, err)
	}
	return b, w, n.Disk, map[string]string{"t1": "t2", "t2": "t1"}[n.Disk]
}

// No attribute crosses between the copies of a file in conflict: nothing says which version each holds (specs.md
// §15.7, §21.2).
func TestNoAttributeCrossesInAConflict(t *testing.T) {
	b, w, _, other := xattrPool(t, "")
	b.exec("UPDATE files SET state = 'conflict'")
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	out := b.pass()
	if got := xattrOutcomes(out.Operations); len(got) != 0 {
		t.Errorf("operations xattr %q", got)
	}
	if got := b.xattrsOf(other, "media/Films/a.mkv"); len(got) != 0 {
		t.Errorf("the other copy took %v", got)
	}
}

// An attribute reaches a surplus copy, which holds the file all the same, never a stale one, which holds another
// version (specs.md §21.2).
func TestAnAttributeReachesASurplusCopyNeverAStaleOne(t *testing.T) {
	b, w, _, other := xattrPool3(t, "")
	b.exec("UPDATE copies SET created_by = 'atoll' WHERE disk_id = 't3'")
	b.pass()
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't3'"); got != "surplus" {
		t.Fatalf("the copy on t3 is %s", got)
	}
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	got := xattrOutcomes(b.pass().Operations)
	slices.Sort(got)
	if want := []string{other + ":applied", "t3:applied"}; !slices.Equal(got, want) {
		t.Errorf("surplus: operations xattr %q, want %q", got, want)
	}

	b, w, _, other = xattrPool3(t, "")
	b.exec("UPDATE copies SET state = 'stale' WHERE disk_id = 't3'")
	b.ro[b.dirs["t3"]] = true
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	if got := xattrOutcomes(b.pass().Operations); !slices.Equal(got, []string{other + ":applied"}) {
		t.Errorf("stale: operations xattr %q", got)
	}
}

// An attribute is given past an operation of the view of another kind that comes before it (specs.md §21.2).
func TestAnAttributeIsGivenPastAnotherOperationOfTheView(t *testing.T) {
	b, w, _, other := xattrPool(t, "")
	b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, file_key, state, at_ns) VALUES ('write', 't1', CAST('Films/b.mkv' AS BLOB), 0, '', 'done', ?)", b.now)
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	if got := xattrOutcomes(b.pass().Operations); !slices.Equal(got, []string{other + ":applied"}) {
		t.Errorf("operations xattr %q", got)
	}
}
