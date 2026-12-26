//go:build loopdev

package loopdev

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	stagedBinary = "/usr/local/bin/atoll-staged"
	controlEnv   = "ATOLL_CONFORMANCE"
	crashExit    = 137
)

type stage struct {
	CrashAt    string       `json:"crash_at,omitempty"`
	StopAt     string       `json:"stop_at,omitempty"`
	Ahead      string       `json:"ahead,omitempty"`
	Calls      []stagedCall `json:"calls,omitempty"`
	CheckEvery string       `json:"check_every,omitempty"`
	UPSEvery   string       `json:"ups_every,omitempty"`
	UPSDead    string       `json:"ups_dead,omitempty"`
}

type stagedCall struct {
	Mount  string   `json:"mount"`
	Calls  []string `json:"calls"`
	Name   string   `json:"name,omitempty"`
	Suffix string   `json:"suffix,omitempty"`
	Nth    int      `json:"nth,omitempty"`
	Error  string   `json:"error,omitempty"`
	Stop   bool     `json:"stop,omitempty"`
}

type process struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdout bytes.Buffer
	stderr logged
	exited chan struct{}
	err    error
}

type logged struct {
	mu    sync.Mutex
	text  bytes.Buffer
	lines func(line []byte)
}

func (l *logged) read(r io.Reader) {
	in := bufio.NewReader(r)
	for {
		line, err := in.ReadBytes('\n')
		if len(line) > 0 {
			_, _ = os.Stderr.Write(line)
			l.mu.Lock()
			l.text.Write(line)
			l.mu.Unlock()
			if l.lines != nil {
				l.lines(line)
			}
		}
		if err != nil {
			return
		}
	}
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func (b *passBench) startStaged(s *stage, lines func([]byte), before []string, args ...string) *process {
	b.t.Helper()
	bin, env := atollBinary, []string(nil)
	if s != nil {
		bin = stagedBinary
		control, err := json.Marshal(map[string]any{"machine": s})
		mustDo(b.t, err)
		file := filepath.Join(b.t.TempDir(), "control.json")
		mustDo(b.t, os.WriteFile(file, control, 0o644))
		mustDo(b.t, os.Chmod(filepath.Dir(file), 0o755))
		env = []string{controlEnv + "=" + file}
	}
	if _, err := os.Stat(bin); err != nil {
		lack(b.t, "no %s: make qemu-build builds it, and test/qemu/run.sh puts it there", bin)
	}
	all := append(append(slices.Clone(before), bin, "--config", b.file), args...)
	p := &process{t: b.t, cmd: exec.CommandContext(context.Background(), all[0], all[1:]...), exited: make(chan struct{})} //nolint:gosec // the binary under test
	p.stderr.lines = lines
	p.cmd.Env = append(append(os.Environ(), b.env...), env...)
	p.cmd.Stdout = &p.stdout
	errs, w, err := os.Pipe()
	mustDo(b.t, err)
	p.cmd.Stderr = w
	mustDo(b.t, p.cmd.Start())
	mustDo(b.t, w.Close())
	read := make(chan struct{})
	go func() {
		p.stderr.read(errs)
		_ = errs.Close()
		close(read)
	}()
	go func() {
		p.err = p.cmd.Wait()
		<-read
		close(p.exited)
	}()
	b.t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.exited
	})
	return p
}

func (p *process) over() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

func (p *process) stopped() bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(p.cmd.Process.Pid) + "/stat")
	if err != nil {
		return false
	}
	_, rest, _ := strings.Cut(string(data), ") ")
	return strings.HasPrefix(rest, "T")
}

func (p *process) wait(within time.Duration) int {
	p.t.Helper()
	select {
	case <-p.exited:
	case <-time.After(within):
		p.t.Fatalf("still running after %v: %s", within, p.stderr.String())
	}
	var exit *exec.ExitError
	switch {
	case p.err == nil:
		return exitDone
	case errors.As(p.err, &exit):
		return exit.ExitCode()
	}
	p.t.Fatalf("%v", p.err)
	return -1
}

func (p *process) actStopped(acts ...func()) int {
	p.t.Helper()
	done := 0
	for end := time.Now().Add(5 * time.Minute); time.Now().Before(end) && !p.over(); time.Sleep(time.Millisecond) {
		if !p.stopped() {
			continue
		}
		if done < len(acts) {
			acts[done]()
		}
		done++
		mustDo(p.t, p.cmd.Process.Signal(syscall.SIGCONT))
	}
	p.wait(time.Second)
	return done
}

