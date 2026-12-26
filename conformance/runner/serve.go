package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	realClock  = "real"
	serveWait  = 20 * time.Second
	servedLook = 10 * time.Millisecond
	devFuse    = "/dev/fuse"
	notifyEnv  = "NOTIFY_SOCKET"
	ready      = "READY=1"

	exitCrashed = 137
)

var errNeedsFuse = errors.New("it needs FUSE")

var errnos = map[string]syscall.Errno{
	"EACCES": syscall.EACCES, "EBUSY": syscall.EBUSY, "ECONNABORTED": syscall.ECONNABORTED, "EEXIST": syscall.EEXIST, "EINVAL": syscall.EINVAL, "EIO": syscall.EIO, "EISDIR": syscall.EISDIR,
	"ENOENT": syscall.ENOENT, "ENOSPC": syscall.ENOSPC, "ENOTDIR": syscall.ENOTDIR, "ENOTEMPTY": syscall.ENOTEMPTY,
	"EPERM": syscall.EPERM, "EROFS": syscall.EROFS, "EXDEV": syscall.EXDEV,
}

type served struct {
	cmd    *exec.Cmd
	said   bytes.Buffer
	exited chan struct{}
}

func checkServed(s *scenario, st *step) error {
	switch {
	case st.At != "" && st.Disk != "":
		return errors.New("a disk and at: one of the two")
	case st.Errno != "" && errnos[st.Errno] == 0:
		return fmt.Errorf("errno: %q is no name the runner knows", st.Errno)
	case (st.Do == "serve" || st.Do == "unserve" || st.At != "") && !s.Fuse:
		return errors.New("a view served in a scenario without fuse")
	case (st.Do == "serve" || st.Do == "unserve") && st.At == "":
		return errors.New("no at")
	case st.Do == "unserve" && st.Kill && st.Exit != 0:
		return errors.New("exit with kill: a process killed has none")
	case st.At != "":
		return checkSystemName(st.At)
	}
	return nil
}

func canServe() error {
	f, err := os.OpenFile(devFuse, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("%w: %w", errNeedsFuse, err)
	}
	_ = f.Close()
	if os.Geteuid() == 0 {
		return nil
	}
	if _, err := exec.LookPath("fusermount3"); err != nil {
		return fmt.Errorf("%w: neither root nor fusermount3", errNeedsFuse)
	}
	return nil
}

func (b *sandbox) arguments(s *step) ([]string, error) {
	args := make([]string, 0, len(s.Args)+2)
	if b.s.Config != nil {
		args = append(args, "--config", b.configPath())
	}
	for _, raw := range s.Args {
		arg, err := b.argument(raw)
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
	}
	return args, nil
}

func (b *sandbox) environment() []string {
	return append(append(os.Environ(), b.env...), controlEnv+"="+b.controlPath(), "TZ=UTC")
}

func (b *sandbox) serve(s *step) (err error) {
	if b.served[s.At] != nil {
		return fmt.Errorf("a view is served at %q already", s.At)
	}
	b.crashAt = s.CrashAt
	err = b.writeControl()
	b.crashAt = ""
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, b.writeControl()) }()
	at := filepath.Join(b.dir, s.At)
	if err := os.MkdirAll(at, 0o755); err != nil {
		return err
	}
	args, err := b.arguments(s)
	if err != nil {
		return err
	}
	socket := &net.UnixAddr{Name: filepath.Join(b.dir, "notify.sock"), Net: "unixgram"}
	told, err := net.ListenUnixgram(socket.Net, socket)
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	defer func() { err = errors.Join(err, told.Close(), os.Remove(socket.Name)) }()
	v := &served{cmd: commandOf(b.bin, args...), exited: make(chan struct{})}
	v.cmd.Dir, v.cmd.Env = b.dir, append(b.environment(), notifyEnv+"="+socket.Name)
	v.cmd.Stdout, v.cmd.Stderr = &v.said, &v.said
	if err := v.cmd.Start(); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	b.served[s.At] = v
	go func() {
		_ = v.cmd.Wait()
		close(v.exited)
	}()
	state := make([]byte, 4096)
	for end := time.Now().Add(serveWait); time.Now().Before(end); {
		select {
		case <-v.exited:
			delete(b.served, s.At)
			return fmt.Errorf("serve: it stopped, exit code %d: %s", v.cmd.ProcessState.ExitCode(), v.said.String())
		default:
		}
		if err := told.SetReadDeadline(time.Now().Add(servedLook)); err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		n, err := told.Read(state)
		if errors.Is(err, os.ErrDeadlineExceeded) || err == nil && !slices.Contains(strings.Split(string(state[:n]), "\n"), ready) {
			continue
		}
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		if mounted, err := isMounted(at); err != nil || mounted {
			return err
		}
		return fmt.Errorf("serve: ready with nothing mounted at %q", s.At)
	}
	return fmt.Errorf("serve: not ready within %s", serveWait)
}

func commandOf(bin string, args ...string) *exec.Cmd {
	return exec.Command(bin, args...) //nolint:gosec,noctx // the binary under test, stopped by unserve
}

func isMounted(at string) (bool, error) {
	table, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(string(table)) {
		if fields := strings.Fields(line); len(fields) > 4 && fields[4] == at {
			return true, nil
		}
	}
	return false, nil
}

func (b *sandbox) unserve(s *step) error {
	v := b.served[s.At]
	if v == nil {
		return fmt.Errorf("nothing is served at %q", s.At)
	}
	delete(b.served, s.At)
	at := filepath.Join(b.dir, s.At)
	if s.Kill {
		v.stop(at)
		return nil
	}
	crashed := s.Exit == exitCrashed
	if !crashed {
		if err := v.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			return fmt.Errorf("unserve: %w", err)
		}
	}
	select {
	case <-v.exited:
	case <-time.After(serveWait):
		v.stop(at)
		return fmt.Errorf("unserve: it runs still after %s: %s", serveWait, v.said.String())
	}
	if code := v.cmd.ProcessState.ExitCode(); code != s.Exit {
		return fmt.Errorf("unserve: exit code %d, want %d: %s", code, s.Exit, v.said.String())
	}
	mounted, err := isMounted(at)
	if err == nil && mounted {
		v.stop(at)
		if crashed {
			return nil
		}
		return fmt.Errorf("unserve: it left its mount at %q", s.At)
	}
	return err
}

func (v *served) stop(at string) {
	_ = v.cmd.Process.Kill()
	<-v.exited
	for {
		if mounted, err := isMounted(at); err != nil || !mounted {
			return
		}
		if syscall.Unmount(at, syscall.MNT_DETACH) != nil && exec.Command("fusermount3", "-u", "-z", at).Run() != nil { //nolint:gosec,noctx // the runner's own mount
			return
		}
	}
}

func (b *sandbox) stopAll() {
	for name, v := range b.served {
		v.stop(filepath.Join(b.dir, name))
		delete(b.served, name)
	}
}
