package jobs

import (
	"slices"
	"testing"
)

// A folder a user renamed on a disk, below which a disk failed holds a copy: the failed disk gets the folder's job as any
// disk away does, which waits for it, and no pass reports it. Only a failed disk whose own move
// of that folder the pass carries from the view's journal is left out, as it follows by itself (carryFolders; flaw 81).
func TestAFolderRenamedGivesADiskFailedBelowItAJobThatWaits(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "Films/a.mkv", "film a")
	}
	b.scan(true)
	b.takeOut("t3", "failed")
	b.rename("t1", "Films", "Movies")
	b.pass()
	b.now += settleNS + 60_000_000_000
	out := b.pass()
	if slices.ContainsFunc(out.Operations, func(o Operation) bool { return o.Disk == "t3" }) {
		t.Errorf("a failed disk in the report: %+v", out.Operations)
	}
	if got := b.jobsLine(); got != "rename:t3/queued" {
		t.Errorf("jobs %q", got)
	}
}

func TestWhatIsLeftToDoOnADiskFailedIsInNoReport(t *testing.T) {
	for _, state := range []string{"away", "failed"} {
		t.Run(state, func(t *testing.T) {
			b := newBench(t, "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				b.write(id, "Films/a.mkv", "film a")
				b.write(id, "Films/b.mkv", "film b")
				b.write(id, "Shows/c.mkv", "film c")
			}
			b.scan(true)
			b.gone[b.dirs["t3"]] = true
			b.pass()
			b.rename("t1", "Films", "Movies")
			b.rename("t1", "Shows/c.mkv", "Shows/d.mkv")
			b.settle()
			b.now += settleNS + 60_000_000_000
			b.settle()
			if state == "failed" {
				b.takeOut("t3", "failed")
			}
			onT3 := func(out *Outcome) int {
				n := 0
				for _, o := range out.Operations {
					if o.Disk == "t3" {
						n++
					}
				}
				return n
			}
			for _, dry := range []bool{true, false} {
				b.now += settleNS + 60_000_000_000
				run := b.pass
				if dry {
					run = b.dryPass
				}
				out := run()
				if reported := onT3(out) > 0; reported != (state == "away") {
					t.Errorf("dry %v: %+v", dry, out.Operations)
				}
				if !dry && out.Partial != (state == "away") {
					t.Errorf("partial is %v", out.Partial)
				}
			}
			if state == "away" {
				return
			}
			for i := range b.config.Disks {
				b.config.Disks[i].State = ""
			}
			delete(b.gone, b.dirs["t3"])
			for range 3 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if got := b.readMedia("t3", "Movies/a.mkv") + b.readMedia("t3", "Shows/d.mkv"); got != "film afilm c" {
				t.Errorf("t3 back: %q", got)
			}
		})
	}
}
