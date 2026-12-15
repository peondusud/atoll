package jobs

import (
	"os"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// mountedOver puts another folder at a disk's mount path, as another mount there would: the handle the run opened
// still reaches the disk, and the next check of its mount finds another folder (specs.md §10; invariant 3).
func (b *bench) mountedOver(id string) {
	b.t.Helper()
	if err := os.Rename(b.dirs[id], b.dirs[id]+"-away"); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Mkdir(b.dirs[id], 0o755); err != nil {
		b.t.Fatal(err)
	}
}

// A source whose mount path holds another mount when its copy opens it, or when a copy looks at it before anything is
// journaled, is on a disk lost: nothing is concluded of its copy, the job waits, and the disk is missing (specs.md
// §10, §14.2; invariant 4).
func TestASourceWithAnotherMountAtItsPathLosesItsDisk(t *testing.T) {
	for _, tc := range []struct {
		name string
		// at is the point the other mount comes at: once a's copy is journaled, before its source opens, or once it is
		// verified, before b's copy looks at its source; path the file copied, "" for both.
		at, path string
		// jobs is what the jobs left say of themselves, and parts how many parts the target's tmp/ keeps for them.
		jobs  string
		parts int
	}{
		{"when the copy opens its source", "journaled", "a", "queued 1", 1},
		{"when the next copy looks at its source", "verified", "", "queued 1", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.write("t1", "a", "the first film")
			b.write("t1", "b", "the second film")
			b.scan(false)
			once := false
			b.at[tc.at] = func() {
				if !once {
					once = true
					b.mountedOver("t1")
				}
			}
			items, _ := b.replicate(tc.path, ReplicateOptions{Now: true})
			if !once {
				t.Fatalf("no copy reached %s: %+v", tc.at, items)
			}
			failed := 0
			for _, item := range items {
				if item.Outcome == trash.OutcomeIOError {
					failed++
				}
			}
			if failed == 0 {
				t.Errorf("no copy ended io-error: %+v", items)
			}
			if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "missing" {
				t.Errorf("the source's disk is %s, want missing", got)
			}
			if got := b.rows("SELECT state || ' ' || attempts AS x FROM jobs WHERE state != 'done' ORDER BY id"); got != tc.jobs {
				t.Errorf("the jobs left: %s, want %s", got, tc.jobs)
			}
			if parts := b.parts("t2"); len(parts) != tc.parts {
				t.Errorf("tmp/ holds %v, want %d parts kept", parts, tc.parts)
			}
		})
	}
}
