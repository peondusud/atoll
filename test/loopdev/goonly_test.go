//go:build loopdev && goonly

package loopdev

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/names"
)

func goDisk(v *volume, at string) *config.Disk {
	return &config.Disk{ID: "t1", UUID: v.uuid, Mount: at, FS: names.Filesystem(v.fs), Root: "media", Role: "data"}
}

// The kind a loop device gives is the kernel's own: KindOf says what /sys/block/<name>/queue/rotational says of it
// (specs.md §14).
func TestTheKindOfALoopDevice(t *testing.T) {
	needRoot(t)
	v := newVolume(t, fsExt4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	machine, err := disks.NewMachine()
	if err != nil {
		t.Fatal(err)
	}
	if !disks.ReadsKinds(machine) {
		t.Fatal("the delivered machine reads no kind")
	}
	raw, err := os.ReadFile(filepath.Join("/sys/block", filepath.Base(v.device), "queue", "rotational"))
	if err != nil {
		t.Fatal(err)
	}
	want := disks.KindSolid
	if strings.TrimSpace(string(raw)) != "0" {
		want = disks.KindRotational
	}
	if got := disks.KindOf(machine, goDisk(v, at)); got != want {
		t.Errorf("%s, the kernel says %q", got, strings.TrimSpace(string(raw)))
	}
}
