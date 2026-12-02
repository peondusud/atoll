//go:build loopdev

package loopdev

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/names"
)

// The swap of two names through <workdir>/tmp/ on each NTFS driver, which cannot exchange them (specs.md §15.12, A
// cycle, §17.2; the maintainer, 2026-12-01): stopped between its steps, and with a file a program saves at one of the
// names right before its first step.

// tmpHolds gives what <workdir>/tmp/ of a disk holds, nothing when it is not there.
func tmpHolds(t *testing.T, top string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(top, "Atoll", "tmp"))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(top, "Atoll", "tmp", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(data)
	}
	return out
}

// swapOnNTFS mounts a volume of a driver, makes the bench's pool, a and d/b on both disks, scanned, swapped by a user
// on the ext4 disk, and runs the pass that finds them moved: the next pass, once the debounce is over, decides the
// renames and swaps the names on the disk under test. It gives the bench and the inodes of a and d/b there.
func swapOnNTFS(t *testing.T, driver string) (b *passBench, inodeA, inodeB string) {
	t.Helper()
	options := driverOptions(t, driver)
	v := newVolume(t, names.NTFS)
	at := mountPoint(t)
	mountVolume(t, v, driver, at, options...)
	b = newPassBench(t, v, at)
	for _, top := range []string{b.keep, at} {
		write(t, top, "a", "file a")
		write(t, top, "d/b", "file b")
	}
	b.scan(true)
	inode := "SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 'v' AND f.lpath = ?"
	inodeA, inodeB = b.text(inode, []byte("a")), b.text(inode, []byte("d/b"))
	rename(t, b.keep, "a", "t")
	rename(t, b.keep, "d/b", "a")
	rename(t, b.keep, "t", "d/b")
	b.pass()
	time.Sleep(shortDebounce)
	return b, inodeA, inodeB
}

// TestASwapThroughTmpStoppedOnEachNTFSDriver: the pass stopped as kill -9 stops it between the steps of the swap through
// tmp/, once the copy at d/b is in tmp/ under its rename's id, and once the copy of a is at d/b, the other still in
// tmp/. As a cold cache reads it, the copy waits in tmp/ whole. The next pass's reprise undoes both renames, the copy
// back at d/b, and makes the swap again; or finishes both, the copy at a: either way the swap ends made, each copy the
// inode it was, nothing left in tmp/ or planned, and a pass after it has nothing to do (specs.md §15.12, §17.2).
func TestASwapThroughTmpStoppedOnEachNTFSDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range trashDrivers {
		if tc.fs != names.NTFS {
			continue
		}
		for _, point := range []string{"swap-parked", "swap-moved"} {
			t.Run(tc.name+" "+point, func(t *testing.T) {
				b, inodeA, inodeB := swapOnNTFS(t, tc.driver)
				b.crashAt(point)
				dropCaches(t)
				held := tmpHolds(t, b.at)
				if len(held) != 1 {
					t.Fatalf("tmp/ holds %q once stopped, want the copy of d/b", held)
				}
				for name, text := range held {
					if !strings.HasSuffix(name, ".part") || text != "file b" {
						t.Errorf("tmp/ holds %q at %s, want the copy of d/b", text, name)
					}
				}
				if point == "swap-moved" {
					wantContent(t, b.at, "d/b", "file a")
				} else {
					wantContent(t, b.at, "a", "file a")
				}
				if got := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); got != "2" {
					t.Errorf("%s operations planned once stopped, want both renames", got)
				}
				if out := b.pass(); out.Partial {
					t.Errorf("partial after the reprise: %+v", out)
				}
				dropCaches(t)
				wantContent(t, b.at, "a", "file b")
				wantContent(t, b.at, "d/b", "file a")
				if left := tmpHolds(t, b.at); len(left) != 0 {
					t.Errorf("tmp/ holds %q", left)
				}
				inode := "SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 'v' AND f.lpath = ?"
				if got := b.text(inode, []byte("d/b")); got != inodeA {
					t.Errorf("the copy of a is inode %s, was %s", got, inodeA)
				}
				if got := b.text(inode, []byte("a")); got != inodeB {
					t.Errorf("the copy of b is inode %s, was %s", got, inodeB)
				}
				if got := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); got != "0" {
					t.Errorf("%s operations left planned", got)
				}
				if got := b.text("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL"); got != "0" {
					t.Errorf("%s rows behind", got)
				}
			})
		}
	}
}

// TestAFileSavedBeforeASwapThroughTmpOnEachNTFSDriver: a program saves a file at d/b on the disk under test, atomically,
// right before the first step of the swap through tmp/. ntfs3 and the type ntfs rename it there, and the look after
// puts it back at once; ntfs-3g and lowntfs-3g link it, and the look at d/b takes the link away: either way, as a cold
// cache reads them, the file saved is at d/b, the copy at a, nothing is in tmp/, and both renames are undone, as an
// exchange's are exchanged back (specs.md §15.12; conformance/models/README.md, flaw 13).
func TestAFileSavedBeforeASwapThroughTmpOnEachNTFSDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range trashDrivers {
		if tc.fs != names.NTFS {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := swapOnNTFS(t, tc.driver)
			const saved = "a file a program saved at d/b"
			moves := 0
			b.machine = &faultTop{Machine: b.machine, fail: map[string]func(string, string) error{b.at: func(call, name string) error {
				if (call == "rename" || call == "link") && strings.HasSuffix(name, ".part") {
					if moves++; moves == 1 {
						write(t, b.at, "d/b.new", saved)
						rename(t, b.at, "d/b.new", "d/b")
					}
				}
				return nil
			}}}
			b.pass()
			if moves == 0 {
				t.Fatal("the swap never moved a copy to tmp/")
			}
			dropCaches(t)
			wantContent(t, b.at, "d/b", saved)
			wantContent(t, b.at, "a", "file a")
			if left := tmpHolds(t, b.at); len(left) != 0 {
				t.Errorf("tmp/ holds %q", left)
			}
			if got := b.text("SELECT count(*) FROM ops WHERE kind = 'rename' AND disk_id = 'v' AND state = 'undone'"); got != "2" {
				t.Errorf("%s renames undone, want both", got)
			}
			if got := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); got != "0" {
				t.Errorf("%s operations left planned", got)
			}
		})
	}
}