func (b *passBench) passStaged(s stage, acts ...func()) *passOutcome {
	b.t.Helper()
	p := b.startStaged(&s, nil, nil, "daemon", "--until-idle", "--json")
	p.actStopped(acts...)
	out := &passOutcome{}
	code := p.wait(time.Second)
	if err := json.Unmarshal(p.stdout.Bytes(), out); err != nil {
		b.t.Fatalf("a pass, exit %d: %v: %s%s", code, err, p.stdout.String(), p.stderr.String())
	}
	out.Partial, out.Held = code == exitPartial, code == exitHeld
	return out
}

func (b *passBench) replicateStaged(s stage, path string, acts ...func()) []copyItem {
	b.t.Helper()
	p := b.startStaged(&s, nil, nil, "replicate", "--now", "--json", path)
	p.actStopped(acts...)
	var out struct {
		Copies []copyItem `json:"copies"`
	}
	code := p.wait(time.Second)
	if err := json.Unmarshal(p.stdout.Bytes(), &out); err != nil {
		b.t.Fatalf("replicate, exit %d: %v: %s%s", code, err, p.stdout.String(), p.stderr.String())
	}
	return out.Copies
}

func (b *passBench) crashing(point string, args ...string) {
	b.t.Helper()
	p := b.startStaged(&stage{CrashAt: point}, nil, nil, args...)
	if code := p.wait(5 * time.Minute); code != crashExit {
		b.t.Fatalf("it did not stop at %s: exit %d: %s%s", point, code, p.stdout.String(), p.stderr.String())
	}
}

const (
	becauseStart  = "start"
	becauseGone   = "gone"
	becauseBack   = "back"
	becauseEvents = "events"
)

type passSeen struct {
	because []string
	walks   []string
	whole   bool
	held    bool
	lost    []string
}

func (p passSeen) walked(id string) bool { return p.whole || slices.Contains(p.walks, id) }

type logLine struct {
	Body       string `json:"Body"`
	Attributes struct {
		Because []string  `json:"because"`
		Walks   *[]string `json:"walks"`
		Held    bool      `json:"held"`
		Disk    string    `json:"disk"`
	} `json:"Attributes"`
}

type daemonProcess struct {
	*process
	passes chan passSeen
}

func (b *passBench) startDaemon(s *stage) *daemonProcess {
	b.t.Helper()
	passes := make(chan passSeen, 1024)
	var begun passSeen
	p := b.startStaged(s, func(line []byte) {
		var l logLine
		if json.Unmarshal(line, &l) != nil {
			return
		}
		switch l.Body {
		case "a pass begins":
			begun = passSeen{because: l.Attributes.Because, whole: l.Attributes.Walks == nil}
			if l.Attributes.Walks != nil {
				begun.walks = *l.Attributes.Walks
			}
		case "a disk went missing":
			begun.lost = append(begun.lost, l.Attributes.Disk)
		case "a pass ended":
			begun.held = l.Attributes.Held
			passes <- begun
		}
	}, nil, "daemon")
	return &daemonProcess{process: p, passes: passes}
}

func (p *process) end() {
	p.t.Helper()
	if p.over() {
		return
	}
	mustDo(p.t, p.cmd.Process.Signal(syscall.SIGTERM))
	if code := p.wait(30 * time.Second); code != exitDone {
		p.t.Errorf("it stopped with %d: %s", code, p.stderr.String())
	}
}

func overFstab(t *testing.T, fstab string) {
	t.Helper()
	if _, err := os.Stat(fstab); errors.Is(err, os.ErrNotExist) {
		mustDo(t, os.WriteFile(fstab, nil, 0o644))
	}
	must(t, "mount", "--bind", fstab, "/etc/fstab")
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "umount", "/etc/fstab").Run() })
}

func errorOf(p *process) error {
	code := p.wait(10 * time.Second)
	if code == exitDone {
		return nil
	}
	return fmt.Errorf("exit %d: %s", code, p.stderr.String())
}

type served struct{ p *process }

func (s *served) stop() { _ = s.p.cmd.Process.Signal(syscall.SIGTERM) }

func (s *served) wait() error { return errorOf(s.p) }

func serveReadonly(t *testing.T, b *passBench, point string) (*served, error) {
	t.Helper()
	return serveView(t, b, point, false)
}

func serveView(t *testing.T, b *passBench, point string, writes bool) (*served, error) {
	t.Helper()
	return serveStaged(t, b, point, writes, stage{}, nil)
}

func serveStaged(t *testing.T, b *passBench, point string, writes bool, s stage, onStop func()) (*served, error) {
	t.Helper()
	if s.CheckEvery == "" {
		s.CheckEvery = "100ms"
	}
	p, ready := b.startView(point, writes, &s, nil)
	if onStop != nil {
		go func() {
			for ; !p.over(); time.Sleep(time.Millisecond) {
				if p.stopped() {
					onStop()
					_ = p.cmd.Process.Signal(syscall.SIGCONT)
				}
			}
		}()
	}
	select {
	case <-ready:
		return &served{p}, nil
	case <-p.exited:
		return nil, errorOf(p)
	case <-time.After(20 * time.Second):
		_ = p.cmd.Process.Kill()
		return nil, errors.New("atoll mount did not mount the view")
	}
}

