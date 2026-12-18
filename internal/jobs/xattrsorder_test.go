package jobs

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/solver"
)

// A copy holds a set of attributes to give or take only as its row says it holds its file: ok or surplus, its inode
// known, following no rename and with no clock running (specs.md §21.2).
func TestASettledCopyIsOneHeldAsItsRowSays(t *testing.T) {
	gone := "Films/b.mkv"
	for _, tc := range []struct {
		name string
		edit func(c *catalog.CopyRow)
		want bool
	}{
		{"ok", func(*catalog.CopyRow) {}, true},
		{"surplus", func(c *catalog.CopyRow) { c.State = string(solver.CopySurplus) }, true},
		{"stale", func(c *catalog.CopyRow) { c.State = string(solver.CopyStale) }, false},
		{"pending", func(c *catalog.CopyRow) { c.State = string(solver.CopyPending) }, false},
		{"its inode unknown", func(c *catalog.CopyRow) { c.FileKey = sql.NullString{} }, false},
		{"surplus, its inode unknown", func(c *catalog.CopyRow) {
			c.State, c.FileKey = string(solver.CopySurplus), sql.NullString{}
		}, false},
		{"following a rename", func(c *catalog.CopyRow) { c.OldPath = &gone }, false},
		{"its clock running", func(c *catalog.CopyRow) { c.GoneNS = sql.NullInt64{Int64: 1, Valid: true} }, false},
	} {
		c := catalog.CopyRow{State: string(solver.CopyOK), FileKey: sql.NullString{String: "7", Valid: true}}
		tc.edit(&c)
		if got := settledCopy(&c); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Each copy owed a set of attributes whose disk can be written to is given it in one pass, whatever became of the copy
// owed one before it: given too, or left owed as its disk still cannot be written to (specs.md §21.2).
func TestEachCopyOwedASetIsGivenItInOnePass(t *testing.T) {
	for _, firstAway := range []bool{false, true} {
		b, w, disk, _ := xattrPool3(t, "")
		var others []string
		for _, id := range []string{"t1", "t2", "t3"} {
			if id != disk {
				others = append(others, id)
				b.ro[b.dirs[id]] = true
			}
		}
		setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
		b.settleAll(2)
		for _, id := range others {
			if got := b.owedOf(id); got != disk {
				t.Fatalf("the copy on %s is owed %q, want the set of %s", id, got, disk)
			}
		}
		want := []string{others[1] + ":applied"}
		b.ro[b.dirs[others[1]]] = false
		if !firstAway {
			b.ro[b.dirs[others[0]]] = false
			want = []string{others[0] + ":applied", others[1] + ":applied"}
		}
		got := xattrOutcomes(b.pass().Operations)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("the first still read-only %v: operations xattr %q, want %q", firstAway, got, want)
		}
		if got := b.xattrsOf(others[1], "media/Films/a.mkv"); got["user.DOSATTRIB"] != "0x20" {
			t.Errorf("the first still read-only %v: %s holds %v", firstAway, others[1], got)
		}
	}
}

// An attribute set through the view is given to the other copies in the pass after, past one set earlier on a disk then
// failed, whose operation is taken in as moot (flaw 80 of conformance/models/README.md, "gone with its disk").
func TestAnAttributeIsGivenPastOneSetOnADiskFailed(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2", "t3")
	b.now = time.Now().UnixNano()
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "Films/a.mkv", "a film")
	}
	_ = b.xattrsOf("t1", "media/Films/a.mkv")
	b.scan(true)
	n, err := b.viewOf().Tree().Lookup(t.Context(), "Films/a.mkv")
	if err != nil || n == nil {
		t.Fatalf("a presents %+v, %v", n, err)
	}
	failed := n.Disk
	for _, id := range []string{"t1", "t2", "t3"} {
		if id != failed {
			b.write(id, "Films/b.mkv", "another film")
		}
	}
	b.scan(true)
	w := b.viewOf()
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	setThroughView(b, w, "Films/b.mkv", "user.DOSATTRIB", "0x21")
	nb, err := w.Tree().Lookup(t.Context(), "Films/b.mkv")
	if err != nil || nb == nil || nb.Disk == failed {
		t.Fatalf("b presents %+v, %v", nb, err)
	}
	var to string
	for i := range b.config.Disks {
		switch id := b.config.Disks[i].ID; id {
		case failed:
			b.config.Disks[i].State = config.DiskFailed
		case nb.Disk:
		default:
			to = id
		}
	}
	ops := xattrOutcomes(b.pass().Operations)
	if got := b.xattrsOf(to, "media/Films/b.mkv"); got["user.DOSATTRIB"] != "0x21" {
		t.Errorf("%s holds %v at b after one pass, operations xattr %q", to, got, strings.Join(ops, " "))
	}
}
