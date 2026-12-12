package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/trash"
)

// A run whose context is canceled as it reads the queue starts no copy (runAll; specs.md §14): it opens neither disk
// of the first copy, which would confirm the disk and wake it.
func TestARunCanceledAsItReadsTheQueueOpensNoDisk(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.scan(false)
	b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) VALUES ('replicate', ?, 't1', 't2', 'queued')", b.fileID("a"))
	session, err := trash.Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	r := &replicator{db: b.db, config: b.config, machine: b, session: session, now: b.now, sum: &ReplicateSummary{Applied: true}}
	if err := r.positions(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := map[string]int{"t1": b.pastCache[b.dirs["t1"]], "t2": b.pastCache[b.dirs["t2"]]}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := catalog.NewDueReader(b.db, b.now)
	next := func(ctx context.Context) ([]catalog.ReplicateJob, error) {
		page, err := reader.Next(ctx)
		cancel()
		return page, err
	}
	err = r.runAll(ctx, next, func(*catalog.ReplicateJob) bool { return false }, func(job *catalog.ReplicateJob, _ string) error {
		t.Errorf("%s given", job.Path)
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("the run ends with %v", err)
	}
	for _, id := range []string{"t1", "t2"} {
		if n := b.pastCache[b.dirs[id]] - before[id]; n != 0 {
			t.Errorf("%s opened %d times", id, n)
		}
	}
}

// How far past the first copy not over a run looks for one that may start (runAll; specs.md §26): copyWindow copies,
// that one included. h, from t1 to t2, each an HDD that takes one copy at a time, reads slowly; the copyWindow-1 copies
// queued after it wait for t1, and x, from t3 to t4, queued after those, is past the window: it does not start while h
// runs, though its disks are free.
func TestACopyPastTheWindowWaitsForTheFirst(t *testing.T) {
	t.Parallel()
	p := newParallel(t, ssdAtOnce, map[string]string{"t1": "hdd", "t2": "hdd", "t3": "ssd", "t4": "ssd"}, "t1", "t2", "t3", "t4")
	p.write("t1", "h", "the first copy")
	p.write("t3", "x", "the copy past the window")
	p.scan(false)
	p.exec(`INSERT INTO files(lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		SELECT CAST(printf('W/w%04d', i) AS BLOB), 1, 0, 1, 'immediate', 'pending', 0, 0 FROM n`, copyWindow-1)
	p.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, priority) VALUES ('replicate', ?, 't1', 't2', 'queued', 2)", p.fileID("h"))
	p.exec(`INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, priority)
		SELECT 'replicate', id, 't1', 't2', 'queued', 1 FROM files WHERE lpath >= CAST('W/' AS BLOB) AND lpath < CAST('W0' AS BLOB)`)
	p.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, priority) VALUES ('replicate', ?, 't3', 't4', 'queued', 0)", p.fileID("x"))
	session, err := trash.Open(t.Context(), p.db, p.config, p, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	r := &replicator{db: p.db, config: p.config, machine: p, session: session, now: p.now, sum: &ReplicateSummary{Applied: true}}
	if err := r.positions(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	p.fault("t3", func(call, name string) error {
		if call == "read" && name == "x" {
			select {
			case <-started:
			default:
				close(started)
			}
		}
		return nil
	})
	// h waits a second for x to start, then the run is stopped.
	var past bool
	p.fault("t1", func(call, name string) error {
		if call == "read" && name == "h" {
			select {
			case <-started:
				past = true
			case <-time.After(time.Second):
			}
			cancel()
		}
		return nil
	})
	reader := catalog.NewDueReader(p.db, p.now)
	if err := r.runAll(ctx, reader.Next, func(*catalog.ReplicateJob) bool { return false }, func(*catalog.ReplicateJob, string) error {
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Errorf("the run ends with %v", err)
	}
	if past {
		t.Error("x started while h ran")
	}
}

// No more than copiesAtOnce copies run at once when the copy that ends frees the disks of two that wait (runAll;
// specs.md §14, §26): x, from t3 to t4, each an HDD that takes one copy at a time, ends while seven copies from t1 to t2,
// queued after a and b, hold their sources; a reads x's source, b writes to x's target. a starts, and holds its source
// too; b waits for one of the eight to end.
func TestTheCopiesACopyFreesStartNoMoreThanTheCap(t *testing.T) {
	t.Parallel()
	p := newParallel(t, "[replication]\nmax_parallel_per_ssd = 16\n",
		map[string]string{"t1": "ssd", "t2": "ssd", "t3": "hdd", "t4": "hdd", "t5": "ssd", "t6": "ssd"}, "t1", "t2", "t3", "t4", "t5", "t6")
	p.write("t3", "x", "the copy that ends")
	for i := range copiesAtOnce - 1 {
		p.write("t1", fmt.Sprintf("f%02d", i), fmt.Sprintf("filler %d", i))
	}
	p.write("t3", "a", "the copy from x's source")
	p.write("t6", "b", "the copy to x's target")
	p.scan(false)
	queue := func(path, src, dst string) {
		p.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) VALUES ('replicate', ?, ?, ?, 'queued')", p.fileID(path), src, dst)
	}
	// a and b wait in the window, behind x, as the seven copies after them start.
	queue("x", "t3", "t4")
	queue("a", "t3", "t5")
	queue("b", "t6", "t4")
	for i := range copiesAtOnce - 1 {
		queue(fmt.Sprintf("f%02d", i), "t1", "t2")
	}
	session, err := trash.Open(t.Context(), p.db, p.config, p, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	r := &replicator{db: p.db, config: p.config, machine: p, session: session, now: p.now, sum: &ReplicateSummary{Applied: true}}
	if err := r.positions(t.Context()); err != nil {
		t.Fatal(err)
	}
	release, started, bStarted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	once := func(c chan struct{}) {
		select {
		case <-c:
		default:
			close(c)
		}
	}
	p.fault("t1", func(call, name string) error {
		if call == "read" && strings.HasPrefix(name, "f") {
			<-release
		}
		return nil
	})
	p.fault("t3", func(call, name string) error {
		if call == "read" && name == "a" {
			once(started)
			<-release
		}
		return nil
	})
	p.fault("t6", func(call, name string) error {
		if call == "read" && name == "b" {
			once(bStarted)
		}
		return nil
	})
	done := make(chan error, 1)
	go func() {
		reader := catalog.NewDueReader(p.db, p.now)
		done <- r.runAll(t.Context(), reader.Next, func(*catalog.ReplicateJob) bool { return false }, func(*catalog.ReplicateJob, string) error {
			return nil
		})
	}()
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Error("a never started")
	}
	select {
	case <-bStarted:
		t.Errorf("b started beside %d copies", copiesAtOnce)
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// While as many copies run as may at once, the queue is read no further (runAll; specs.md §14): the copy after them is
// not in the window when one ends, so it cannot start before what that one says is given, and never starts when giving
// it stops the run. Read ahead, it was asked of, and started, right as the first ended.
func TestNoCopyIsReadAheadWhileAsManyRunAsMay(t *testing.T) {
	t.Parallel()
	p := newParallel(t, "[replication]\nmax_parallel_per_ssd = 16\n", map[string]string{"t1": "ssd", "t2": "ssd"}, "t1", "t2")
	p.write("t1", "h", "the copy that ends first")
	for i := range copiesAtOnce - 1 {
		p.write("t1", fmt.Sprintf("f%02d", i), fmt.Sprintf("filler %d", i))
	}
	p.write("t1", "z", "the copy after as many as may run")
	p.scan(false)
	queue := func(path string) {
		p.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) VALUES ('replicate', ?, 't1', 't2', 'queued')", p.fileID(path))
	}
	queue("h")
	for i := range copiesAtOnce - 1 {
		queue(fmt.Sprintf("f%02d", i))
	}
	queue("z")
	session, err := trash.Open(t.Context(), p.db, p.config, p, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	r := &replicator{db: p.db, config: p.config, machine: p, session: session, now: p.now, sum: &ReplicateSummary{Applied: true}}
	if err := r.positions(t.Context()); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	p.fault("t1", func(call, name string) error {
		if call == "read" && strings.HasPrefix(name, "f") {
			<-release
		}
		return nil
	})
	// skip and give are the run's own goroutine's: no lock.
	var asked, given []string
	refused := errors.New("what the first copy says is refused")
	reader := catalog.NewDueReader(p.db, p.now)
	err = r.runAll(t.Context(), reader.Next, func(j *catalog.ReplicateJob) bool {
		asked = append(asked, j.Path)
		return false
	}, func(j *catalog.ReplicateJob, _ string) error {
		given = append(given, j.Path)
		if len(given) == 1 {
			close(release)
			return refused
		}
		return nil
	})
	if !errors.Is(err, refused) || len(given) == 0 || given[0] != "h" {
		t.Fatalf("the run ended with %v, given %v", err, given)
	}
	if len(asked) != copiesAtOnce || slices.Contains(asked, "z") {
		t.Errorf("asked of %v, want the %d that may run at once and never z", asked, copiesAtOnce)
	}
}