var viewTable = regexp.MustCompile(`(?m)^\[view\]\n(?:engine = [^\n]*\n)?((?:[a-z_]+ = [^\n]*\n)*?)mount = [^\n]*\n`)

func (b *passBench) startView(point string, writes bool, s *stage, before []string) (*process, <-chan struct{}) {
	b.t.Helper()
	vb, args := *b, []string{"mount"}
	if writes {
		text, err := os.ReadFile(b.file)
		mustDo(b.t, err)
		table := viewTable.FindSubmatchIndex(text)
		if table == nil {
			b.t.Fatalf("no [view] in %s", text)
		}
		served := slices.Concat(text[:table[0]], fmt.Appendf(nil, "[view]\nengine = \"atoll\"\nmount = %q\n", point), text[table[2]:table[3]], text[table[1]:])
		vb.file = filepath.Join(filepath.Dir(b.file), "view.toml")
		mustDo(b.t, os.WriteFile(vb.file, served, 0o644))
	} else {
		args = append(args, point)
	}
	socket := filepath.Join(b.t.TempDir(), "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	mustDo(b.t, err)
	mustDo(b.t, os.Chmod(filepath.Dir(socket), 0o755))
	mustDo(b.t, os.Chmod(socket, 0o666))
	vb.env = append(slices.Clone(b.env), "NOTIFY_SOCKET="+socket)
	p := vb.startStaged(s, nil, before, args...)
	ready := make(chan struct{})
	go func() {
		defer func() { _ = conn.Close() }()
		buf := make([]byte, 4096)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				return
			}
			if strings.Contains(string(buf[:n]), "READY=1") {
				close(ready)
				return
			}
		}
	}()
	go func() {
		<-p.exited
		_ = conn.Close()
	}()
	b.t.Cleanup(func() { _ = syscall.Unmount(point, syscall.MNT_DETACH) })
	return p, ready
}

func mountedView(t *testing.T, b *passBench, point string, writes bool, s *stage, before []string) *process {
	t.Helper()
	p, ready := b.startView(point, writes, s, before)
	select {
	case <-ready:
	case <-p.exited:
		t.Fatalf("atoll mount stopped: %v", errorOf(p))
	case <-time.After(20 * time.Second):
		t.Fatalf("atoll mount did not mount the view:\n%s", p.said())
	}
	return p
}

func (p *process) said() string {
	_ = p.cmd.Process.Kill()
	<-p.exited
	return p.stderr.String()
}

func failingMove(mount, name string) []stagedCall {
	return []stagedCall{{Mount: mount, Calls: []string{"rename", "link"}, Name: name, Nth: 1, Error: "EIO"}}
}

const fuseType = "fuse.atoll"

type watchedDaemon struct {
	*daemonProcess
	url string
}

func (b *passBench) startWatched(s stage) *watchedDaemon {
	b.t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a free port, let go at once
	mustDo(b.t, err)
	at := l.Addr().String()
	mustDo(b.t, l.Close())
	b.configure(b.configText + fmt.Sprintf("[metrics]\nlisten = %q\n", at))
	return &watchedDaemon{daemonProcess: b.startDaemon(&s), url: "http://" + at + "/metrics"}
}

func (d *watchedDaemon) metrics() string {
	resp, err := http.Get(d.url) //nolint:noctx // the daemon under test, on this machine
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		return ""
	}
	return string(text)
}

func (d *watchedDaemon) stateOf(id string) string {
	for _, line := range strings.Split(d.metrics(), "\n") {
		if rest, found := strings.CutPrefix(line, fmt.Sprintf("atoll_disk_state{disk=%q,state=", id)); found && strings.HasSuffix(rest, "} 1") {
			return strings.Trim(strings.TrimSuffix(rest, "} 1"), "\"")
		}
	}
	return ""
}

func (d *watchedDaemon) waitState(id, state string) {
	d.t.Helper()
	var last string
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end) && !d.over(); time.Sleep(50 * time.Millisecond) {
		if last = d.stateOf(id); last == state {
			return
		}
	}
	d.t.Fatalf("%s is %q, want %s: %s", id, last, state, d.said())
}

func (d *watchedDaemon) keepsState(id, state string) {
	d.t.Helper()
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if got := d.stateOf(id); got != state {
			d.t.Fatalf("%s became %q, want it %s still: %s", id, got, state, d.said())
		}
	}
}
