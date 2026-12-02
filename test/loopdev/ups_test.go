//go:build loopdev

package loopdev

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/daemon"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
)

// upsd answers each GET VAR with the status the test last set.
type upsd struct {
	mu     sync.Mutex
	status string
	port   int
}

func newUpsd(t *testing.T, status string) *upsd {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	mustDo(t, err)
	t.Cleanup(func() { _ = l.Close() })
	u := &upsd{status: status, port: l.Addr().(*net.TCPAddr).Port}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				for {
					line, err := r.ReadString('\n')
					if err != nil || line == "LOGOUT\n" {
						return
					}
					u.mu.Lock()
					answer := "VAR ups ups.status \"" + u.status + "\"\n"
					u.mu.Unlock()
					if _, err := conn.Write([]byte(answer)); err != nil {
						return
					}
				}
			}()
		}
	}()
	return u
}

func (u *upsd) set(status string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.status = status
}

// sectorsWritten reads what a loop device has written, in sectors of 512 bytes, from its counters.
func sectorsWritten(t *testing.T, device string) int64 {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("/sys/block", filepath.Base(device), "stat"))
	mustDo(t, err)
	fields := strings.Fields(string(data))
	if len(fields) < 7 {
		t.Fatalf("the counters of %s: %q", device, data)
	}
	n, err := strconv.ParseInt(fields[6], 10, 64)
	mustDo(t, err)
	return n
}

// waitWritten waits until a device has written want sectors since from, and says how many it had when it never does.
func waitWritten(t *testing.T, device string, from, want int64) {
	t.Helper()
	var got int64
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if got = sectorsWritten(t, device) - from; got >= want {
			return
		}
	}
	t.Fatalf("never the files written out to %s: %d sectors of %d", device, got, want)
}

// setKernel writes a value to a file of /proc/sys or /sys, and what it read there back once the test ends.
func setKernel(t *testing.T, path, value string) {
	t.Helper()
	was, err := os.ReadFile(path)
	mustDo(t, err)
	mustDo(t, os.WriteFile(path, []byte(value), 0o644))
	t.Cleanup(func() { _ = os.WriteFile(path, was, 0o644) })
}

// holdDirtyPages keeps the kernel's own writeback off the test's files while it runs: neither their age nor how much
// is dirty in all starts it, up to 1 GiB, 2 GiB before a writer waits. Each threshold is a ratio or a byte count, the
// one not zero in force, and writing one zeroes the other: the one in force before is written back once the test ends.
func holdDirtyPages(t *testing.T) {
	t.Helper()
	setKernel(t, "/proc/sys/vm/dirty_expire_centisecs", "360000")
	for _, s := range []struct{ name, bytes string }{{"dirty_background", "1073741824"}, {"dirty", "2147483648"}} {
		ratio, bytes := "/proc/sys/vm/"+s.name+"_ratio", "/proc/sys/vm/"+s.name+"_bytes"
		wasRatio, err := os.ReadFile(ratio)
		mustDo(t, err)
		wasBytes, err := os.ReadFile(bytes)
		mustDo(t, err)
		mustDo(t, os.WriteFile(bytes, []byte(s.bytes), 0o644))
		t.Cleanup(func() {
			if strings.TrimSpace(string(wasBytes)) != "0" {
				_ = os.WriteFile(bytes, wasBytes, 0o644)
				return
			}
			_ = os.WriteFile(ratio, wasRatio, 0o644)
		})
	}
}

// holdDirtyOn keeps for a device 40 % of the background threshold, which the kernel otherwise shares out by what each
// device wrote of late: a device written little to next to others may have a share of a few MiB, past which its
// writeback starts whatever the threshold in all (min_ratio, the kernel's Documentation/ABI/testing/sysfs-class-bdi).
func holdDirtyOn(t *testing.T, device string) {
	t.Helper()
	dev, err := os.ReadFile(filepath.Join("/sys/block", filepath.Base(device), "dev"))
	mustDo(t, err)
	setKernel(t, filepath.Join("/sys/class/bdi", strings.TrimSpace(string(dev)), "min_ratio"), "40")
}

