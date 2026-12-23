//go:build loopdev

package loopdev

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestDaemonSparesTheDiskNothingChangedOn: once the first pass has walked both disks, a user's file on one calls for a
// pass that walks that disk alone, and copies the file to the other, which it opens for that copy only; the copy's
// own events, Atoll's, call for no pass. A user's file on the other then walks it, and spares the first (specs.md
// §15.13). On a driver watched by a filesystem mark, and on one watched folder by folder.
func TestDaemonSparesTheDiskNothingChangedOn(t *testing.T) {
	needRoot(t)
	for _, tc := range []struct {
		name   string
		fs     fsKind
		driver string
	}{{"xfs", fsXFS, ""}, {"ntfs-3g", fsNTFS, "ntfs-3g"}} {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := newPassBenchWith(t, v, at, "[defaults]\nsettle = \"0s\"\n")
			passes, stop := runDaemon(t, b, filepath.Join(t.TempDir(), "fstab"))
			first := waitPass(t, passes, becauseStart)
			if !first.walked("k") || !first.walked("v") {
				t.Fatalf("the first pass: %+v", first)
			}

			// From another process: what the test's own process writes, the watcher counts as the daemon's, Atoll's.
			must(t, "sh", "-c", "printf 'a film' > '"+filepath.Join(b.keep, "media", "on-k.mkv")+"'")
			p := waitPass(t, passes, becauseEvents)
			if !p.walked("k") || p.walked("v") {
				t.Fatalf("the pass for k's file: %+v", p)
			}
			waitFor(t, "the copy on v", func() bool {
				data, err := os.ReadFile(filepath.Join(at, "media", "on-k.mkv"))
				return err == nil && string(data) == "a film"
			})
			// What Atoll wrote calls for no pass: the next one is the user's file on v.
			time.Sleep(2 * shortDebounce)
			must(t, "sh", "-c", "printf 'another' > '"+filepath.Join(at, "media", "on-v.mkv")+"'")
			for {
				p = waitPass(t, passes, becauseEvents)
				if p.walked("v") {
					break
				}
				t.Errorf("a pass for events before v's file: %+v", p)
			}
			if p.walked("k") {
				t.Errorf("the pass for v's file: %+v", p)
			}
			waitFor(t, "the copy on k", func() bool {
				data, err := os.ReadFile(filepath.Join(b.keep, "media", "on-v.mkv"))
				return err == nil && string(data) == "another"
			})
			stop()
		})
	}
}
