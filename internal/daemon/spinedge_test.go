package daemon

import (
	"errors"
	"log/slog"
	"maps"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/names"
)

// readsOnly is a machine of folder disks that reads whole disks but cannot tell which lie below a mount.
type readsOnly struct{ *folderDisks }

func (readsOnly) Rotational(string) (bool, error)           { return true, nil }
func (readsOnly) BlockStat(string) (disks.BlockStat, error) { return disks.BlockStat{}, nil }
func (readsOnly) PowerMode(string) (disks.Power, error)     { return disks.PowerStandby, nil }

// A machine that cannot tell which whole disks lie below a mount leaves every disk as it was: online (specs.md §10).
func TestAMachineThatCannotTellItsWholeDisksLeavesTheDisksOnline(t *testing.T) {
	c, folders := lightBench(t)
	m := readsOnly{folders}
	if _, tells := any(m).(disks.Topology); tells {
		t.Fatal("the machine tells its whole disks")
	}
	l := &loop{opt: &Options{Machine: m, Config: c}, log: slog.New(slog.DiscardHandler)}
	st := &diskState{state: disks.Online, spinWritten: true}
	l.spin(&c.Disks[0], st)
	if st.standby || !st.spinWritten || st.counts != nil {
		t.Errorf("the disk is %+v", st)
	}
}

// A disk the check did not find online, or one draining or failed, is asked nothing: its counters are let go, and the
// passes write its state (specs.md §10).
func TestADiskNotOnlineOrNotInServiceIsAskedNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state disks.State
		in    string
	}{
		{"missing", disks.Missing, ""},
		{"failed", disks.Online, config.DiskFailed},
		{"draining", disks.Online, config.DiskDraining},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, folders := lightBench(t)
			m := newSpinDisks(folders)
			m.set(func() { m.asleep["sd-t1"] = true })
			l := &loop{opt: &Options{Machine: m, Config: c}, log: slog.New(slog.DiscardHandler)}
			d := c.Disks[0]
			d.State = tc.in
			st := &diskState{state: tc.state, counts: map[string]int64{"sd-t1": 3}, standby: true}
			l.spin(&d, st)
			if st.standby || !st.spinWritten || st.counts != nil || m.askedOf("sd-t1") != 0 {
				t.Errorf("the disk is %+v, asked %d times", st, m.askedOf("sd-t1"))
			}
		})
	}
}

// oddSpin is spinDisks whose whole disks may be SSDs, may not tell whether they have a spindle, may give an unknown
// power mode with no error, and whose mounts may lie on no whole disk it can name.
type oddSpin struct {
	*spinDisks
	ssd, untold, unknown map[string]bool
	none                 bool
}

func (m *oddSpin) Rotational(name string) (bool, error) {
	switch {
	case m.ssd[name]:
		return false, nil
	case m.untold[name]:
		return false, errors.New("no queue/rotational")
	}
	return true, nil
}

func (m *oddSpin) PowerMode(name string) (disks.Power, error) {
	if m.unknown[name] {
		m.set(func() { m.asked[name]++ })
		return disks.PowerUnknown, nil
	}
	return m.spinDisks.PowerMode(name)
}

func (m *oddSpin) PhysicalDisks(fs names.Filesystem, entry *disks.MountEntry, uuid string) ([]string, error) {
	if m.none {
		return nil, nil
	}
	return m.spinDisks.PhysicalDisks(fs, entry, uuid)
}

// What a disk online in service is found to be from its whole disk, asleep: an SSD never sleeps and is asked nothing;
// one that cannot tell whether it has a spindle is asked; a power mode unknown is no answer, and the disk is asked no
// more; a mount on no whole disk the machine can name is online, and keeps the counters it had (specs.md §10).
func TestWhatAWholeDiskAsleepMakesOfItsDisk(t *testing.T) {
	for _, tc := range []struct {
		name     string
		set      func(m *oddSpin)
		standby  bool
		asked    int
		answered bool
		counts   map[string]int64
	}{
		{"an SSD", func(m *oddSpin) { m.ssd["sd-t1"] = true }, false, 0, true, map[string]int64{"sd-t1": 0}},
		{"no spindle told", func(m *oddSpin) { m.untold["sd-t1"] = true }, true, 1, true, map[string]int64{"sd-t1": 0}},
		{"an unknown power mode", func(m *oddSpin) { m.unknown["sd-t1"] = true }, false, 1, false, map[string]int64{"sd-t1": 0}},
		{"no whole disk named", func(m *oddSpin) { m.none = true }, false, 0, true, map[string]int64{"sd-old": 7}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, folders := lightBench(t)
			m := &oddSpin{spinDisks: newSpinDisks(folders), ssd: map[string]bool{}, untold: map[string]bool{}, unknown: map[string]bool{}}
			m.set(func() { m.asleep["sd-t1"] = true })
			tc.set(m)
			l := &loop{opt: &Options{Machine: m, Config: c}, log: slog.New(slog.DiscardHandler)}
			st := &diskState{state: disks.Online, counts: map[string]int64{"sd-old": 7}, spinWritten: true}
			l.spin(&c.Disks[0], st)
			if st.standby != tc.standby || st.spinWritten == tc.standby {
				t.Errorf("in standby: %v, written %v; want %v", st.standby, st.spinWritten, tc.standby)
			}
			if n := m.askedOf("sd-t1"); n != tc.asked {
				t.Errorf("asked %d times, want %d", n, tc.asked)
			}
			if l.noAnswer["sd-t1"] == tc.answered {
				t.Errorf("counted as giving no answer: %v", l.noAnswer["sd-t1"])
			}
			if !maps.Equal(st.counts, tc.counts) {
				t.Errorf("counters %v, want %v", st.counts, tc.counts)
			}
		})
	}
}

// The daemon records in the catalog what its checks found of the disks online, once each change: a disk in standby
// is said so in the log, and one online again is not (specs.md §10, §23).
func TestTheDaemonRecordsEachChangeOfStandbyOnce(t *testing.T) {
	c, folders := lightBench(t)
	file := c.Effective()["catalog"].(string)
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	list := make([]catalog.Disk, 0, len(c.Disks))
	for i := range c.Disks {
		d := &c.Disks[i]
		list = append(list, catalog.Disk{ID: d.ID, UUID: d.UUID, FS: string(d.FS), Mount: d.Mount, Root: d.Root, Workdir: d.Workdir, Role: d.Role,
			Position: i, State: "online"})
	}
	if err := catalog.SyncDisks(t.Context(), db, list); err != nil {
		t.Fatal(err)
	}
	var said syncBuffer
	l := &loop{opt: &Options{Machine: folders, Config: c, Apply: true}, set: &settings{catalog: file}, log: slog.New(slog.NewTextHandler(&said, nil)),
		disks: map[string]*diskState{"t1": {state: disks.Online, standby: true}, "t2": {state: disks.Online}}}
	for range 2 {
		l.recordSpin(t.Context())
	}
	if !l.disks["t1"].spinWritten || !l.disks["t2"].spinWritten {
		t.Errorf("written: t1 %v, t2 %v", l.disks["t1"].spinWritten, l.disks["t2"].spinWritten)
	}
	got, err := catalog.Disks(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, d := range got {
		states[d.ID] = d.State
	}
	if states["t1"] != "standby" || states["t2"] != "online" {
		t.Errorf("the catalog holds %v", states)
	}
	s := said.String()
	if strings.Count(s, "a disk is in standby") != 1 || !strings.Contains(s, "disk=t1") || strings.Contains(s, "disk=t2") || strings.Contains(s, "not recorded") {
		t.Errorf("the log:\n%s", s)
	}
}
