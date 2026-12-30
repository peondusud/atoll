package watch

import (
	"fmt"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/solver"
)

// filledCache is a pool with Atoll's own view and a cache disk c among data disks, in the order given: show/e1.mkv on
// every disk, in step once a full scan has hashed it, show/e2.mkv on the cache alone; replication.window holds now.
func filledCache(t *testing.T, ids ...string) *bench {
	t.Helper()
	b := newBenchWith(t, "", ids...)
	b.now = time.Now().UnixNano()
	hour := time.Unix(0, b.now).UTC().Hour()
	b.reconfigure("timezone = \"UTC\"\n", "engine = \"atoll\"\n", map[string]string{"c": "role = \"cache\"\n"},
		fmt.Sprintf("[defaults]\nsettle = \"0s\"\n[replication]\nwindow = \"%02d:00-%02d:00\"\n[cache]\nenabled = true\nmin_age = \"0s\"\n",
			hour, (hour+2)%24))
	for _, d := range ids {
		b.write(d, "show/e1.mkv", "episode")
	}
	b.write("c", "show/e2.mkv", "other")
	b.now = time.Now().UnixNano()
	b.scan(Options{Full: true})
	return b
}

// The SSD cache is Atoll's own view's: with mergerfs, a cache disk's copies count as any other's, so that no file is
// resident or leaves, and the pool's capacity counts the copy on the cache as a copy; with Atoll's own view, every file
// leaves the cache in time, and the pool holds what the data disks hold: show/e2.mkv, on the cache alone, takes its
// bytes of their room (specs.md §13.3, §19).
func TestTheCacheIsAtollsViewsAlone(t *testing.T) {
	b := filledCache(t, "c", "t1", "t2")
	b.scanSpaced(map[string][2]int64{"c": {1 << 40, 1 << 39}, "t1": {1 << 40, 1 << 39}, "t2": {1 << 40, 1 << 39}})
	atolls := b.capacity()

	b.reconfigure("timezone = \"UTC\"\n", "engine = \"mergerfs\"\n", map[string]string{"c": "role = \"cache\"\n"}, "[cache]\nenabled = true\n")
	residency, err := Residencies(t.Context(), b.db, b.config, mustDisks(t, b), b.now, nil)
	if err != nil || len(residency) != 0 {
		t.Errorf("mergerfs: residencies %v, %v", residency, err)
	}
	if transfers, err := CacheTransfers(t.Context(), b.db, b.config, b.now, nil); err != nil || len(transfers) != 0 {
		t.Errorf("mergerfs: transfers %+v, %v", transfers, err)
	}
	merged := b.capacity()
	if d := merged[0].Reachable - atolls[0].Reachable; d != int64(len("other")) || atolls[0].Stored != merged[0].Stored {
		t.Errorf("one copy: Atoll's own view %+v, mergerfs %+v", atolls[0], merged[0])
	}
}

// The cache disks are found wherever they come in the pool's order, a data disk before them included.
func TestACacheDiskAfterADataDiskIsOne(t *testing.T) {
	b := filledCache(t, "t1", "c", "t2")
	residency, err := Residencies(t.Context(), b.db, b.config, mustDisks(t, b), b.now, nil)
	if err != nil || len(residency) != 2 {
		t.Errorf("residencies %v, %v", residency, err)
	}
}

// A file resident on the cache for a month waits: CacheWaits counts it, and says when it may leave, the window's first
// opening once its residency is over; a file that leaves now is no wait (specs.md §15.12, §19).
func TestAFileResidentForAMonthWaits(t *testing.T) {
	b := filledCache(t, "c", "t1", "t2")
	for _, d := range []string{"c", "t1", "t2"} {
		b.write(d, "keep/k.mkv", "kept")
	}
	hour := time.Unix(0, b.now).UTC().Hour()
	b.reconfigure("timezone = \"UTC\"\n", "engine = \"atoll\"\n", map[string]string{"c": "role = \"cache\"\n"},
		fmt.Sprintf("[defaults]\nsettle = \"0s\"\n[replication]\nwindow = \"%02d:00-%02d:00\"\n[cache]\nenabled = true\nmin_age = \"0s\"\n"+
			"[[rule]]\nlabel = \"kept\"\npath = \"keep/**\"\ncache_min_age = \"30d\"\n", hour, (hour+2)%24))
	b.scan(Options{Full: true})
	n, at, err := CacheWaits(t.Context(), b.db, b.config, b.now)
	if err != nil || n != 1 || !at.Valid || at.Int64 < b.now-int64(time.Second)+30*24*int64(time.Hour) {
		t.Errorf("%d wait, until %v, %v: want keep/k.mkv, in a month", n, at, err)
	}
}

