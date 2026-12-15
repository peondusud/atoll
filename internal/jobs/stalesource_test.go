package jobs

import "testing"

// A stale copy whose overwrite waits, while its disk cannot be written to, stays once its file has no copy left to
// refresh it from: the copy that was current is found corrupt meanwhile, as a scrub records it. The stale copy is then
// what is left of that version, and its overwrite is canceled, in a dry run as in a real pass (specs.md §15.4, §16).
func TestAStaleCopyStaysOnceNothingIsLeftToRefreshItFrom(t *testing.T) {
	for _, apply := range []bool{false, true} {
		b := pool(t)
		b.ro[b.dirs["t2"]] = true
		b.awayWhileModified()
		if got := b.staleState(); got != "t1 ok, t2 stale | t2 overwritten queued" {
			t.Fatalf("before: %s", got)
		}
		b.exec("UPDATE copies SET state = 'corrupt' WHERE disk_id = 't1'")
		b.ro[b.dirs["t2"]] = false
		out := b.dryPass()
		if apply {
			out = b.pass()
		}
		for _, op := range trashesOf(out) {
			if op.Disk == "t2" && op.Outcome != OutcomeCanceled {
				t.Errorf("applied %v: %+v, want the overwrite canceled", apply, op)
			}
		}
		if got := b.read("t2", "a"); got != "x" {
			t.Errorf("applied %v: t2 holds %q, want its stale copy kept", apply, got)
		}
	}
}
