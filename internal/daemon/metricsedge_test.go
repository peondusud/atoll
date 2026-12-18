package daemon

import (
	"slices"
	"sync"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/metrics"
)

// measuredDisks is a machine whose every mount has 100 bytes, 40 free, and that counts the mounts it measured.
type measuredDisks struct {
	disks.Machine
	mu       sync.Mutex
	measured []string
}

func (m *measuredDisks) Space(mount string) (capacity, free int64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.measured = append(m.measured, mount)
	return 100, 40, nil
}

// Each disk the check found is recorded in the metrics: in standby only while it is there and in service; its space
// measured only when asked, and only while it is there and not failed (specs.md §23.1).
func TestTheMetricsOfEachDiskFound(t *testing.T) {
	c := bench(t, "[[disk]]\nid = \"t2\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c40\"\nmount = \"/mnt/t2\"\nfs = \"ext4\"\n"+
		"[[disk]]\nid = \"t3\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c41\"\nmount = \"/mnt/t3\"\nfs = \"ext4\"\nstate = \"failed\"\n")
	real, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	m := &measuredDisks{Machine: real}
	rec := metrics.NewRecorder("test")
	l := &loop{opt: &Options{Config: c, Machine: m, Metrics: rec}, disks: map[string]*diskState{
		"t1": {state: disks.Online, standby: true}, "t2": {state: disks.Missing, standby: true}, "t3": {state: disks.Online, standby: true},
	}}
	l.recordConfig()
	l.recordDisks(false)
	if len(m.measured) != 0 {
		t.Errorf("measured unasked: %q", m.measured)
	}
	l.recordDisks(true)
	if !slices.Equal(m.measured, []string{c.Disks[0].Mount}) {
		t.Errorf("measured %q", m.measured)
	}
	rec.Update(func(s *metrics.Snapshot) {
		for id, want := range map[string]bool{"t1": true, "t2": false, "t3": false} {
			if d := s.DiskOf(id); d.Standby != want {
				t.Errorf("%s in standby: %v, want %v", id, d.Standby, want)
			}
		}
		if sp := s.DiskOf("t1").Space; sp == nil || sp.Capacity != 100 || sp.Free != 40 {
			t.Errorf("t1's space %+v", sp)
		}
	})
}

// A pass reads, for the metrics, each disk's last reading of SMART the catalog holds: none of a disk never read, nor of
// one whose record cannot be read (specs.md §23.1).
func TestThePassReadsEachRecordedReadingOfSmart(t *testing.T) {
	l, _ := smartLoop(t, true, false)
	l.opt.Metrics = metrics.NewRecorder("test")
	db, err := catalog.OpenPool(t.Context(), l.set.catalog, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for id, record := range map[string]string{"t1": `{"read_ns":5,"reallocated":8}`, "t3": "{"} {
		if _, err := db.ExecContext(t.Context(), "UPDATE disks SET smart_json = ? WHERE id = ?", record, id); err != nil {
			t.Fatal(err)
		}
	}
	count := l.countForMetrics(t.Context(), db)
	if count == nil {
		t.Fatal("nothing counted")
	}
	if len(count.smart) != 1 || count.smart["t1"] == nil || count.smart["t1"].ReadNS != 5 || count.smart["t1"].Reallocated != 8 {
		t.Errorf("read %+v", count.smart)
	}
}

// A reading of the catalog made at the very time of the daemon's own leaves the daemon's: only a newer one replaces it.
func TestAPassKeepsTheDaemonsReadingOfTheSameTime(t *testing.T) {
	c := bench(t, "")
	rec := metrics.NewRecorder("test")
	l := &loop{opt: &Options{Config: c, Metrics: rec}}
	l.recordConfig()
	rec.Update(func(s *metrics.Snapshot) { s.DiskOf("t1").Smart = &metrics.Smart{ReadNS: 10, Temperature: 30} })
	count := &passCount{counted: &catalog.Counted{}, smart: map[string]*metrics.Smart{"t1": {ReadNS: 10, Temperature: 20}}}
	l.recordPass(100, 200, &jobs.Outcome{}, &passSink{}, count)
	rec.Update(func(s *metrics.Snapshot) {
		if r := s.DiskOf("t1").Smart; r.Temperature != 30 {
			t.Errorf("t1 took the catalog's reading of the same time: %+v", r)
		}
	})
}
