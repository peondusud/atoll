//go:build conformance

package disks

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/fsx"
)

type controlMachine struct {
	CrashAt    string        `json:"crash_at"`
	StopAt     string        `json:"stop_at"`
	Ahead      string        `json:"ahead"`
	Calls      []controlCall `json:"calls"`
	CheckEvery string        `json:"check_every"`
	UPSEvery   string        `json:"ups_every"`
	UPSDead    string        `json:"ups_dead"`
}

type controlCall struct {
	Mount  string   `json:"mount"`
	Calls  []string `json:"calls"`
	Name   string   `json:"name"`
	Suffix string   `json:"suffix"`
	Nth    int      `json:"nth"`
	Error  string   `json:"error"`
	Stop   bool     `json:"stop"`
}

type staged struct {
	machine
	control *controlMachine
	ahead   time.Duration
	mu      *sync.Mutex
	stopped *bool
	seen    []int
}

func newStaged(c *controlMachine) (Machine, error) {
	s := &staged{machine: realMachine(), control: c, mu: &sync.Mutex{}, stopped: new(bool), seen: make([]int, len(c.Calls))}
	if c.Ahead != "" {
		ahead, err := time.ParseDuration(c.Ahead)
		if err != nil {
			return nil, fmt.Errorf("control file: %w", err)
		}
		s.ahead = ahead
	}
	for _, call := range c.Calls {
		if call.Error != "" && errnoOf(call.Error) == 0 {
			return nil, fmt.Errorf("control file: no error %q", call.Error)
		}
	}
	return s, nil
}

func errnoOf(name string) unix.Errno {
	for e := unix.Errno(1); e < 134; e++ {
		if unix.ErrnoName(e) == name {
			return e
		}
	}
	return 0
}

func (s *staged) Now() int64 { return s.machine.Now() + s.ahead.Nanoseconds() }

func (s *staged) Checkpoint(point string) {
	switch point {
	case s.control.CrashAt:
		os.Exit(crashExit)
	case s.control.StopAt:
		s.mu.Lock()
		first := !*s.stopped
		*s.stopped = true
		s.mu.Unlock()
		if first {
			stopSelf()
		}
	}
}

func stopSelf() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_ = unix.Tgkill(os.Getpid(), unix.Gettid(), unix.SIGSTOP)
}

func (s *staged) OpenTop(mount string) (fsx.Dir, error) {
	top, err := s.machine.OpenTop(mount)
	if err != nil {
		return nil, err
	}
	return fsx.Fault(top, func(call, name string) error { return s.answer(mount, call, name) }), nil
}

func (s *staged) answer(mount, call, name string) error {
	for i := range s.control.Calls {
		c := &s.control.Calls[i]
		if c.Mount != mount || !slices.Contains(c.Calls, call) || c.Name != "" && c.Name != name || !strings.HasSuffix(name, c.Suffix) {
			continue
		}
		s.mu.Lock()
		s.seen[i]++
		due := c.Nth == 0 || c.Nth == s.seen[i]
		s.mu.Unlock()
		if !due {
			continue
		}
		if c.Stop {
			stopSelf()
		}
		if c.Error != "" {
			return errnoOf(c.Error)
		}
	}
	return nil
}

type Periods struct {
	Check, UPS, UPSDead time.Duration
}

func StagedPeriods() (Periods, error) {
	var p Periods
	c, err := readControl()
	if err != nil || c.Machine == nil {
		return p, err
	}
	for text, to := range map[*string]*time.Duration{&c.Machine.CheckEvery: &p.Check, &c.Machine.UPSEvery: &p.UPS, &c.Machine.UPSDead: &p.UPSDead} {
		if *text == "" {
			continue
		}
		if *to, err = time.ParseDuration(*text); err != nil {
			return p, fmt.Errorf("control file: %w", err)
		}
	}
	return p, nil
}
