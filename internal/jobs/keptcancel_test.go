package jobs

import (
	"context"
	"errors"
	"testing"
)

// A copy that resumes its part re-reads it chunk by chunk against the hashes recorded; cancelled during that re-read,
// as when the daemon stops, it stops at the next chunk rather than reading the whole part first, as every long loop
// can be cancelled. Its part stays for the next run to resume, which ends the copy.
func TestAResumedPartsReReadStopsOnceCancelled(t *testing.T) {
	b, content := copyPool(t)
	b.replicateStopping("a", "copied")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rereads := 0
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "readback" {
			rereads++
			cancel()
		}
		return nil
	}
	_, err := Replicate(ctx, b.db, b.config, b, ReplicateOptions{Path: "a", Now: true}, func(*ReplicateItem) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("the copy cancelled: %v", err)
	}
	if rereads != 1 {
		t.Errorf("the part was read %d times once cancelled at its first chunk", rereads)
	}
	delete(b.fail, b.dirs["t2"])
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	if got := b.read("t2", "a"); got != string(content) {
		t.Errorf("the copy holds %d bytes, want the source's %d", len(got), len(content))
	}
}
