//go:build loopdev

package loopdev

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var (
	scaleFiles = flag.Int("atoll.scale", 0, "run TestScale with this many files a disk; 0 skips it")
	scaleOTLP  = flag.Bool("atoll.scale-otlp", false, "with -atoll.scale, export the metrics and the log over OTLP/HTTP every second")
)

// TestScale measures, at -atoll.scale files a disk on two disks, what grows with the pool and no other test reaches
// (specs.md §26): the first pass, which finds every copy of a catalog that knows none, as the daemon's first does; a
// scan after it; reading the hash of every copy, and a pass then, with nothing left to do; atoll status, with no strict
// setting and with a strict rule, for which it plans the whole pool to give bytes_placed; and with the link guard, the
// first pass, which makes a link for each copy, a pass after it, and the pass that removes them once the guard is off.
// Each is logged with the memory the process holds then, and the most it held during that step: resident, of which
// what the Go runtime held, which the soft limit bounds, and what the heap held live after a collection, which no
// limit can lower. In qemu without KVM every instruction is emulated: the times say how each grows, not what a machine
// takes. With -atoll.scale-otlp, every step runs with the export of §23.2 on (exportEverySecond).
func TestScale(t *testing.T) {
	needRoot(t)
	if *scaleFiles <= 0 {
		skipped(t, "-atoll.scale is not set")
	}
	more := ""
	if *scaleOTLP {
		more = exportEverySecond(t)
	}
	n := *scaleFiles
	v := sizedVolume(t, n)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newPassBenchKept(t, sizedVolume(t, n), v, at, benchGuards, more)
	start := time.Now()
	for i := range n {
		for _, top := range []string{b.keep, at} {
			write(t, top, fmt.Sprintf("set/%03d/%d.mkv", i%100, i), fmt.Sprintf("film %d", i))
		}
	}
	t.Logf("%d files written on each disk in %v", n, time.Since(start).Round(time.Second))
	measure := func(what string, allowed []int, args ...string) []byte {
		t.Helper()
		began := time.Now()
		code, stdout, stderr, peak := measured(t, b.file, append(args, "--json")...)
		if !slices.Contains(allowed, code) {
			t.Fatalf("%s: exit %d: %.2000s%.2000s", what, code, stdout, stderr)
		}
		size := int64(0)
		for _, name := range []string{b.catalog, b.catalog + "-wal"} {
			if info, err := os.Stat(name); err == nil {
				size += info.Size()
			}
		}
		t.Logf("%s: %v; resident at most %.1f MiB, catalog %.1f MiB", what, time.Since(began).Round(time.Millisecond), float64(peak)/(1<<20), float64(size)/(1<<20))
		return stdout
	}
	pass := func(what string) passOutcome {
		t.Helper()
		var out passOutcome
		mustDo(t, json.Unmarshal(measure(what, []int{exitDone, exitPartial}, "daemon", "--until-idle"), &out))
		return out
	}
	pass("the first pass, which finds every copy")
	measure("a scan with every copy known", []int{exitDone}, "scan")
	measure("a scan that reads every copy", []int{exitDone}, "scan", "--full")
	if out := pass("a pass with nothing to do"); len(out.Decisions) != 0 {
		t.Errorf("%d decisions", len(out.Decisions))
	}
	status := func(what string) {
		t.Helper()
		var s struct {
			Files  int   `json:"files_total"`
			Bytes  int64 `json:"bytes_total"`
			Placed int64 `json:"bytes_placed"`
		}
		mustDo(t, json.Unmarshal(measure(what, []int{exitDone}, "status"), &s))
		if s.Files != n || s.Placed != s.Bytes {
			t.Errorf("%s: %+v", what, s)
		}
	}
	status("atoll status")
	b.reconfigure("[[rule]]\nlabel = \"usb\"\npath = \"**\"\ntags = [\"usb\"]\ntags_mode = \"strict\"\n")
	status("atoll status with a strict rule, its plan of the pool included")
	b.reconfigure("[trash]\nlink_guard = true\n")
	pass("the first pass with the link guard, which makes a link for each copy")
	for _, top := range []string{b.keep, at} {
		links, err := os.ReadDir(filepath.Join(top, "Atoll", "links"))
		mustDo(t, err)
		if len(links) != n {
			t.Errorf("%s: %d links for %d copies", top, len(links), n)
		}
	}
	pass("a pass with the link guard")
	b.reconfigure("")
	pass("the pass that removes the links, the guard off")
	for _, top := range []string{b.keep, at} {
		if _, err := os.Stat(filepath.Join(top, "Atoll", "links")); !os.IsNotExist(err) {
			t.Errorf("%s: the links folder stays: %v", top, err)
		}
	}
}

// exportEverySecond turns on, for the rest of a test, what [telemetry] turns on in the daemon with otlp_metrics,
// otlp_logs and otlp_interval = "1s", its shortest (specs.md §23.2): the metrics and the log sent over OTLP/HTTP, the
// process's log through the export's handler, every record queued for the collector. The collector is a server in
// the test's own process that reads each request and keeps nothing, so that the process's memory holds what the export
// holds, as the daemon's would, and what the server reads of one request at a time besides.
func exportEverySecond(t *testing.T) string {
	t.Helper()
	var requests, bytes atomic.Int64
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		requests.Add(1)
		bytes.Add(n)
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(func() {
		collector.Close()
		t.Logf("the export sent %d requests, %.1f MiB", requests.Load(), float64(bytes.Load())/(1<<20))
	})
	return fmt.Sprintf("[telemetry]\notlp_endpoint = %q\notlp_metrics = true\notlp_logs = true\notlp_interval = \"1s\"\n", collector.URL)
}

func measured(t *testing.T, file string, args ...string) (code int, stdout []byte, stderr string, peak int64) {
	t.Helper()
	needAtoll(t)
	cmd := exec.CommandContext(t.Context(), atollBinary, append([]string{"--config", file}, args...)...) //nolint:gosec // the binary under test
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		peak = usage.Maxrss << 10
	}
	return cmd.ProcessState.ExitCode(), []byte(out.String()), errs.String(), peak
}
