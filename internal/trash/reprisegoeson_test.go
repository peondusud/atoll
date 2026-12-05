package trash

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// prunedUntil runs a prune that stops at a point, as kill -9 would: what it committed stays, nothing after it runs.
func (b *bench) prunedUntil(point string) {
	b.t.Helper()
	stop := errors.New("stopped")
	b.at[point] = func() { panic(stop) } //nolint:forbidigo // what stands for kill -9
	defer func() {
		if err, ok := recover().(error); !ok || !errors.Is(err, stop) {
			b.t.Fatalf("it did not stop at %s: %v", point, err)
		}
	}()
	b.prune()
}

// The reprise that opens a session goes on to the next disk's operations past a disk it may not write to, and past
// one lost in its own reprise, not only in its confirmation: each waits, planned, and the next is resolved. A reprise
// that lost its disk says nothing of the names that disagree there, which keep their count (specs.md §17.2).
func TestTheRepriseGoesOnPastADiskItLeaves(t *testing.T) {
	t.Run("one mounted read-only", func(t *testing.T) {
		b := newBench(t)
		b.planOn("t1", "a")
		b.planOn("t3", "a")
		b.ro[b.dirs["t1"]] = true
		s := b.opened()
		if b.plannedOn("t1") != 1 || b.plannedOn("t3") != 0 || !s.Lost() {
			t.Errorf("left planned: t1 %d, t3 %d; lost %v", b.plannedOn("t1"), b.plannedOn("t3"), s.Lost())
		}
	})
	t.Run("one lost in its reprise", func(t *testing.T) {
		b := newBench(t)
		b.planOn("t2", "a")
		b.planOn("t3", "a")
		// Only the reprise looks at the copy: the confirmation that opens the disk does not.
		b.fail[b.dirs["t2"]] = func(call, name string) error {
			if call == "stat" && name == "a" {
				return syscall.EIO
			}
			return nil
		}
		b.exec("UPDATE disks SET names_disagree = 3 WHERE id = 't2'")
		s := b.opened()
		if b.plannedOn("t2") != 1 || b.plannedOn("t3") != 0 || b.diskState("t2") != "missing" || !s.Lost() {
			t.Errorf("left planned: t2 %d, t3 %d; t2 %s, lost %v", b.plannedOn("t2"), b.plannedOn("t3"), b.diskState("t2"), s.Lost())
		}
		if got := b.count("SELECT names_disagree FROM disks WHERE id = 't2'"); got != 3 {
			t.Errorf("t2's names that disagree: %d", got)
		}
	})
}

// A move to the trash that the reprise finishes changed the files, as one the run made would: the session says so, and
// its end works out each file again (specs.md §17.2).
func TestAMoveTheRepriseFinishesIsAChange(t *testing.T) {
	b := newBench(t)
	b.prunedUntil("moved")
	if b.count("SELECT count(*) FROM ops WHERE state = 'planned'") != 1 {
		t.Fatal("the move was not left planned")
	}
	s := b.opened()
	if b.plannedOn("t3") != 0 || !s.Changed() {
		t.Errorf("left planned %d, changed %v", b.plannedOn("t3"), s.Changed())
	}
}

// The reprise of a repair with a chunk that cannot be read goes on to the next disk's operations, whether its disk
// confirms or not (invariant 4, specs.md §16.1, §17.2).
func TestTheRepriseGoesOnPastAnUnreadableChunk(t *testing.T) {
	for _, confirms := range []bool{true, false} {
		r := rotted(t)
		arm := false
		r.b.fail[r.b.dirs["t3"]] = func(call, _ string) error {
			if call == "readback" && arm {
				return syscall.EIO
			}
			return nil
		}
		r.stoppedAt("chunk-looked", nil)
		arm = true
		// Journaled after the repair, so that its reprise comes after the repair's.
		r.b.planOn("t1", "a")
		mount := r.b.dirs["t3"]
		if !confirms {
			r.b.beforeRead[mount] = func() { r.b.beforeRead[mount] = func() { r.b.unread[mount] = true } }
		}
		s := r.b.opened()
		want, state := "done", "online"
		if !confirms {
			want, state = "planned", "missing"
		}
		if r.repairState() != want || r.b.diskState("t3") != state || r.b.plannedOn("t1") != 0 {
			t.Errorf("confirms %v: the repair is %s, t3 %s, t1's move left planned %d", confirms, r.repairState(), r.b.diskState("t3"),
				r.b.plannedOn("t1"))
		}
		s.Close()
	}
}

// A change the reprise made stays a change past a repair it then resolves from a chunk that cannot be read, which
// finishes nothing: the session's end still works out each file again (specs.md §16.1, §17.2).
func TestAChangeOfTheRepriseStaysPastAnUnreadableChunk(t *testing.T) {
	r := rotted(t)
	// A move of t2's copy to the trash, done, its end left to the reprise. t2 cannot be written to while the repair runs
	// and stops, so that both reprises come in the same run, the move's first.
	r.b.planOn("t2", "a")
	op := r.b.count("SELECT max(id) FROM ops WHERE disk_id = 't2'")
	trashed := filepath.Join(r.b.dirs["t2"], "Atoll", "trash", day, strconv.Itoa(op), "a")
	if err := os.MkdirAll(filepath.Dir(trashed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(r.b.dirs["t2"], "media", "a"), trashed); err != nil {
		t.Fatal(err)
	}
	r.b.ro[r.b.dirs["t2"]] = true
	arm := false
	r.b.fail[r.b.dirs["t3"]] = func(call, _ string) error {
		if call == "readback" && arm {
			return syscall.EIO
		}
		return nil
	}
	r.stoppedAt("chunk-looked", nil)
	arm = true
	delete(r.b.ro, r.b.dirs["t2"])
	s := r.b.opened()
	defer s.Close()
	if r.repairState() != "done" || r.b.plannedOn("t2") != 0 || !s.Changed() {
		t.Errorf("the repair is %s, t2's move left planned %d, changed %v", r.repairState(), r.b.plannedOn("t2"), s.Changed())
	}
}
