package jobs

import (
	"slices"
	"syscall"
	"testing"
)

// onCache gives the cache pool with files on the cache and on both data disks, read whole, each to leave the cache in
// this pass.
func onCache(t *testing.T, names ...string) *bench {
	t.Helper()
	b := cacheBench(t, "[cache]\nenabled = true\nmin_age = \"0s\"\n"+windowOpen)
	for _, name := range names {
		for _, id := range []string{"c", "t1", "t2"} {
			b.write(id, name, "x"+name)
		}
	}
	b.scan(true)
	return b
}

// viewWrote records an operation of the view at a path of the cache, a write no pass has taken in.
func (b *bench) viewWrote(path string) {
	b.t.Helper()
	b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, file_key, state, at_ns) VALUES ('write', 'c', CAST(? AS BLOB), 0, '', 'done', ?)", path, b.now)
}

// A pass transfers each file that leaves the cache, and a dry run lists each, past one that waits for the view's
// operation (specs.md §19).
func TestEachFileThatLeavesTheCacheIsTransferred(t *testing.T) {
	b := onCache(t, "a.mkv", "b.mkv", "c.mkv")
	b.viewWrote("a.mkv")
	dry, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, op := range dry.Operations {
		if op.Kind == KindTransfer {
			listed = append(listed, op.Path+":"+op.Outcome)
		}
	}
	if want := []string{"b.mkv:" + OutcomeToTransfer, "c.mkv:" + OutcomeToTransfer}; !slices.Equal(listed, want) {
		t.Errorf("a dry run lists %q, want %q", listed, want)
	}
	out := b.pass()
	for _, path := range []string{"b.mkv", "c.mkv"} {
		if got := outcomeOf(out, KindTransfer, path); got != OutcomeTransferred || b.exists("c", "media/"+path) {
			t.Errorf("%s: %q", path, got)
		}
	}
	if got := outcomeOf(out, KindTransfer, "a.mkv"); got != "" {
		t.Errorf("a.mkv: %q, before its operation was taken in", got)
	}
}

// On battery no file leaves the cache, and each is counted waiting, one the view's operation holds as well, which is due
// a debounce on (specs.md §19, §20).
func TestOnBatteryEachTransferIsCountedWaiting(t *testing.T) {
	b := onCache(t, "a.mkv", "b.mkv")
	b.viewWrote("b.mkv")
	out := b.passPowered(func() bool { return true })
	if got := outcomeOf(out, KindTransfer, "a.mkv"); got != "" || !b.exists("c", "media/a.mkv") {
		t.Fatalf("a.mkv on battery: %q", got)
	}
	if out.Waiting != 2 || !out.NextDue.Valid {
		t.Errorf("waiting %d, next due %v", out.Waiting, out.NextDue)
	}
}

// A transfer the view's operation holds, one that came since the pass read them, waits: it is counted, due a debounce
// on, and the transfers after it go on (specs.md §19; flaw 10 of the TLA+ models).
func TestATransferAViewOperationHoldsSinceWaits(t *testing.T) {
	b := onCache(t, "a.mkv", "b.mkv", "c.mkv")
	armed := true
	b.at["journaled"] = func() {
		if armed {
			armed = false
			b.viewWrote("b.mkv")
		}
	}
	out := b.pass()
	if got := outcomeOf(out, KindTransfer, "a.mkv"); got != OutcomeTransferred {
		t.Fatalf("a.mkv: %q", got)
	}
	if got := outcomeOf(out, KindTransfer, "b.mkv"); got != "" || !b.exists("c", "media/b.mkv") {
		t.Errorf("b.mkv: %q", got)
	}
	if got := outcomeOf(out, KindTransfer, "c.mkv"); got != OutcomeTransferred {
		t.Errorf("c.mkv: %q", got)
	}
	if out.Waiting != 1 || !out.NextDue.Valid || out.NextDue.Int64 <= b.now {
		t.Errorf("waiting %d, next due %v, now %d", out.Waiting, out.NextDue, b.now)
	}
}

// A file whose path changed since the pass listed its transfer is left on the cache, its copy there still the user's:
// the transfer is changed (specs.md §19).
func TestATransferOfAFileRenamedSinceIsChanged(t *testing.T) {
	b := onCache(t, "a.mkv", "b.mkv")
	armed := true
	b.at["journaled"] = func() {
		if armed {
			armed = false
			b.exec("UPDATE files SET lpath = CAST('z.mkv' AS BLOB) WHERE lpath = CAST('b.mkv' AS BLOB)")
		}
	}
	out := b.pass()
	if got := outcomeOf(out, KindTransfer, "b.mkv"); got != "changed" {
		t.Fatalf("b.mkv: %q (%+v)", got, out.Operations)
	}
	if !b.exists("c", "media/b.mkv") {
		t.Error("b.mkv left the cache")
	}
	if got := b.holders("z.mkv"); !slices.Contains(splitHolders(got), "c:user:ok") {
		t.Errorf("copies %q: the cache's is no longer the user's", got)
	}
}

func splitHolders(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ' ' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// A dry run lists each copy a pass would make (specs.md §15.12).
func TestADryRunListsEachCopy(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t1", "b", "y")
	b.scan(false)
	b.now += settleNS
	out, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, op := range out.Operations {
		if op.Kind == KindReplicate {
			listed = append(listed, op.Path+">"+op.Disk+":"+op.Outcome)
		}
	}
	slices.Sort(listed)
	if want := []string{"a>t2:" + OutcomeToReplicate, "b>t2:" + OutcomeToReplicate}; !slices.Equal(listed, want) {
		t.Errorf("%q, want %q", listed, want)
	}
}

// A transfer whose purge a look at the data disks undoes, its copy left in the cache's trash, works its file out again
// in the same pass: the file's original is on a data disk, not the copy that left (specs.md §7, §19).
func TestATransferWhosePurgeIsUndoneWorksItsFileOutAgain(t *testing.T) {
	b := onCache(t, "a.mkv")
	if got := b.text("SELECT original_disk FROM files"); got != "c" {
		t.Fatalf("the original is on %s", got)
	}
	// Once the copy on the cache went to its trash, the copy on t1 is no longer found at its name.
	sent := false
	b.fail[b.dirs["c"]] = func(call, _ string) error {
		sent = sent || call == "rename"
		return nil
	}
	b.fail[b.dirs["t1"]] = func(_, name string) error {
		if sent && name == "a.mkv" {
			return syscall.ENOENT
		}
		return nil
	}
	out := b.pass()
	if got := outcomeOf(out, KindTransfer, "a.mkv"); got != "changed" {
		t.Fatalf("the transfer: %q", got)
	}
	if got := b.text("SELECT original_disk FROM files"); got != "t1" {
		t.Errorf("the original is on %s", got)
	}
}
