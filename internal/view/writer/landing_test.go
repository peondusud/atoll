package writer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// twoCaches is a bench whose t2 and t3 are cache disks, with Atoll's own view and cache.enabled, and the free space of
// each, of 1000 bytes; t1 is a data disk.
func twoCaches(t *testing.T, free2, free3 int64) *bench {
	t.Helper()
	b := newBenchEdited(t, "ext4", "", 500, free2, func(b *bench, text string) string {
		text = strings.Replace(text, "[view]\n", "[view]\nengine = \"atoll\"\n", 1)
		disk := fmt.Sprintf("mount = %q\nfs = \"ext4\"\n", b.mount["t2"])
		if !strings.Contains(text, disk) {
			t.Fatal("no disk t2")
		}
		text = strings.Replace(text, disk, disk+"role = \"cache\"\n", 1)
		b.mount["t3"] = filepath.Join(b.top, "t3")
		if err := os.MkdirAll(filepath.Join(b.mount["t3"], "media"), 0o755); err != nil {
			t.Fatal(err)
		}
		return text + fmt.Sprintf("[[disk]]\nid = \"t3\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c32\"\nmount = %q\nfs = \"ext4\"\nrole = \"cache\"\n", b.mount["t3"]) +
			"[cache]\nenabled = true\n"
	})
	b.machine.free[b.mount["t3"]] = free3
	return b
}

// Of the cache disks, a new file lands on the one with the most room past min_free, in standby too, and of two with the
// same room on the first by position, whatever the order the configuration lists them in (landing; specs.md §19).
func TestANewFileLandsOnTheCacheWithTheMostRoom(t *testing.T) {
	for _, tc := range []struct {
		name         string
		free2, free3 int64
		swapped      bool
		standby      bool
		want         string
	}{
		{"the most room first", 400, 200, false, false, "t2"},
		{"the most room second", 200, 400, false, false, "t3"},
		{"the same room, the first by position", 300, 300, false, false, "t2"},
		{"the same room, the second first by position", 300, 300, true, false, "t3"},
		{"the most room, though second by position", 400, 200, true, false, "t2"},
		{"the most room in standby", 400, 200, false, true, "t2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := twoCaches(t, tc.free2, tc.free3)
			if tc.swapped {
				b.exec("UPDATE disks SET position = 5 WHERE id = 't2'")
				b.exec("UPDATE disks SET position = 1 WHERE id = 't3'")
				b.exec("UPDATE disks SET position = 2 WHERE id = 't2'")
			}
			if tc.standby {
				b.exec("UPDATE disks SET state = 'standby' WHERE id = 't2'")
			}
			b.create("Films/new.mkv", "new")
			for _, id := range []string{"t1", "t2", "t3"} {
				want := "absent"
				if id == tc.want {
					want = "new"
				}
				if got := b.on(id, "Films/new.mkv"); got != want {
					t.Errorf("%s holds %q, want %q", id, got, want)
				}
			}
			if n := b.lookup("Films/new.mkv"); n == nil || n.Disk != tc.want {
				t.Errorf("it presents %+v", n)
			}
		})
	}
}

// A data disk in standby takes a new file as an online one does, after an online one that ranks the same, and none
// takes it with no room past min_free: room equal to what it needs is none (placeFor; specs.md §12.4, §21.2).
func TestANewFileLandsOnADataDiskInStandbyAndNeverPastMinFree(t *testing.T) {
	for _, tc := range []struct {
		name         string
		free1, free2 int64
		state1       string
		want         string
	}{
		{"in standby with the most room", 500, 300, "standby", "t1"},
		{"online before standby", 300, 300, "standby", "t2"},
		{"the first by position", 300, 300, "online", "t1"},
		{"no room past min_free", 50, 40, "online", ""},
		{"the first read-only, the next taken", 500, 300, "readonly", "t2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "ext4", "", tc.free1, tc.free2)
			b.exec("UPDATE disks SET state = ? WHERE id = 't1'", tc.state1)
			_, n, err := b.w.Create(t.Context(), "Films/new.mkv", 0o644, root)
			if tc.want == "" {
				if !errors.Is(err, ErrNoSpace) {
					t.Fatalf("with no room: %+v, %v, want %v", n, err, ErrNoSpace)
				}
				return
			}
			if err != nil || n == nil || n.Disk != tc.want {
				t.Fatalf("it lands as %+v, %v, want on %s", n, err, tc.want)
			}
		})
	}
}
