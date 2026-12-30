package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestACopyThatRottedIsNoEditOnceEveryCopyIsTouched(t *testing.T) {
	dated := time.Unix(1700000000, 0)
	chmod := func(p string) error { return os.Chmod(p, 0o600) }
	touch := func(p string) error {
		now := unix.Timespec{Nsec: unix.UTIME_NOW}
		return unix.UtimesNanoAt(unix.AT_FDCWD, p, []unix.Timespec{now, now}, 0)
	}
	for _, tc := range []struct {
		name  string
		write bool
		touch func(string) error
		state string
	}{
		{"a chmod of every copy", false, chmod, "conflict"},
		{"a touch of every copy", false, touch, "conflict"},
		{"a write then a chmod of every copy", true, chmod, "ok"},
		{"a write then its dates on every copy", true, func(p string) error { return os.Chtimes(p, dated, dated) }, "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			b.write("t1", "A/x.mkv", "a good film")
			b.scan(true)
			b.passesLater(2)
			if tc.write {
				pastTick()
				b.write("t2", "A/x.mkv", "b good film")
			} else {
				b.rot("t2", "A/x.mkv", "b good film")
			}
			pastTick()
			for _, id := range []string{"t1", "t2", "t3"} {
				if err := tc.touch(filepath.Join(b.dirs[id], "media", "A/x.mkv")); err != nil {
					t.Fatal(err)
				}
			}
			b.passesLater(3)
			if state := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = 'A/x.mkv'"); state != tc.state {
				t.Errorf("the file is %s, want %s", state, tc.state)
			}
			kept := "a good film"
			if tc.state == "ok" {
				kept = "b good film"
			}
			for id, want := range map[string]string{"t1": kept, "t2": "b good film", "t3": kept} {
				if got := b.readMedia(id, "A/x.mkv"); got != want {
					t.Errorf("%s: %q, want %q", id, got, want)
				}
			}
		})
	}
}
