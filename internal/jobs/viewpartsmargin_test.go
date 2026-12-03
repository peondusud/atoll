package jobs

import (
	"strings"
	"testing"
)

// A pass says in its log that copies written in parallel go on as replicas only when it adopted one (specs.md §12.3).
func TestAPassLogsOnlyThePartsItAdopts(t *testing.T) {
	b, w := parallelPool(t, "")
	if logged := logsOf(func() { b.pass() }); strings.Contains(logged, "go on as replicas") {
		t.Errorf("with no part:\n%s", logged)
	}
	writeThroughView(b, w, "new.mkv", "a new film")
	if logged := logsOf(func() { b.pass() }); !strings.Contains(logged, "go on as replicas") {
		t.Errorf("with a part:\n%s", logged)
	}
}

// parted gives two files written in parallel through the view, then replication of no replica, so that no job takes
// their parts.
func parted(t *testing.T) *bench {
	t.Helper()
	b, w := parallelPool(t, "")
	writeThroughView(b, w, "a.mkv", "a film")
	writeThroughView(b, w, "b.mkv", "another film")
	if got := b.parts("t2"); len(got) != 2 {
		t.Fatalf("tmp/ of t2 holds %v", got)
	}
	b.reconfigure("[defaults]\nmode = \"immediate\"\nreplicas = 0\n")
	return b
}

// A pass drops every part no job takes, not only the first (specs.md §12.3, §21.2).
func TestAPassDropsEveryPartNoJobTakes(t *testing.T) {
	b := parted(t)
	b.pass()
	if got := b.parts("t2"); len(got) != 0 {
		t.Errorf("tmp/ of t2 holds %v", got)
	}
}

// A part on a disk this pass may not write to waits there, dropped by a pass that may (specs.md §10, §21.2).
func TestAPartOnADiskThatMayNotBeWrittenWaits(t *testing.T) {
	b := parted(t)
	b.ro[b.dirs["t2"]] = true
	b.pass()
	if got := b.parts("t2"); len(got) != 2 {
		t.Errorf("tmp/ of t2 holds %v", got)
	}
	if got := b.count("SELECT count(*) FROM view_ops WHERE kind = 'part' AND taken_ns IS NULL"); got != 2 {
		t.Errorf("%d parts open", got)
	}
}

// A pass goes past a part on a disk it may not write to, to a part after it on another, which it drops (specs.md §10,
// §21.2).
func TestAPassGoesPastAPartThatWaits(t *testing.T) {
	b, w := parallelPool(t, "")
	writeThroughView(b, w, "a.mkv", "a film")
	// t1 now has the less room: the next file is made on t2, its part on t1.
	b.spaces[b.dirs["t1"]] = [2]int64{1 << 30, 1 << 27}
	writeThroughView(b, w, "b.mkv", "another film")
	if len(b.parts("t1")) != 1 || len(b.parts("t2")) != 1 {
		t.Fatalf("tmp/ of t1 holds %v, of t2 %v", b.parts("t1"), b.parts("t2"))
	}
	b.reconfigure("[defaults]\nmode = \"immediate\"\nreplicas = 0\n")
	b.ro[b.dirs["t2"]] = true
	b.pass()
	if got := b.parts("t1"); len(got) != 0 {
		t.Errorf("tmp/ of t1 holds %v", got)
	}
	if got := b.parts("t2"); len(got) != 1 {
		t.Errorf("tmp/ of t2 holds %v", got)
	}
}
