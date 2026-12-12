package jobs

import (
	"testing"
	"time"
)

// A disk whose device fails every read while its mount still answers the check, as the cache does, is found missing
// by a pass's confirmation. From then on the catalog holds it missing, and the check that begins each session takes it
// back only on a confirmation that passes, read at once: its row keeps when it was last seen, so that its grace runs
// out and the copy it held is made on another disk, as for a disk no longer mounted (specs.md §10, §13.4, §18; the
// maintainer, 2026-12-09). Its grace is one hour here, and passes run every half hour for three hours.
func TestTheGraceOfADiskWhoseReadsFailRunsOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		lose func(b *bench)
	}{
		{"not mounted", func(b *bench) { b.gone[b.dirs["t2"]] = true }},
		{"its reads fail", func(b *bench) { b.unread[b.dirs["t2"]] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[health]\nmissing_grace = \"1h\"\n", "t1", "t2", "t3")
			b.write("t1", "a", "x")
			b.write("t2", "a", "x")
			b.scan(true)
			b.settle()
			if b.exists("t3", "media/a") {
				t.Fatal("a third copy before anything was lost")
			}
			tc.lose(b)
			var seen []int
			for range 6 {
				b.now += int64(30 * time.Minute)
				b.settle()
				seen = append(seen, b.count("SELECT last_seen_ns / 60000000000 FROM disks WHERE id = 't2'"))
				if got := b.text("SELECT state FROM disks WHERE id = 't2'"); got != "missing" {
					t.Fatalf("t2 is %s after a pass", got)
				}
			}
			for _, at := range seen[1:] {
				if at != seen[0] {
					t.Errorf("t2 was last seen, in minutes, at %v: a pass took it for seen after it was lost", seen)
					break
				}
			}
			if !b.exists("t3", "media/a") {
				t.Errorf("three hours after t2 was lost, with a grace of one hour, t3 holds no copy: the file is %s",
					b.text("SELECT state FROM files"))
			}
		})
	}
}

// A disk the catalog holds missing whose reads answer again is back at the next session, its confirmation read at once
// and passed: online, seen now, and what was made elsewhere meanwhile stays (specs.md §10).
func TestADiskHeldMissingIsBackOnceItsReadsAnswer(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.settle()
	b.unread[b.dirs["t2"]] = true
	b.now += int64(time.Minute)
	b.settle()
	if got := b.text("SELECT state FROM disks WHERE id = 't2'"); got != "missing" {
		t.Fatalf("t2 is %s with its reads failing", got)
	}
	lost := b.count("SELECT last_seen_ns / 1000000000 FROM disks WHERE id = 't2'")
	b.unread[b.dirs["t2"]] = false
	b.now += int64(time.Minute)
	read := b.pastCache[b.dirs["t2"]]
	b.pass()
	if got := b.text("SELECT state FROM disks WHERE id = 't2'"); got != "online" {
		t.Errorf("t2 is %s once its reads answer", got)
	}
	if got := b.count("SELECT last_seen_ns / 1000000000 FROM disks WHERE id = 't2'"); got <= lost {
		t.Errorf("t2 was last seen at %d s, as when it was lost, %d s", got, lost)
	}
	if b.pastCache[b.dirs["t2"]] == read {
		t.Error("t2 came back with no read past the cache")
	}
}
