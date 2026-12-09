package watch

import (
	"fmt"
	"runtime"
	"testing"
	"unsafe"

	"github.com/peondusud/atoll/internal/disks"
)

// TestALookAtADiskGivesItsWalkRoomForItsCopiesAtOnce: a look at a whole disk walks it into a list of every file it
// holds, which grew file by file. Grown so, a list allocates some five times what it ends with, as the runtime grows a
// large one by a quarter at a time, and for a moment holds both its old size and its new one: on 200,000 files a disk,
// a pass with nothing to do allocated 259 MB there, a quarter of all it allocated (specs.md §26, which asks that no
// list of every file grow entry by entry while the rest is held). The walk is now given room at once for the copies
// the catalog says the disk holds, which is what it finds when nothing changed. A look at 3,000 files allocated 757
// bytes a file before, 433 since.
func TestALookAtADiskGivesItsWalkRoomForItsCopiesAtOnce(t *testing.T) {
	const files = 3000
	b := newBench(t, "t1")
	for i := range files {
		b.write("t1", fmt.Sprintf("D%02d/f%05d.mkv", i%30, i), "")
	}
	b.scan(Options{})
	verdicts, err := disks.CheckAll(t.Context(), b, b.config.Disks)
	if err != nil {
		t.Fatal(err)
	}
	look := func() uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, &Look{}); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	look()
	per := look() / files
	// What the walk's list takes of it: one entry a file once, where it took about five.
	entry := uint64(unsafe.Sizeof(FoundFile{}))
	t.Logf("%d bytes allocated for each file, an entry of the walk's list %d", per, entry)
	// The race detector allocates on its own: 566 bytes a file with it, still far from 757 before.
	most := uint64(520)
	if raceBuild {
		most = 640
	}
	if per > most {
		t.Errorf("%d bytes allocated for each file, for %d at most", per, most)
	}
}