// TestALowBatteryWritesOutRealDisks: the daemon reads a UPS through NUT. With its battery low, it asks each disk to
// write out what its filesystem holds in memory, syncfs(2), on ext4 and XFS: files written there without an fsync,
// which the kernel would hold for 30 s and more, reach both devices at once. Then it does nothing, not even for a new
// file, until line power is back, when it passes as at a start (specs.md §20).
func TestALowBatteryWritesOutRealDisks(t *testing.T) {
	needRoot(t)
	// The kernel's own writeback leaves the films alone: only the daemon's syncfs writes them.
	holdDirtyPages(t)
	loopbackUp(t)

	u := newUpsd(t, "OL")
	kept, v := newVolume(t, names.Ext4), newVolume(t, names.XFS)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newPassBenchKept(t, kept, v, at, benchGuards, fmt.Sprintf("[ups]\nenabled = true\nnut = \"ups@127.0.0.1:%d\"\n", u.port)+
		"[[rule]]\nlabel = \"solo\"\npath = \"solo/**\"\nreplicas = 0\n")
	mustDo(t, b.db.Close())
	passes := make(chan []string, 64)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, daemon.Options{
			Config: b.config, Machine: b.machine, Apply: true, Log: slog.New(slog.NewTextHandler(os.Stderr, nil)),
			CheckEvery: 300 * time.Millisecond, UPSEvery: 100 * time.Millisecond, UPSDead: time.Second,
			OnPass: func(because []string, _ *jobs.Outcome) { passes <- because },
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("the daemon stopped: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("the daemon did not stop")
		}
	})
	wait := func(why string) {
		t.Helper()
		for deadline := time.After(60 * time.Second); ; {
			select {
			case because := <-passes:
				for _, w := range because {
					if w == why {
						return
					}
				}
			case <-deadline:
				t.Fatalf("no pass because %s", why)
			}
		}
	}
	wait(daemon.BecauseStart)

	// 8 MiB on each disk, through the page cache, never synced. Each device is counted before its film is written, so
	// that what the kernel writes of it anyway counts too: counted after, a film the kernel had begun to write could
	// never reach its count, as once in a whole run of test/loopdev on Linux 6.12 (2026-12-02).
	data := strings.Repeat("a film ", 8<<20/7)
	film := int64(len(data)) / 512
	devices := map[string]string{b.keep: kept.device, at: v.device}
	before := map[string]int64{}
	for top, device := range devices {
		holdDirtyOn(t, device)
		before[device] = sectorsWritten(t, device)
		mustDo(t, os.MkdirAll(filepath.Join(top, "media", "solo"), 0o755))
		mustDo(t, os.WriteFile(filepath.Join(top, "media", "solo", "film.mkv"), []byte(data), 0o644))
	}
	// What a device wrote of its film before the battery runs low is the kernel's doing, and leaves the daemon's
	// syncfs unshown: under half of it, a folder and an inode aside.
	for _, device := range devices {
		if early := sectorsWritten(t, device) - before[device]; early >= film/2 {
			t.Fatalf("%s wrote %d sectors of its film's %d before the battery ran low: the kernel's writeback, not the daemon's", device, early, film)
		}
	}
	u.set("OB DISCHRG LB")
	for _, device := range devices {
		waitWritten(t, device, before[device], film)
	}

	// Parked: a new file calls for no pass.
	for len(passes) > 0 {
		<-passes
	}
	write(t, b.keep, "solo/later.mkv", "later")
	select {
	case because := <-passes:
		t.Fatalf("a pass while parked: %v", because)
	case <-time.After(2 * time.Second):
	}
	u.set("OL CHRG")
	wait(daemon.BecauseStart)
}
