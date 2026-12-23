package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func fuseSteps(list string) string {
	return `{"format_version": 1, "fuse": true, "steps": [` + list + `]}`
}

func TestRefusingAServedView(t *testing.T) {
	for _, c := range []struct{ note, body, fails string }{
		{"a view without fuse", steps(`{"do": "serve", "at": "pool"}`), "without fuse"},
		{"a step at a view without fuse", steps(`{"do": "mkdir", "at": "pool", "path": "a"}`), "without fuse"},
		{"no at", fuseSteps(`{"do": "serve"}`), "no at"},
		{"no at to stop", fuseSteps(`{"do": "unserve"}`), "no at"},
		{"a disk and at", fuseSteps(`{"do": "mkdir", "disk": "t1", "at": "pool", "path": "a"}`), "one of the two"},
		{"an at below the sandbox", fuseSteps(`{"do": "serve", "at": "a/b"}`), "a/b"},
		{"an errno unknown", fuseSteps(`{"do": "mkdir", "at": "pool", "path": "a", "errno": "ENOPE"}`), "ENOPE"},
		{"an exit with kill", fuseSteps(`{"do": "unserve", "at": "pool", "kill": true, "exit": 1}`), "killed"},
		{"an errno of the binary", fuseSteps(`{"do": "atoll", "errno": "EIO"}`), "does not apply"},
		{"a crash of a view stopped", fuseSteps(`{"do": "unserve", "at": "pool", "crash_at": "moved"}`), "does not apply"},
	} {
		if _, err := parseScenario([]byte(c.body)); err == nil || !strings.Contains(err.Error(), c.fails) {
			t.Errorf("%s: %v, want a failure about %q", c.note, err, c.fails)
		}
	}
	if _, err := parseScenario([]byte(fuseSteps(`{"do": "serve", "at": "pool", "args": ["mount"]}, {"do": "mkdir", "at": "pool", "path": "a", "errno": "EROFS"}, {"do": "unserve", "at": "pool"}`))); err != nil {
		t.Error(err)
	}
}

func servingBox(t *testing.T, script string) *sandbox {
	t.Helper()
	return &sandbox{bin: fakeBinary(t, script), dir: t.TempDir(), s: &scenario{Fuse: true}, hidden: map[string]bool{}, served: map[string]*served{}}
}

func TestAViewThatStopsIsNotServed(t *testing.T) {
	b := servingBox(t, "echo cannot mount; exit 3")
	err := b.serve(&step{Do: "serve", At: "pool"})
	if err == nil || !strings.Contains(err.Error(), "exit code 3") || !strings.Contains(err.Error(), "cannot mount") {
		t.Errorf("%v", err)
	}
	if len(b.served) != 0 {
		t.Errorf("%d views left", len(b.served))
	}
}

func TestStoppingAView(t *testing.T) {
	started := func(t *testing.T, script string) *sandbox {
		b := servingBox(t, script)
		ready := filepath.Join(b.dir, "ready")
		v := &served{cmd: commandOf(b.bin, ready), exited: make(chan struct{})}
		if err := v.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() {
			_ = v.cmd.Wait()
			close(v.exited)
		}()
		b.served["pool"] = v
		for range 500 {
			if _, err := os.Stat(ready); err == nil {
				return b
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the script never said it was ready")
		return nil
	}
	const waits = `trap 'exit 4' TERM; touch "$1"; while :; do sleep 0.01; done`
	if err := started(t, waits).unserve(&step{At: "pool", Exit: 4}); err != nil {
		t.Errorf("the exit code the step gives: %v", err)
	}
	if err := started(t, waits).unserve(&step{At: "pool"}); err == nil || !strings.Contains(err.Error(), "exit code 4, want 0") {
		t.Errorf("another exit code: %v", err)
	}
	b := started(t, waits)
	if err := b.unserve(&step{At: "pool", Kill: true}); err != nil {
		t.Errorf("killed: %v", err)
	}
	if err := b.unserve(&step{At: "pool"}); err == nil || !strings.Contains(err.Error(), "nothing is served") {
		t.Errorf("stopped twice: %v", err)
	}
	gone := started(t, `touch "$1"; exit 137`)
	<-gone.served["pool"].exited
	if err := gone.unserve(&step{At: "pool", Exit: 137}); err != nil {
		t.Errorf("a view that crashed: %v", err)
	}
	left := started(t, waits)
	v := left.served["pool"]
	left.stopAll()
	select {
	case <-v.exited:
	default:
		t.Error("the scenario ended with its view running")
	}
}

func TestAStepAtAView(t *testing.T) {
	b := servingBox(t, "")
	path, to, text := "a.mkv", "b.mkv", "x"
	if err := b.fileStep(&step{Do: "write", At: "pool", Path: &path, Text: &text}); err == nil || !strings.Contains(err.Error(), "nothing is served") {
		t.Errorf("no view: %v", err)
	}
	b.served["pool"] = &served{}
	at := filepath.Join(b.dir, "pool")
	if err := os.Mkdir(at, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := b.fileStep(&step{Do: "write", At: "pool", Path: &path, Text: &text}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(at, "a.mkv")); err != nil || string(got) != "x" {
		t.Errorf("%q, %v", got, err)
	}
	if err := b.fileStep(&step{Do: "rename", At: "pool", Path: &to, To: &path, Errno: "ENOENT"}); err != nil {
		t.Errorf("the error it wants: %v", err)
	}
	if err := b.fileStep(&step{Do: "rename", At: "pool", Path: &path, To: &to, Errno: "EROFS"}); err == nil || !strings.Contains(err.Error(), "want EROFS") {
		t.Errorf("no error where it wants one: %v", err)
	}
	if err := b.fileStep(&step{Do: "delete", At: "pool", Path: &path, Errno: "EROFS"}); err == nil || !strings.Contains(err.Error(), "want EROFS") {
		t.Errorf("another error: %v", err)
	}
	folder := "folder"
	if err := b.fileStep(&step{Do: "mkdir", At: "pool", Path: &folder}); err != nil {
		t.Fatal(err)
	}
	if err := b.fileStep(&step{Do: "rename", At: "pool", Path: &to, To: &folder, Errno: "EISDIR"}); err != nil {
		t.Errorf("a file onto a folder, as rename(2) answers: %v", err)
	}
}

func TestWhatIsMounted(t *testing.T) {
	if yes, err := isMounted("/proc"); err != nil || !yes {
		t.Errorf("/proc: %v, %v", yes, err)
	}
	if yes, err := isMounted(t.TempDir()); err != nil || yes {
		t.Errorf("a folder: %v, %v", yes, err)
	}
}

func TestTheErrnosAreTheKernels(t *testing.T) {
	for name, errno := range errnos {
		if errno == 0 {
			t.Errorf("%s is 0", name)
		}
	}
	if errnos["EROFS"] != syscall.EROFS || errnos["EXDEV"] != syscall.EXDEV {
		t.Error("two names crossed")
	}
}
