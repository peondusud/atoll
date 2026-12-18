package jobs

import (
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
)

// backdatedDir gives one inode the change time of before, as a disk put back from an image of it keeps the change time
// its copy had when the image was taken.
type backdatedDir struct {
	fsx.Dir
	ino   uint64
	ctime int64
}

func (d *backdatedDir) Unwrap() fsx.Dir { return d.Dir }

func (d *backdatedDir) backdate(st fsx.Stat, err error) (fsx.Stat, error) {
	if st.Ino == d.ino {
		st.Ctime = fsx.Time{Sec: d.ctime / 1_000_000_000, Nsec: d.ctime % 1_000_000_000}
	}
	return st, err //nolint:wrapcheck // a test double
}

func (d *backdatedDir) Info() (fsx.Stat, error) { return d.backdate(d.Dir.Info()) }

func (d *backdatedDir) Stat(name string) (fsx.Stat, error) { return d.backdate(d.Dir.Stat(name)) }

func (d *backdatedDir) OpenDir(name string) (fsx.Dir, error) {
	sub, err := d.Dir.OpenDir(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return &backdatedDir{Dir: sub, ino: d.ino, ctime: d.ctime}, nil
}

// Flaw 94 of conformance/models/README.md, the maintainer's remedy "the look's time" (2026-12-15): a copy's row keeps
// when the look that gave it its change time began, and a change of that copy whose change time is not later than that
// look is no user's: a write after the look is stamped after it, and one stamped before it is a copy of before put back,
// as from an image, or a write the clock stamped while it was behind, which no change time orders. It is a conflict,
// both versions kept (specs.md §15.4). Here t1's copy, decided modified, is found again with the content of an image
// whose change time lies between its row's and that look's. Before, its change time later than its row's made it a
// modification: the image's older version became the file's, and t2's copy of the newer went to the trash. A change
// time equal to the look's is not later than it either.
func TestAChangeNotLaterThanItsRowsLookIsAConflict(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ctime func(row, looked int64) int64
	}{
		{"between the row's and the look's", func(row, _ int64) int64 { return row + 1 }},
		{"the look's own", func(_, looked int64) int64 { return looked }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
			b.write("t1", "a", "the first version")
			b.write("t2", "a", "the first version")
			b.scan(true)
			b.changeAgain("t1", "a", "the newer version")
			row := b.ctimeOf("t1", "a")
			// The look that decides it comes some ticks of the kernel's clock after the change, as a pass does.
			time.Sleep(50 * time.Millisecond)
			b.now = row + 1_000_000_000
			b.settle()
			if got := b.read("t2", "a"); got != "the newer version" {
				t.Fatalf("t2 holds %q once the modification is made", got)
			}
			if looked := b.text("SELECT looked_ns - ctime_ns > 0 FROM copies WHERE disk_id = 't1'"); looked != "1" {
				t.Fatalf("t1's row records no look after its change time: %s", looked)
			}
			looked := int64(b.count("SELECT looked_ns FROM copies WHERE disk_id = 't1'"))
			// t1 put back from an image: the older content, its change time of before.
			b.changeAgain("t1", "a", "the image's")
			ctime := tc.ctime(row, looked)
			backdate := func(top fsx.Dir) fsx.Dir { return &backdatedDir{Dir: top, ino: b.inodeOf("t1", "a"), ctime: ctime} }
			b.tops[b.dirs["t1"]], b.roots[b.dirs["t1"]] = backdate, backdate
			b.now = b.ctimeOf("t1", "a") + 1_000_000_000
			b.settle()
			if got := b.text("SELECT state FROM files"); got != "conflict" {
				t.Errorf("the file is %s, not a conflict", got)
			}
			if got := b.read("t2", "a"); got != "the newer version" {
				t.Errorf("t2 holds %q: the image's older version passed the newer", got)
			}
		})
	}
}
