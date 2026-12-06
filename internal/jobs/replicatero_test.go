package jobs

import "testing"

// A disk the run finds mounted read-only when a copy to it first opens it, as its filesystem remounted it so after an
// error, takes no copy: that copy waits, unavailable, as those after it to that disk do, and nothing is journaled or
// written there (specs.md §10, §14.2; the observation of 2026-12-04 found by the tests of replicate.go's mutants, the
// maintainer's remedy of 2026-12-05: check again that the target can be written to once handles opened it). Before,
// that first copy was journaled and went on until the filesystem refused its first write, io-error.
func TestACopyToADiskFoundReadOnlyAsItOpensItWaits(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.tagged(map[string]string{"t2": "x", "t3": "y"}, [][2]string{{"0", "y"}, {"b", "x"}, {"c", "x"}})
	b.write("t1", "0", "content 0")
	b.write("t1", "b", "content b")
	b.write("t1", "c", "content c")
	b.scan(false)
	// t2 turns read-only while the run copies 0 to t3, before any copy opens it.
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "read" && name == "0" {
			b.ro[b.dirs["t2"]] = true
		}
		return nil
	}
	items, err := b.replicateErr("", ReplicateOptions{Now: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"0": OutcomeReplicated, "b": OutcomeUnavailable, "c": OutcomeUnavailable}
	if len(items) != len(want) {
		t.Fatalf("%+v", items)
	}
	for _, i := range items {
		if want[i.Path] != i.Outcome {
			t.Errorf("%s: %s, not %s", i.Path, i.Outcome, want[i.Path])
		}
	}
	if got := b.count("SELECT count(*) FROM ops WHERE kind = 'create' AND CAST(path AS TEXT) IN ('b', 'c')"); got != 0 {
		t.Errorf("%d copies to t2 journaled", got)
	}
	for _, path := range []string{"b", "c"} {
		if b.exists("t2", "media/"+path) {
			t.Errorf("%s was written to t2", path)
		}
	}
}
