//go:build loopdev

package loopdev

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// inQemu says whether the tests run in test/qemu's guest, which sets ATOLL_QEMU.
func inQemu() bool { return os.Getenv("ATOLL_QEMU") != "" }

// lack skips a test for want of what the machine does not have: root, a tool, a module, the binary make qemu-build
// makes. In test/qemu's guest, where run.sh installs all of it and the tests run as root, it fails instead: the guest
// is the only home of the USB drops, the NTFS drivers, the names corpus and break glass, and a skip there would read
// as their pass (TODO.md, 2026-12-12).
func lack(t *testing.T, format string, args ...any) {
	t.Helper()
	why := fmt.Sprintf(format, args...)
	if inQemu() {
		t.Fatalf("%s, in the qemu guest: test/qemu/run.sh installs it", why)
	}
	skipped(t, "%s", why)
}

// lackBefore skips a test for want of what a kernel has from major.minor on. In the qemu guest, a kernel that should
// have it fails the test.
func lackBefore(t *testing.T, major, minor int, format string, args ...any) {
	t.Helper()
	why := fmt.Sprintf(format, args...)
	if inQemu() && kernelAtLeast(t, major, minor) {
		t.Fatalf("%s, on a kernel %d.%d or later in the qemu guest", why, major, minor)
	}
	skipped(t, "%s", why)
}

// skipped skips a test for a reason that holds by design, or for what a kernel or a volume did, and says so on the
// standard error as well: a run without -v, as test/qemu's, then lists every skip, each on a line that begins with
// ATOLL-SKIP.
func skipped(t *testing.T, format string, args ...any) {
	t.Helper()
	why := fmt.Sprintf(format, args...)
	fmt.Fprintf(os.Stderr, "ATOLL-SKIP %s: %s\n", t.Name(), why)
	t.Skip(why)
}

// kernelAtLeast says whether the running kernel is major.minor or later, as /proc/sys/kernel/osrelease says it.
func kernelAtLeast(t *testing.T, major, minor int) bool {
	t.Helper()
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		t.Fatal(err)
	}
	have, ok := parseRelease(strings.TrimSpace(string(data)))
	if !ok {
		t.Fatalf("a kernel release this test cannot read: %q", data)
	}
	return have[0] > major || have[0] == major && have[1] >= minor
}

// parseRelease reads the major and minor numbers of a kernel release, 6.12 of "6.12.121+deb13-amd64".
func parseRelease(release string) ([2]int, bool) {
	parts := strings.SplitN(release, ".", 3)
	if len(parts) < 2 {
		return [2]int{}, false
	}
	minor := parts[1]
	if i := strings.IndexFunc(minor, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		minor = minor[:i]
	}
	a, err1 := strconv.Atoi(parts[0])
	b, err2 := strconv.Atoi(minor)
	return [2]int{a, b}, err1 == nil && err2 == nil
}

func TestParseRelease(t *testing.T) {
	for release, want := range map[string][2]int{
		"6.12.121+deb13-amd64": {6, 12},
		"7.3.8-070308-generic": {7, 3},
		"7.1-rc2":              {7, 1},
		"6.1.0-28-cloud-amd64": {6, 1},
		"10.0.0":               {10, 0},
	} {
		if got, ok := parseRelease(release); !ok || got != want {
			t.Errorf("%s: %v, %v, want %v", release, got, ok, want)
		}
	}
	for _, release := range []string{"", "7", "x.y"} {
		if _, ok := parseRelease(release); ok {
			t.Errorf("%q read", release)
		}
	}
}
