package daemon

import (
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/value"
	"github.com/peondusud/atoll/internal/view"
)

// The alert of versions purged early holds for each disk until versionsHeld after the last of them, whatever disks
// come before it in the order of their ids: then it ends (specs.md §23).
func TestTheVersionsPurgedAreToldOfPastEachDiskForgotten(t *testing.T) {
	now := time.Now().UnixNano()
	l := &loop{versions: map[string]*purgedVersions{
		"t1": {lastNS: now - versionsHeld.Nanoseconds()},
		"t2": {lastNS: now - time.Minute.Nanoseconds()},
	}}
	got := l.versionsPurged(now)
	if len(got) != 1 || got[0].ID != "t2" {
		t.Errorf("told of %+v", got)
	}
	if _, kept := l.versions["t1"]; kept {
		t.Error("t1 still kept")
	}
}

// A daemon in shadow mode, or with Atoll's own view in the place of mergerfs, leaves mergerfs's branches as they are;
// one that writes them says so (specs.md §15.13, §21).
func TestTheBranchesAreLeftAloneInShadowModeOrUnderAtollsOwnView(t *testing.T) {
	c, m := lightBench(t)
	control := &fakeMergerfs{}
	l := branchLoop(t, c, m, control)
	var said syncBuffer
	l.log = slog.New(slog.NewTextHandler(&said, nil))
	ctx := t.Context()
	l.check(ctx)
	l.pass(ctx, []string{BecauseStart})
	if got := said.String(); !strings.Contains(got, "mergerfs's branches changed") || strings.Contains(got, "cannot write mergerfs's branches") {
		t.Fatalf("the first pass:\n%s", got)
	}
	db, err := catalog.OpenPool(ctx, l.set.catalog, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, tc := range []struct {
		name   string
		change func()
	}{
		{"shadow mode", func() { l.opt.Apply = false }},
		{"its own view", func() { l.opt.Apply, l.set.ownView = true, true }},
	} {
		tc.change()
		control.mu.Lock()
		control.branches = ""
		control.mu.Unlock()
		_, before := control.state()
		l.branches(ctx, db, nil)
		if got, n := control.state(); n != before {
			t.Errorf("%s: the branches written: %q", tc.name, got)
		}
	}
}

// A disk found again whose change through another copy is not decided yet stays out of the branches; the log says so
// once, not at each pass, and nothing once it comes back (specs.md §18, §21.1).
func TestADiskWithheldIsSaidOnce(t *testing.T) {
	c, _ := syncedBench(t, "1m", false)
	m, err := view.NewMergerfs(c, value.MinFree{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var said syncBuffer
	l := &loop{
		log:   slog.New(slog.NewTextHandler(&said, nil)),
		set:   &settings{disksByID: map[string]*config.Disk{"t1": &c.Disks[0], "t2": &c.Disks[1]}},
		disks: map[string]*diskState{"t1": {state: disks.Online, walked: true}, "t2": {state: disks.Online, walked: true}},
	}
	for range 2 {
		present := map[string]bool{"t1": true, "t2": true}
		l.withhold(present, "", m, []string{"t1"})
		if present["t1"] || !present["t2"] || !l.disks["t1"].withheld {
			t.Fatalf("present %v, t1 withheld %v", present, l.disks["t1"].withheld)
		}
	}
	if n := strings.Count(said.String(), "stays out of mergerfs's branches"); n != 1 {
		t.Errorf("said %d times:\n%s", n, said.String())
	}
	l.withhold(map[string]bool{"t1": true, "t2": true}, "", m, nil)
	if l.disks["t1"].withheld {
		t.Error("t1 still withheld")
	}
}

// What a failed disk's branch needs is read from the disks whose branch is there, not from one out of it; a failed
// disk out of them stays out; each failed disk is looked at, whatever comes before it; and the log says once that a
// branch leaves (failed-branch-alone; specs.md §15.13, §18, §21.1).
func TestWhatAFailedDisksBranchNeedsIsReadFromTheBranchesThere(t *testing.T) {
	c, _ := failedBench(t, "1m", false)
	ctx := t.Context()
	db, err := catalog.OpenPool(ctx, catalogFile(c), "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var said syncBuffer
	byID := map[string]*config.Disk{"t1": &c.Disks[0], "t2": &c.Disks[1]}
	l := &loop{log: slog.New(slog.NewTextHandler(&said, nil)), set: &settings{disksByID: byID}, disks: map[string]*diskState{"t2": {state: disks.Online}}}
	// t1 out of the branches: the failed disk's copy of a is the only one to read there.
	present := map[string]bool{"t1": false, "t2": true}
	if !l.keepNeededFailed(ctx, db, present) || !present["t2"] {
		t.Errorf("t1 out of the branches: %v", present)
	}
	// The failed disk itself out of the branches stays out.
	present = map[string]bool{"t2": false}
	if !l.keepNeededFailed(ctx, db, present) || present["t2"] {
		t.Errorf("t2 out of the branches: %v", present)
	}
	// Both failed, t1 first, with no state of its own; t2 holds nothing any longer: it goes, and the log says so once.
	failed := c.Disks[0]
	failed.State = config.DiskFailed
	byID["t1"] = &failed
	if _, err := db.ExecContext(ctx, "DELETE FROM copies WHERE disk_id = 't2'"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		present = map[string]bool{"t1": true, "t2": true}
		if !l.keepNeededFailed(ctx, db, present) || !present["t1"] || present["t2"] {
			t.Errorf("both failed: %v", present)
		}
	}
	if n := strings.Count(said.String(), "a failed disk's branch leaves mergerfs's branches"); n != 1 {
		t.Errorf("said %d times:\n%s", n, said.String())
	}
}

// catalogFile gives the file of a configuration's catalog.
func catalogFile(c *config.Config) string {
	file, _ := c.Effective()["catalog"].(string)
	return file
}

// The disks present in the branches are those walked: a disk found but not walked yet is not, nor one missing that no
// pass walked; one missing that a pass walked is if its mount passes again, and the others are looked at whatever
// comes before them (specs.md §15.13).
func TestTheDisksPresentAreThoseWalked(t *testing.T) {
	c, m := lightBench(t)
	l := branchLoop(t, c, m, &fakeMergerfs{})
	ctx := t.Context()
	l.check(ctx)
	if present, ok := l.present(ctx); !ok || present["t1"] || present["t2"] {
		t.Errorf("found, not walked: %v", present)
	}
	l.disks["t1"].walked = true
	l.disks["t2"].state = disks.Missing
	for i := range 10 {
		id := "gone" + strconv.Itoa(i)
		l.set.disksByID[id] = &config.Disk{ID: id, UUID: "00000000-0000-4000-8000-00000000000" + strconv.Itoa(i), Mount: "/nowhere/" + id, Root: "media", FS: "ext4"}
	}
	for round := range 20 {
		for i := range 10 {
			l.disks["gone"+strconv.Itoa(i)] = &diskState{state: disks.Missing, walked: true}
		}
		present, ok := l.present(ctx)
		if !ok || !present["t1"] {
			t.Fatalf("round %d: %v", round, present)
		}
		if _, in := present["t2"]; in {
			t.Fatalf("round %d: t2, missing and not walked, is in: %v", round, present)
		}
	}
}

// nodesOf is a machine that says what the device names it knows lead to, and that it cannot for any other.
type nodesOf struct {
	disks.Machine
	nodes map[string]fsx.DeviceNode
}

func (m nodesOf) DeviceNode(path string) (fsx.DeviceNode, error) {
	if node, ok := m.nodes[path]; ok {
		return node, nil
	}
	return fsx.DeviceNode{}, errors.New("no such name")
}

// Only a disk not mounted any longer, mounted from a device the daemon knew, is asked whether that device left: a disk
// missing for a reason a USB reset does not give is no reset, its device gone or not, and one whose device was never
// known asks nothing, and says nothing (specs.md §15.13).
func TestOnlyADiskNotMountedFromADeviceKnownIsAskedWhereItWent(t *testing.T) {
	was := fsx.DeviceNode{There: true, Block: true, Major: 8, Minor: 17, Seq: 41}
	var said syncBuffer
	l := &loop{
		opt: &Options{Machine: nodesOf{nodes: map[string]fsx.DeviceNode{"/dev/sdb1": {}}}}, set: &settings{},
		log: slog.New(slog.NewTextHandler(&said, nil)),
	}
	if l.resetFor("t1", &diskState{source: "/dev/sdb1", device: was}, disks.WrongFilesystem) {
		t.Error("a disk of the wrong filesystem taken for a reset")
	}
	if l.resetFor("t1", &diskState{device: was}, disks.NotMounted) || said.String() != "" {
		t.Errorf("a disk not mounted from a device known:\n%s", said.String())
	}
	if !l.resetFor("t1", &diskState{source: "/dev/sdb1", device: was}, disks.NotMounted) {
		t.Error("a disk whose device left is no reset")
	}
}
