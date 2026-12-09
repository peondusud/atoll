package disks

import (
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/names"
)

// counted is pastCache that counts its reads past the cache: what wakes a disk.
type counted struct {
	pastCache
	reads int
}

func (c *counted) ReadPastCache(fs names.Filesystem, entry *MountEntry) DeviceSeen {
	c.reads++
	return c.pastCache.ReadPastCache(fs, entry)
}

// A disk held missing is found again only by a confirmation that passes: its mount check answers from the cache while
// its device fails every read, so the check reads its head past the cache at once (specs.md §10; the maintainer,
// 2026-12-09). A disk not held is read by no check, and a failed one never.
func TestADiskHeldMissingIsConfirmedAtItsCheck(t *testing.T) {
	good := DeviceSeen{Device: DeviceOK, Identity: &Identity{ID: "id"}}
	bad := DeviceSeen{Device: DeviceUnreadable, Note: "EIO"}
	for _, tc := range []struct {
		name   string
		past   DeviceSeen
		held   Held
		failed bool
		state  State
		reason Reason
		reads  int
	}{
		{"not held, its reads failing: the mount check's answer", bad, nil, false, Online, "", 0},
		{"held, its reads failing: missing still", bad, Held{"t1": true}, false, Missing, DeviceUnread, 1},
		{"held, its reads answering: found again", good, Held{"t1": true}, false, Online, "", 1},
		{"another disk held: not read", bad, Held{"t2": true}, false, Online, "", 0},
		{"held and failed: never read", bad, Held{"t1": true}, true, Online, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := config.Disk{ID: "t1", UUID: "id", Mount: "/m", FS: names.Ext4, Root: "media"}
			if tc.failed {
				d.State = config.DiskFailed
			}
			m := &counted{pastCache: pastCache{past: tc.past, mode: "rw"}}
			verdicts, err := CheckAllKnown(t.Context(), m, []config.Disk{d}, "p", nil, tc.held)
			if err != nil {
				t.Fatal(err)
			}
			if len(verdicts) != 1 || verdicts[0].State != tc.state || verdicts[0].Reason != tc.reason {
				t.Errorf("verdicts %+v, want %s %q", verdicts, tc.state, tc.reason)
			}
			if m.reads != tc.reads {
				t.Errorf("%d reads past the cache, want %d", m.reads, tc.reads)
			}
		})
	}
}

// The confirmation of a disk held missing asks the marker as its check does: a disk whose own marker was seen and is
// gone is readonly, no-marker, held or not (specs.md §10).
func TestADiskHeldMissingIsAskedItsMarker(t *testing.T) {
	d := &config.Disk{ID: "t1", UUID: "id", Mount: "/m", FS: names.Ext4, Root: "media"}
	m := &counted{pastCache: pastCache{past: DeviceSeen{Device: DeviceOK, Identity: &Identity{ID: "id"}}, mode: "rw"}}
	known, held := CheckKnown(m, d, "p", true), CheckHeld(m, d, "p", true)
	if held.State != known.State || held.Reason != known.Reason {
		t.Errorf("held, the disk is %s %q; not held, %s %q", held.State, held.Reason, known.State, known.Reason)
	}
}
