//go:build loopdev

package loopdev

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestReadonlyMount: what atoll mount runs (specs.md §21.2), at a point where views whose process stopped short were
// left mounted: one that died before the kernel's first request was answered, and one killed while it served. Each is
// detached, and the view mounted there reads each file from its original. A second one at the same point is refused
// while the first serves. A disk unmounted is read from no more, a file whose copy in sync another disk holds being
// read from that one (the maintainer, 2026-12-09), and once mounted again is read from its new mount, within a check. A stop unmounts the view; the view unmounted by another process ends it with an
// error; anything else mounted at the point is refused.
func TestReadonlyMount(t *testing.T) {
	needRoot(t)
	v := newVolume(t, fsExt4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newPassBenchWith(t, v, at, "[defaults]\nsettle = \"0s\"\n")
	write(t, b.keep, "Films/A.mkv", "from k")
	write(t, b.at, "Films/B.mkv", "from v")
	b.scan(false)
	catchUp(b)
	b.scan(false)
	// C.mkv has v's copy alone: written once the copies are made, and no pass after it.
	write(t, b.at, "Films/C.mkv", "only v")
	b.scan(false)
	point := mountPoint(t)
	mustDo(t, os.MkdirAll(point, 0o755))

	// Linux 6.12 answers ENOTCONN for a connection whose process never answered, 7.3 ECONNREFUSED.
	deadView(t, point)
	if _, err := os.Stat(point); !errors.Is(err, syscall.ENOTCONN) && !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("a view whose process never answered: %v, want ENOTCONN or ECONNREFUSED", err)
	}
	killed := mountedView(t, b, point, false, nil, nil)
	_ = killed.cmd.Process.Kill()
	<-killed.exited
	// Not a stat, which the kernel answers from its cache for a second.
	if _, err := os.ReadDir(point); !errors.Is(err, syscall.ENOTCONN) {
		t.Fatalf("a view whose process was killed: %v, want ENOTCONN", err)
	}
	first, err := serveReadonly(t, b, point)
	mustDo(t, err)
	if got := mountsAt(t, point); len(got) != 1 || got[0] != fuseType {
		t.Errorf("mounted at the point: %v, want the view alone", got)
	}
	for name, want := range map[string]string{"A.mkv": "from k", "B.mkv": "from v"} {
		if data, err := os.ReadFile(filepath.Join(point, "Films", name)); err != nil || string(data) != want {
			t.Errorf("%s: %q, %v", name, data, err)
		}
	}
	if _, err := serveReadonly(t, b, point); err == nil || !strings.Contains(err.Error(), "another process serves") {
		t.Errorf("a second view at the point: %v", err)
	}

	// v unmounted: C.mkv, whose only copy is v's, fails. B.mkv, whose original is v's copy, is read from k's copy in
	// sync, rather than an error while one is sound (specs.md §21.2; the maintainer, 2026-12-09): until that day's
	// decision was built this test asked EIO of B.mkv, and since then met it only for the moment the kernel still
	// held the node of v's copy once the view presented k's, which the CI's run of 2026-12-10 on Linux 6.12 never
	// met in 5 s. Mounted again, v is read from its new mount.
	must(t, "umount", "-l", at)
	eventually(t, "C.mkv fails with EIO once v is unmounted", func() bool {
		_, err := os.ReadFile(filepath.Join(point, "Films", "C.mkv"))
		return errors.Is(err, syscall.EIO)
	})
	eventually(t, "B.mkv is read from k's copy with v away", func() bool {
		data, err := os.ReadFile(filepath.Join(point, "Films", "B.mkv"))
		return err == nil && string(data) == "from v"
	})
	if data, err := os.ReadFile(filepath.Join(point, "Films", "A.mkv")); err != nil || string(data) != "from k" {
		t.Errorf("A.mkv with v away: %q, %v", data, err)
	}
	must(t, "mount", v.device, at)
	eventually(t, "C.mkv reads once v is mounted again", func() bool {
		data, err := os.ReadFile(filepath.Join(point, "Films", "C.mkv"))
		return err == nil && string(data) == "only v"
	})
	if data, err := os.ReadFile(filepath.Join(point, "Films", "B.mkv")); err != nil || string(data) != "from v" {
		t.Errorf("B.mkv with v mounted again: %q, %v", data, err)
	}

	first.stop()
	if err := first.wait(); err != nil {
		t.Errorf("the view stopped: %v", err)
	}
	if got := mountsAt(t, point); len(got) != 0 {
		t.Errorf("mounted at the point once stopped: %v", got)
	}

	again, err := serveReadonly(t, b, point)
	mustDo(t, err)
	must(t, "umount", point)
	if err := again.wait(); err == nil || !strings.Contains(err.Error(), "the view was unmounted by another process") {
		t.Errorf("the view unmounted by another process: %v", err)
	}

	must(t, "mount", "-t", "tmpfs", "tmpfs", point)
	defer func() { _ = attempt(t, "umount", point) }()
	if _, err := serveReadonly(t, b, point); err == nil || !strings.Contains(err.Error(), "tmpfs is mounted there") {
		t.Errorf("a tmpfs at the point: %v", err)
	}
}