// Of several files resident on the cache, CacheWaits counts those that wait, wherever one that leaves now comes among
// them, and says when the first of them may leave, the one in ten days, not the one in thirty (specs.md §15.12, §19).
func TestTheFirstFileThatMayLeaveTheCacheSaysWhen(t *testing.T) {
	b := filledCache(t, "c", "t1", "t2")
	for _, d := range []string{"c", "t1", "t2"} {
		b.write(d, "keep/k.mkv", "kept")
		b.write(d, "sooner/s.mkv", "kept less")
	}
	hour := time.Unix(0, b.now).UTC().Hour()
	b.reconfigure("timezone = \"UTC\"\n", "engine = \"atoll\"\n", map[string]string{"c": "role = \"cache\"\n"},
		fmt.Sprintf("[defaults]\nsettle = \"0s\"\n[replication]\nwindow = \"%02d:00-%02d:00\"\n[cache]\nenabled = true\nmin_age = \"0s\"\n"+
			"[[rule]]\nlabel = \"kept\"\npath = \"keep/**\"\ncache_min_age = \"30d\"\n"+
			"[[rule]]\nlabel = \"sooner\"\npath = \"sooner/**\"\ncache_min_age = \"10d\"\n", hour, (hour+2)%24))
	b.scan(Options{Full: true})
	const day = 24 * int64(time.Hour)
	n, at, err := CacheWaits(t.Context(), b.db, b.config, b.now)
	if err != nil || n != 2 || !at.Valid || at.Int64 < b.now+10*day || at.Int64 > b.now+12*day {
		t.Errorf("%d wait, the first until %v (now %d), %v: want two, the first in ten days", n, at, b.now, err)
	}
}

// Each file that leaves the cache gets its transfer, whatever order the files resident come in beside it: asked
// again and again, as a map gives them in an order of its own each time. keep/k.mkv stays resident for a month.
func TestEachFileLeavingTheCacheIsATransferWhateverComesBeside(t *testing.T) {
	b := filledCache(t, "c", "t1", "t2")
	for _, d := range []string{"c", "t1", "t2"} {
		b.write(d, "keep/k.mkv", "kept")
	}
	hour := time.Unix(0, b.now).UTC().Hour()
	b.reconfigure("timezone = \"UTC\"\n", "engine = \"atoll\"\n", map[string]string{"c": "role = \"cache\"\n"},
		fmt.Sprintf("[defaults]\nsettle = \"0s\"\n[replication]\nwindow = \"%02d:00-%02d:00\"\n[cache]\nenabled = true\nmin_age = \"0s\"\n"+
			"[[rule]]\nlabel = \"kept\"\npath = \"keep/**\"\ncache_min_age = \"30d\"\n", hour, (hour+2)%24))
	b.scan(Options{Full: true})
	residency, err := Residencies(t.Context(), b.db, b.config, mustDisks(t, b), b.now, nil)
	resident := 0
	for _, r := range residency {
		if r == solver.CacheResident {
			resident++
		}
	}
	if err != nil || resident != 1 {
		t.Fatalf("residencies %v, %v: want keep/k.mkv resident", residency, err)
	}
	for i := range 20 {
		transfers, err := CacheTransfers(t.Context(), b.db, b.config, b.now, nil)
		if err != nil || len(transfers) != 1 || transfers[0].Path != "show/e1.mkv" {
			t.Fatalf("time %d: transfers %+v, %v", i, transfers, err)
		}
	}
}
