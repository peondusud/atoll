package jobs

import (
	"testing"
)

// A copy whose source this run lost opens nothing (handles; specs.md §10, §15.13): t1's head cannot be read past the
// page cache, so the first copy, to t2, opens t2, then finds t1 lost; the second, to t3, opens neither, as t3, which it
// would confirm and wake, holds nothing it could do. Both say the disk is unavailable.
func TestACopyFromASourceLostOpensNoTarget(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.write("t1", "a", "content")
	b.write("t1", "b", "other content")
	b.scan(false)
	b.unread[b.dirs["t1"]] = true
	items, _ := b.replicate("", ReplicateOptions{Now: true})
	if len(items) != 2 || items[0].Disk != "t2" || items[1].Disk != "t3" || items[0].Outcome != OutcomeUnavailable || items[1].Outcome != OutcomeUnavailable {
		t.Fatalf("items %+v", items)
	}
	// Each read once by the run's check at its start; t2 once more, as the first copy opened it.
	if t2, t3 := b.pastCache[b.dirs["t2"]], b.pastCache[b.dirs["t3"]]; t3 >= t2 {
		t.Errorf("t3's head read %d times past the page cache, t2's %d", t3, t2)
	}
}
