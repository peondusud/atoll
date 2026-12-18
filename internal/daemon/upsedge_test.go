package daemon

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ups"
	"github.com/peondusud/atoll/internal/value"
)

// upsConfig is a configuration that reads the UPS at ups@localhost.
func upsConfig(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte("pool_id = \"p\"\n[view]\nmount = \"/srv/pool\"\n[ups]\nenabled = true\nnut = \"ups@localhost\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A dead time of its own is the UPS's, and none gives upsmon's DEADTIME (specs.md §20).
func TestADeadTimeGivenIsKept(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	if p := newPower(quiet, nil, 0, 0); p.dead != upsDead {
		t.Errorf("no dead time: %v, want %v", p.dead, upsDead)
	}
	if p := newPower(quiet, nil, 0, 3*time.Second); p.dead != 3*time.Second {
		t.Errorf("a dead time of 3 s: %v", p.dead)
	}
}

// The configuration read again with the UPS still read gives it no new dead time: a UPS unheard since before stays
// unheard from when it was last heard (specs.md §20).
func TestAReloadGivesAnUnheardUPSNoNewDeadTime(t *testing.T) {
	now := int64(0)
	p := newPower(slog.New(slog.DiscardHandler), func() int64 { return now }, time.Second, 15*time.Second)
	p.read = func(context.Context, value.NUT) (string, error) { return "", errors.New("no answer") }
	c := upsConfig(t)
	p.configure(c)
	now = 10_000_000_000
	p.poll(t.Context())
	p.configure(c)
	now = 15_000_000_000
	p.poll(t.Context())
	if r := p.get(); r != (ups.Reading{Power: ups.Online, Unreachable: true}) {
		t.Errorf("15 s unheard, read again at 10 s: %+v", r)
	}
}

// A reading of a UPS asked about before the configuration was read again is let go: it may be another UPS's.
func TestAReadingFromBeforeAReloadIsLetGo(t *testing.T) {
	p := newPower(slog.New(slog.DiscardHandler), func() int64 { return 0 }, time.Second, 15*time.Second)
	c := upsConfig(t)
	p.read = func(context.Context, value.NUT) (string, error) {
		p.configure(c)
		return "OB DISCHRG", nil
	}
	p.configure(c)
	p.poll(t.Context())
	if r := p.get(); r != (ups.Reading{Power: ups.Online}) {
		t.Errorf("a reading from before the reload kept: %+v", r)
	}
}

// Going on battery, the battery not low, leaves the step under way going: only the battery running low ends it.
func TestOnBatteryTheStepUnderWayGoesOn(t *testing.T) {
	var answer string
	p := newPower(slog.New(slog.DiscardHandler), func() int64 { return 0 }, time.Second, 15*time.Second)
	p.read = func(context.Context, value.NUT) (string, error) { return answer, nil }
	p.configure(upsConfig(t))
	turn, done := p.turn(t.Context())
	defer done()
	answer = "OB DISCHRG"
	p.poll(t.Context())
	if !p.onBattery() {
		t.Fatalf("not on battery: %+v", p.get())
	}
	if turn.Err() != nil {
		t.Error("the step under way ends on battery with the battery not low")
	}
}

// powerLoop is a loop of upsBench's disks with a UPS read as was, its log in said.
func powerLoop(t *testing.T, was ups.Reading, said *syncBuffer) (*loop, *power) {
	t.Helper()
	c, m, _ := upsBench(t, "")
	log := slog.New(slog.NewTextHandler(said, nil))
	p := newPower(log, m.Now, time.Second, 15*time.Second)
	p.mu.Lock()
	p.set(was)
	p.mu.Unlock()
	return &loop{opt: &Options{Config: c, Machine: m}, log: log, power: p, lastPower: was}, p
}

// What the daemon makes of each change of the UPS: on battery from line power, a warning and nothing due; on line
// power again, a pass due at once, whenever one was due; a UPS that cannot be read, or can be again, a pass due too;
// a change of the battery alone, or from a low battery, nothing said of line power (specs.md §20, §23).
func TestWhatEachChangeOfTheUPSMakesDue(t *testing.T) {
	online, battery, low := ups.Reading{Power: ups.Online}, ups.Reading{Power: ups.Battery}, ups.Reading{Power: ups.Low}
	unheard := ups.Reading{Power: ups.Online, Unreachable: true}
	for _, tc := range []struct {
		name     string
		was, now ups.Reading
		said     []string
		unsaid   []string
		due      bool
	}{
		{"on battery", online, battery, []string{"runs on battery"}, []string{"line power again"}, false},
		{"on line power again", battery, online, []string{"line power again"}, []string{"runs on battery"}, true},
		{"low from line power", online, low, nil, []string{"runs on battery", "line power again"}, false},
		{"back to battery from low", low, battery, nil, []string{"runs on battery", "line power again"}, false},
		{"unheard on line power", online, unheard, []string{"cannot be read"}, []string{"runs on battery", "line power again"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var said syncBuffer
			l, p := powerLoop(t, tc.was, &said)
			later := l.opt.Machine.Now() + time.Hour.Nanoseconds()
			l.passDue = &later
			p.mu.Lock()
			p.set(tc.now)
			p.mu.Unlock()
			l.powerChanged()
			for _, s := range tc.said {
				if !strings.Contains(said.String(), s) {
					t.Errorf("the log does not say %q:\n%s", s, said.String())
				}
			}
			for _, s := range tc.unsaid {
				if strings.Contains(said.String(), s) {
					t.Errorf("the log says %q:\n%s", s, said.String())
				}
			}
			if due := *l.passDue < later; due != tc.due {
				t.Errorf("a pass made due at once: %v, want %v", due, tc.due)
			}
		})
	}
}

// slowFlush is upsBench's machine whose disks write out what they hold as write says, by mount, counting each.
type slowFlush struct {
	*folderDisks
	write   func(mount string) error
	mu      sync.Mutex
	flushed map[string]int
}

func (m *slowFlush) OpenTop(mount string) (fsx.Dir, error) {
	top, err := m.folderDisks.OpenTop(mount)
	if err != nil {
		return nil, err
	}
	return &countedFlush{Dir: top, flushed: func() {
		m.mu.Lock()
		m.flushed[mount]++
		m.mu.Unlock()
	}, err: func() error { return m.write(mount) }}, nil
}

func (m *slowFlush) times(mount string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.flushed[mount]
}

// flushLoop is a loop of upsBench's disks, t1 online and t2 as given (nil for no state), whose disks write out as write
// says, waiting wait at most.
func flushLoop(t *testing.T, t2 *diskState, wait time.Duration, write func(string) error, said *syncBuffer) (*loop, *slowFlush, *config.Config) {
	t.Helper()
	c, m, _ := upsBench(t, "")
	slow := &slowFlush{folderDisks: m.folderDisks, write: write, flushed: map[string]int{}}
	states := map[string]*diskState{"t1": {state: disks.Online}}
	if t2 != nil {
		states["t2"] = t2
	}
	return &loop{opt: &Options{Config: c, Machine: slow, FlushWait: wait}, log: slog.New(slog.NewTextHandler(said, nil)), disks: states}, slow, c
}

// As the battery runs low, the daemon writes out each disk the last check found, and no disk missing or never found;
// it waits for each, flushWait when no wait is given, and says which failed (specs.md §20).
func TestALowBatteryWritesOutEachDiskFound(t *testing.T) {
	for _, tc := range []struct {
		name string
		t2   *diskState
	}{
		{"t2 missing", &diskState{state: disks.Missing}},
		{"t2 never found", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var said syncBuffer
			l, m, c := flushLoop(t, tc.t2, time.Second, func(string) error { return nil }, &said)
			l.flush()
			if m.times(c.Disks[0].Mount) != 1 || m.times(c.Disks[1].Mount) != 0 {
				t.Errorf("written out: t1 %d, t2 %d times", m.times(c.Disks[0].Mount), m.times(c.Disks[1].Mount))
			}
			if s := said.String(); !strings.Contains(s, "the disks wrote out what they held") || strings.Contains(s, "could not write out") {
				t.Errorf("the log:\n%s", s)
			}
		})
	}
	t.Run("t1 missing, before t2", func(t *testing.T) {
		var said syncBuffer
		l, m, c := flushLoop(t, &diskState{state: disks.Online}, time.Second, func(string) error { return nil }, &said)
		l.disks["t1"] = &diskState{state: disks.Missing}
		l.flush()
		if m.times(c.Disks[0].Mount) != 0 || m.times(c.Disks[1].Mount) != 1 {
			t.Errorf("written out: t1 %d, t2 %d times", m.times(c.Disks[0].Mount), m.times(c.Disks[1].Mount))
		}
	})
	t.Run("slow, no wait given", func(t *testing.T) {
		var said syncBuffer
		l, m, c := flushLoop(t, &diskState{state: disks.Online}, 0, func(string) error {
			time.Sleep(200 * time.Millisecond)
			return nil
		}, &said)
		l.flush()
		if m.times(c.Disks[0].Mount) != 1 || m.times(c.Disks[1].Mount) != 1 {
			t.Errorf("written out once flush returned: t1 %d, t2 %d times", m.times(c.Disks[0].Mount), m.times(c.Disks[1].Mount))
		}
		if s := said.String(); !strings.Contains(s, "the disks wrote out what they held") || strings.Contains(s, "in time") {
			t.Errorf("the log:\n%s", s)
		}
	})
	t.Run("one fails", func(t *testing.T) {
		var said syncBuffer
		l, _, _ := flushLoop(t, &diskState{state: disks.Online}, time.Second, func(mount string) error {
			if strings.HasSuffix(mount, "t2") {
				return syscall.EIO
			}
			return nil
		}, &said)
		l.flush()
		if s := said.String(); !strings.Contains(s, "could not write out") || !strings.Contains(s, "disk=t2") || strings.Contains(s, "disk=t1") {
			t.Errorf("the log:\n%s", s)
		}
	})
	t.Run("hung, a wait given", func(t *testing.T) {
		var said syncBuffer
		release := make(chan struct{})
		defer close(release)
		l, _, _ := flushLoop(t, &diskState{state: disks.Online}, 100*time.Millisecond, func(mount string) error {
			if strings.HasSuffix(mount, "t2") {
				<-release
			}
			return nil
		}, &said)
		start := time.Now()
		l.flush()
		if spent := time.Since(start); spent > 10*time.Second {
			t.Errorf("flush waited %v for a hung disk, given 100 ms", spent)
		}
		if s := said.String(); !strings.Contains(s, "did not finish writing out in time") {
			t.Errorf("the log:\n%s", s)
		}
	})
}
