package daemon

import (
	"fmt"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/watch"
)

// What a pass for events looks at (specs.md §15.13): the names the watcher heard on each disk with the names the last
// pass left to see again; the whole disk for a group at its root, a disk whose look left a copy unexplained, one whose
// watch may have missed a change, and one with more names than a look by names is worth. A pass for any other reason
// walks every disk.
func TestTheScopeOfAPassForEvents(t *testing.T) {
	c := bench(t, "[[disk]]\nid = \"t2\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c40\"\nmount = \"/mnt/t2\"\nfs = \"ext4\"\n"+
		"[[disk]]\nid = \"t3\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c41\"\nmount = \"/mnt/t3\"\nfs = \"ext4\"\n"+
		"[[disk]]\nid = \"t4\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c42\"\nmount = \"/mnt/t4\"\nfs = \"ext4\"\n")
	heard := func() *diskState { return &diskState{state: disks.Online, watched: true, walked: true} }
	grouping, err := watch.NewGrouping(30)
	if err != nil {
		t.Fatal(err)
	}
	l := &loop{grouping: grouping, opt: &Options{Config: c, Apply: true}, disks: map[string]*diskState{"t1": heard(), "t2": heard(), "t3": heard(), "t4": heard()}}
	l.heard = map[string]watch.Heard{"t1": {Names: []watch.Named{{Path: "a", Deleted: true}}}, "t2": {Whole: true}}
	l.again = map[string][]watch.Named{"t1": {{Path: "b"}}, "t3": {{Path: "c"}}}
	scope := l.scope([]string{BecauseEvents, BecauseDue})
	if got := scope["t1"].Names; !slices.Equal(got, []watch.Named{{Path: "a", Deleted: true}, {Path: "b"}}) {
		t.Errorf("t1 %+v", got)
	}
	if looking, ok := scope["t2"]; !ok || looking.Names != nil {
		t.Errorf("t2, at its root: %+v, %v", looking, ok)
	}
	if got := scope["t3"].Names; !slices.Equal(got, []watch.Named{{Path: "c"}}) {
		t.Errorf("t3 %+v", got)
	}
	if !scope["t1"].Left || !scope["t3"].Left || scope["t2"].Left {
		t.Errorf("the names the last pass left, on t1 and t3: %+v", scope)
	}
	if _, ok := scope["t4"]; ok {
		t.Errorf("t4, heard of nothing, is in the scope: %+v", scope["t4"])
	}
	l.waitDisks = []string{"t3"}
	l.disks["t4"].unheard = true
	scope = l.scope([]string{BecauseEvents})
	if looking, ok := scope["t3"]; !ok || looking.Names != nil {
		t.Errorf("t3, left to a walk: %+v", looking)
	}
	if looking, ok := scope["t4"]; !ok || looking.Names != nil {
		t.Errorf("t4, unheard: %+v", looking)
	}
	l.waitDisks, l.disks["t4"].unheard = nil, false
	many := make([]watch.Named, 0, watch.MaxNames+1)
	for i := range watch.MaxNames + 1 {
		many = append(many, watch.Named{Path: fmt.Sprintf("x%05d", i)})
	}
	l.heard = map[string]watch.Heard{}
	l.again = map[string][]watch.Named{"t1": many}
	if looking := l.scope([]string{BecauseDue})["t1"]; looking.Names != nil {
		t.Errorf("t1 with %d names: %d names", len(many), len(looking.Names))
	}
	if scope := l.scope([]string{BecauseEvents, BecauseReload}); scope != nil {
		t.Errorf("a reload walks every disk: %+v", scope)
	}
}

func TestANameThePassLeftWaitsWhileItsPathMovesOnAnyDisk(t *testing.T) {
	c := bench(t, "[[disk]]\nid = \"t2\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c40\"\nmount = \"/mnt/t2\"\nfs = \"ext4\"\n")
	grouping, err := watch.NewGrouping(30)
	if err != nil {
		t.Fatal(err)
	}
	heard := func() *diskState { return &diskState{state: disks.Online, watched: true, walked: true} }
	l := &loop{grouping: grouping, opt: &Options{Config: c, Apply: true}, disks: map[string]*diskState{"t1": heard(), "t2": heard()}}
	event := func(path, origin string) {
		t.Helper()
		if err := grouping.Add(watch.Event{Disk: "t2", Path: path, Kind: watch.KindAttrib, Origin: origin, AtNS: 100}); err != nil {
			t.Fatal(err)
		}
	}
	because := []string{BecauseDue}
	left := map[string][]watch.Named{"t1": {{Path: "a"}, {Path: "b"}}}
	l.again = left
	event("b", watch.OriginAtoll)
	if got := l.scope(because)["t1"]; !slices.Equal(got.Names, left["t1"]) || !got.Left {
		t.Errorf("t1 while Atoll alone acts at b on t2: %+v", got)
	}
	event("a", watch.OriginView)
	if got := l.scope(because)["t1"]; !slices.Equal(got.Names, []watch.Named{{Path: "b"}}) || got.Left {
		t.Errorf("t1 while a moves on t2, which leaves a copy that moved to a walk of the disk: %+v", got)
	}
	l.again = jobs.StillWaiting(map[string][]watch.Named{"t2": {{Path: "c"}}}, l.again, grouping)
	if !slices.Equal(l.again["t1"], []watch.Named{{Path: "a"}}) || !slices.Equal(l.again["t2"], []watch.Named{{Path: "c"}}) {
		t.Errorf("left to the next pass: %+v", l.again)
	}
	if _, ok := l.scope(because)["t1"]; ok {
		t.Error("t1 is looked at, with nothing quiet to look at there")
	}
	if ripe, _, _, _ := grouping.Ripe(130); len(ripe) != 2 {
		t.Fatalf("ripe: %+v", ripe)
	}
	if got := l.scope(because)["t1"]; !slices.Equal(got.Names, []watch.Named{{Path: "a"}}) || !got.Left {
		t.Errorf("t1 once a is quiet: %+v", got)
	}
	if again := jobs.StillWaiting(nil, l.again, grouping); again != nil {
		t.Errorf("once everything is quiet, a pass leaves %+v", again)
	}
}
