package jobs

import "testing"

func TestAFolderPutAtTheOldNameSinceIsNotTheJobs(t *testing.T) {
	b := newBenchWith(t, oneReplica, "t1", "t2")
	b.write("t1", "A/h.mkv", "the film of A")
	b.write("t1", "B/h.mkv", "the longer film of B")
	b.write("t2", "Z/k.mkv", "k")
	b.scan(true)
	b.passesLater(3)
	b.gone[b.dirs["t1"]] = true
	b.passesLater(1)
	b.rename("t2", "A", "C")
	b.passesLater(2)
	b.rename("t1", "A", "X")
	b.rename("t1", "B", "A")
	b.rename("t1", "X", "B")
	delete(b.gone, b.dirs["t1"])
	b.passesLater(4)
	b.wantOnEach(b.ids(), map[string]string{"A/h.mkv": "the longer film of B", "B/h.mkv": "the film of A", "C/h.mkv": "absent"})
	if n := b.count("SELECT count(*) FROM jobs"); n != 0 {
		t.Errorf("%d jobs are left", n)
	}
}
