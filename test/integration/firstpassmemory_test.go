//go:build integration

package integration

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAPassStaysWithinItsMemory(t *testing.T) {
	if os.Getenv("ATOLL_MEASURE_MEMORY") != "1" {
		t.Skip("ATOLL_MEASURE_MEMORY=1 measures it, in a few minutes")
	}
	const (
		files  = 200000
		rounds = 3
		most   = 200e6
	)
	p := newPool(t, nil)
	for _, d := range poolDisks {
		for i := range files {
			dir := filepath.Join(p.mount(d.id), "media", "films", fmt.Sprintf("%03d", i%100))
			if i < 100 {
				must(t, os.MkdirAll(dir, 0o755))
			}
			must(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.mkv", i)), fmt.Appendf(nil, "film %d", i), 0o644))
		}
	}
	for round := range rounds {
		old, err := filepath.Glob(filepath.Join(p.dir, "catalog.db*"))
		must(t, err)
		for _, file := range old {
			must(t, os.Remove(file))
		}
		p.run(0, "init")
		for _, pass := range []string{"the first pass", "a pass with nothing to do"} {
			if held := p.peak("daemon", "--until-idle"); held > most {
				t.Errorf("round %d: %s held %.1f MiB, past the 200 MB of specs.md §26", round+1, pass, float64(held)/(1<<20))
			} else {
				t.Logf("round %d: %s held %.1f MiB", round+1, pass, float64(held)/(1<<20))
			}
		}
	}
}

func (p *pool) peak(args ...string) int64 {
	p.t.Helper()
	cmd := exec.CommandContext(p.t.Context(), atoll, append([]string{"--config", p.config}, args...)...)
	cmd.Env = p.env()
	cmd.Stdout, cmd.Stderr = io.Discard, os.Stderr
	if err := cmd.Run(); err != nil {
		p.t.Fatalf("atoll %v: %v", args, err)
	}
	usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
	if !ok {
		p.t.Fatal("no usage of the process")
	}
	return usage.Maxrss << 10
}
