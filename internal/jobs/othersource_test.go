package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// inItsPlace puts something that is no regular file where a disk holds a copy of Shows/A/h.mkv.
func (b *bench) inItsPlace(id, how string) {
	b.t.Helper()
	path := filepath.Join(b.dirs[id], "media", "Shows/A/h.mkv")
	var err error
	switch how {
	case "a link":
		if err = os.Remove(path); err == nil {
			err = os.Symlink("nowhere", path)
		}
	case "a folder":
		if err = os.Remove(path); err == nil {
			err = os.Mkdir(path, 0o755)
		}
	case "a link on the way":
		if err = os.RemoveAll(filepath.Dir(path)); err == nil {
			err = os.Symlink("nowhere", filepath.Dir(path))
		}
	default:
		b.t.Fatalf("unknown %q", how)
	}
	if err != nil {
		b.t.Fatal(err)
	}
}

// othersBench gives four disks, the first three holding a file in sync, whose fourth copy is to be made.
func othersBench(t *testing.T) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		b.write(id, "Shows/A/h.mkv", "the film")
	}
	b.scan(true)
	b.settle()
	b.realClock()
	pastTick()
	return b
}

// A copy whose name holds a symbolic link, a folder, or anything that is no regular file, or lies below one, is only
// reported (specs.md §15.4), and is no source: another copy of the file is read instead (§14.2;
// conformance/models/README.md, flaw 129, the maintainer's remedy of 2026-12-19, "another source"). Before, the plan
// chose it, the first by position, at every pass, each copy ended changed, and the file never had its copy again while
// a healthy one stood on another disk.
func TestACopyIsReadFromAnotherDiskWhereNoFileStands(t *testing.T) {
	for _, how := range []string{"a link", "a folder", "a link on the way"} {
		t.Run(how, func(t *testing.T) {
			b := othersBench(t)
			b.inItsPlace("t1", how)
			b.remove("t2", "Shows/A/h.mkv")
			var done []Operation
			for range 3 {
				for _, o := range b.duePasses(1).Operations {
					if o.Kind == KindReplicate {
						done = append(done, o)
					}
				}
			}
			want := []Operation{{Disk: "t2", Kind: KindReplicate, Path: "Shows/A/h.mkv", Source: "t3", Outcome: OutcomeReplicated}}
			if !slices.Equal(done, want) {
				t.Errorf("the passes copy %+v, want %+v", done, want)
			}
			if got := b.readMedia("t2", "Shows/A/h.mkv"); got != "the film" {
				t.Errorf("t2 holds %q", got)
			}
			if n := b.count("SELECT count(*) FROM jobs"); n != 0 {
				t.Errorf("%d jobs are left", n)
			}
		})
	}
}

// With no other copy to read, the copy waits as for any source no longer what its row says, and is made from the first
// that can be read once there is one.
func TestACopyWithNoOtherSourceWaits(t *testing.T) {
	b := othersBench(t)
	b.inItsPlace("t1", "a link")
	b.inItsPlace("t3", "a folder")
	b.remove("t2", "Shows/A/h.mkv")
	out := b.duePasses(2)
	want := []Operation{{Disk: "t2", Kind: KindReplicate, Path: "Shows/A/h.mkv", Source: "t1", Outcome: trash.OutcomeChanged}}
	if !slices.Equal(out.Operations, want) {
		t.Errorf("the pass does %+v, want %+v", out.Operations, want)
	}
}
