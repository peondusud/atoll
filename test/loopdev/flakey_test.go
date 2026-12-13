//go:build loopdev

package loopdev

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/trash"
)

// dropWrites makes the device take every write and keep none, answering each as done, while it reads as before:
// dm-flakey down from the start for an hour, with drop_writes (CLAUDE.md, "Testing rules"). A disk whose cache or
// bridge lies about its writes does this.
func (m *mappedVolume) dropWrites(t *testing.T) {
	t.Helper()
	m.table(t, "0 "+m.sectors+" flakey "+m.real+" 0 0 3600 1 drop_writes")
}

// TestACopyOntoADeviceThatDropsItsWrites: a device that answers every write of a copy as done and keeps none of them
// is what the read back past the page cache is for (invariant 7, specs.md §14.2): the copy does not read back as
// written, ends as an I/O error and takes no place at the file's path, and no row says the disk holds it. Once the
// device keeps its writes again, after a cut that loses what it dropped, the next run makes the copy, its bytes and
// times the source's. Each kernel filesystem with a journal, btrfs among them, whose own checksums may answer the read
// back with EIO instead (TODO.md, 2026-12-12: dm-flakey was used by no test, and no operation of Atoll ran on a
// failing btrfs device).
func TestACopyOntoADeviceThatDropsItsWrites(t *testing.T) {
	needRoot(t)
	if err := attempt(t, "modprobe", "dm_flakey"); err != nil {
		lack(t, "no dm_flakey: %v", err)
	}
	for _, tc := range []struct {
		name string
		fs   names.Filesystem
	}{
		{"ext4", names.Ext4},
		{"xfs", names.XFS},
		{"btrfs", names.Btrfs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMapped(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, m.volume, "", at)
			b := newPassBench(t, m.volume, at)
			data := threeChunks()
			when := time.Unix(1500000000, 0)
			writeBytes(t, b.keep, "big", data, when)
			b.scan(false)
			must(t, "sync")
			real := b.machine
			// Once the part holds every chunk, in the page cache: its syncs and its read back reach a device that
			// keeps nothing.
			b.machine = &failingAt{Machine: real, point: "copied", fire: func() { m.dropWrites(t) }}
			first := b.replicate("big")
			b.machine = real
			if len(first) != 1 || first[0].Outcome != trash.OutcomeIOError {
				t.Errorf("onto a device that keeps no write: %+v", first)
			}
			if _, err := os.Lstat(filepath.Join(at, "media", "big")); !os.IsNotExist(err) {
				t.Errorf("a copy at the file's path: %v", err)
			}
			if got := b.text("SELECT count(*) FROM copies WHERE disk_id = 'v' AND state = 'ok'"); got != "0" {
				t.Errorf("%s rows say the disk holds the copy: %+v", got, first)
			}
			// The cut: what the device dropped is lost, as after a power cut, and the volume mounts again.
			bringBack(t, m, "", at, nil)
			after := b.replicate("big")
			if len(after) != 1 || after[0].Outcome != "replicated" {
				t.Errorf("once the device keeps its writes: %+v", after)
			}
			dropCaches(t)
			wantCopy(t, at, "big", data, when)
			if got := b.text("SELECT count(*) FROM copies WHERE disk_id = 'v' AND state = 'ok' AND created_by = 'atoll'"); got != "1" {
				t.Errorf("%s copies recorded: %+v", got, after)
			}
			if got := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); got != "0" {
				t.Errorf("%s operations left planned: %+v", got, after)
			}
			if got := b.text("SELECT count(*) FROM jobs"); got != "0" {
				t.Errorf("%s jobs left: %+v", got, after)
			}
			emptyTmp(t, at)
		})
	}
}