// mountCapabilities are those deploy/atoll-mount.service gives the dedicated user, and no others.
const mountCapabilities = "-all,+sys_admin,+dac_read_search,+dac_override,+chown,+fowner,+fsetid"

// TestReadonlyMountAsTheUnit: the view served as deploy/atoll-mount.service serves it, as another account than root,
// with no supplementary group, the unit's capabilities alone, and no new privileges. It confirms the disks, reading
// their devices, mounts by mount(2), and reads a copy only root may read for root; the kernel refuses that file to
// another account and gives it the others, as the view presents them. SIGTERM unmounts it, with exit 0.
func TestReadonlyMountAsTheUnit(t *testing.T) {
	needRoot(t)
	if _, err := exec.LookPath("setpriv"); err != nil {
		lack(t, "no setpriv")
	}
	v := newVolume(t, fsExt4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newPassBenchWith(t, v, at, "[defaults]\nsettle = \"0s\"\n")
	write(t, b.keep, "Films/A.mkv", "from k")
	write(t, b.at, "Films/secret.mkv", "root's alone")
	mustDo(t, os.Chmod(filepath.Join(b.at, "media", "Films", "secret.mkv"), 0o600))
	b.scan(false)
	catchUp(b)
	b.scan(false)
	// The catalog's folder is the dedicated user's, as StateDirectory makes it; /dev/fuse is open to every account, as
	// udev makes it (50-udev-default.rules), where the guest of test/qemu, which has no udev, gives it to root alone.
	must(t, "chown", "-R", "990:990", filepath.Dir(b.catalog))
	fuse, err := os.Stat("/dev/fuse")
	mustDo(t, err)
	mustDo(t, os.Chmod("/dev/fuse", 0o666))
	t.Cleanup(func() { _ = os.Chmod("/dev/fuse", fuse.Mode().Perm()) })
	// Where another account may reach it, as a media server reaches /srv/pool-ro: a test's own folders are root's alone.
	point, err := os.MkdirTemp("", "atoll-view-")
	mustDo(t, err)
	mustDo(t, os.Chmod(point, 0o755))
	t.Cleanup(func() { _ = os.Remove(point) })

	unit := []string{"setpriv", "--reuid=990", "--regid=990", "--clear-groups", "--no-new-privs",
		"--inh-caps=" + mountCapabilities, "--ambient-caps=" + mountCapabilities, "--bounding-set=" + mountCapabilities, "--"}
	view := mountedView(t, b, point, false, nil, unit)
	for name, want := range map[string]string{"A.mkv": "from k", "secret.mkv": "root's alone"} {
		if data, err := os.ReadFile(filepath.Join(point, "Films", name)); err != nil || string(data) != want {
			t.Errorf("%s, as root: %q, %v", name, data, err)
		}
	}
	other := func(name string) error {
		return attempt(t, "setpriv", "--reuid=991", "--regid=991", "--clear-groups", "cat", filepath.Join(point, "Films", name))
	}
	if err := other("A.mkv"); err != nil {
		t.Errorf("A.mkv, as another account: %v", err)
	}
	if err := other("secret.mkv"); err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Errorf("secret.mkv, as another account: %v, want it refused", err)
	}
	mustDo(t, view.cmd.Process.Signal(syscall.SIGTERM))
	select {
	case <-view.exited:
		if view.err != nil {
			t.Errorf("the view stopped: %v\n%s", view.err, view.stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Errorf("the view did not stop on SIGTERM:\n%s", view.said())
	}
	if got := mountsAt(t, point); len(got) != 0 {
		t.Errorf("mounted at the point once stopped: %v", got)
	}
}

// childFlags is what this test binary gives a child it starts of itself besides what it asks: the folder of its
// coverage counters, when it was built with -cover and given one (test/qemu/run.sh, make test-qemu-cover), so that what
// the child runs counts too; nothing otherwise.
func childFlags() []string {
	if f := flag.Lookup("test.gocoverdir"); f != nil && f.Value.String() != "" {
		return []string{"-test.gocoverdir=" + f.Value.String()}
	}
	return nil
}

// deadView leaves at the point a mount of the view whose process is gone: mounted on a FUSE connection whose only
// descriptor is then closed, which the kernel answers ENOTCONN for.
func deadView(t *testing.T, point string) {
	t.Helper()
	dev, err := os.OpenFile("/dev/fuse", os.O_RDWR, 0)
	mustDo(t, err)
	data := fmt.Sprintf("fd=%d,rootmode=40000,user_id=0,group_id=0", dev.Fd())
	mustDo(t, syscall.Mount("atoll", point, fuseType, syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_RDONLY, data))
	mustDo(t, dev.Close())
	t.Cleanup(func() { _ = syscall.Unmount(point, syscall.MNT_DETACH) })
}

// mountsAt gives the type of each mount at a path, the one on top last.
func mountsAt(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile("/proc/self/mountinfo")
	mustDo(t, err)
	var types []string
	for line := range strings.Lines(string(data)) {
		mount, fs, ok := strings.Cut(line, " - ")
		if fields := strings.Fields(mount); ok && len(fields) > 4 && fields[4] == path {
			types = append(types, strings.Fields(fs)[0])
		}
	}
	return types
}

// eventually waits up to 5 s for a condition, past the kernel's caches of the view and a check of the disks.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Errorf("not within 5 s: %s", what)
}
