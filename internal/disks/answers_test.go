package disks

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/names"
)

func TestWhatAJournalIsReadOnlyForIsSaid(t *testing.T) {
	for want, seen := range map[string]LogFileSeen{
		"left this volume in use, as it does":   {File: LogFileFile, Journal: JournalUnclean, Note: "n"},
		"may hold this volume's metadata":       {File: LogFileFile, Journal: JournalVersion2, Note: "n"},
		"proves nothing (n)":                    {File: LogFileFile, Journal: JournalInvalid, Note: "n"},
		"its top does not answer at $LogFile":   {File: LogFileAbsent, Journal: JournalUnclean},
		"$LogFile at its top is not a file":     {File: LogFileNotAFile, Journal: JournalVersion2},
		"at its top cannot be read: EACCES":     {File: LogFileUnreadable, Note: "EACCES"},
		"$LogFile at its top does not answer: ": {File: LogFileIOError, Note: "EIO"},
	} {
		if got := judgeLogFile(seen); !strings.Contains(got.Message, want) {
			t.Errorf("%+v: %q, want %q in it", seen, got.Message, want)
		}
	}
	for want, seen := range map[string]HiberfilSeen{
		"at its top is not a file":           {File: HiberfilNotAFile},
		"left this volume hibernated, as":    {File: HiberfilFile},
		"cannot be told, as hiberfil.sys at": {File: HiberfilUnreadable, Note: "EACCES"},
	} {
		if got := judgeHiberfil(seen); !strings.Contains(got.Message, want) {
			t.Errorf("%+v: %q, want %q in it", seen, got.Message, want)
		}
	}
}

func TestAJournalWithNoRestartPageSaysWhy(t *testing.T) {
	for note, want := range map[string]string{
		"both pages with an update sequence of the wrong count": "refused for an update sequence of 10 at 30 at 4096",
		"zeros": "no restart page, though it is not empty",
	} {
		c := journalCase(t, note)
		if _, got := JournalOf(c.Size, c.head(t)); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q in it", note, got, want)
		}
	}
}

func TestTheMFTMayLieAsFarAsAVolumeReaches(t *testing.T) {
	const cluster = 512
	boot := make([]byte, ntfsBlock)
	copy(boot[3:], "NTFS    ")
	binary.LittleEndian.PutUint16(boot[0x0B:], 512)
	boot[0x0D], boot[0x40] = 1, 0xf6
	record := make([]byte, 1024)
	copy(record, "FILE")
	binary.LittleEndian.PutUint16(record[4:], 48)
	binary.LittleEndian.PutUint16(record[6:], 3)
	binary.LittleEndian.PutUint16(record[0x14:], 56)
	binary.LittleEndian.PutUint32(record[56:], ntfsVolumeInfo)
	binary.LittleEndian.PutUint32(record[60:], 40)
	binary.LittleEndian.PutUint32(record[72:], 12)
	binary.LittleEndian.PutUint16(record[76:], 24)
	record[90] = ntfsDirtyFlag
	for _, far := range []uint64{1 << 62 / cluster, 1<<62/cluster + 1} {
		binary.LittleEndian.PutUint64(boot[0x30:], far)
		dirty, err := NTFSDirty(func(off int64, n int) ([]byte, error) {
			if off == 0 {
				return bytes.Clone(boot), nil
			}
			return bytes.Clone(record[:n]), nil
		})
		if want := far == 1<<62/cluster; dirty != want || (err == nil) != want {
			t.Errorf("the MFT at cluster %d: %v, %v", far, dirty, err)
		}
	}
}

func TestOnlyWhatLiesUnderTheTopOfTheTreeIsBelowIt(t *testing.T) {
	for _, c := range []struct {
		mount, path string
		want        bool
	}{
		{"/", "/", false},
		{"/", "/mnt", true},
		{"/", "mnt", false},
		{"/mnt", "/mnt", false},
		{"/mnt", "/mnt/a", true},
		{"/mnt", "/mnta", false},
	} {
		if got := below(c.mount, c.path); got != c.want {
			t.Errorf("%s below %s: %v", c.path, c.mount, got)
		}
	}
}

func TestSmartOfNoDeviceIsNotAsleepAndOneFailingIsEnough(t *testing.T) {
	if WorstSmart(nil).Asleep {
		t.Error("no device, asleep")
	}
	for _, readings := range [][]Smart{{{Failing: true}, {}}, {{}, {Failing: true}}} {
		if !WorstSmart(readings).Failing {
			t.Errorf("%+v: not failing", readings)
		}
	}
	if got, err := ParseSmart([]byte(`{"smartctl":{"exit_status":0,"messages":[{"string":"Device is in STANDBY mode"}]},"smart_status":{"passed":true}}`)); err != nil || got.Asleep {
		t.Errorf("a disk that answered: %+v, %v", got, err)
	}
}

type spinOnly struct{ pastCache }

func (spinOnly) Rotational(string) (bool, error)     { return false, nil }
func (spinOnly) BlockStat(string) (BlockStat, error) { return BlockStat{}, nil }
func (spinOnly) PowerMode(string) (Power, error)     { return PowerUnknown, nil }

type topologyOnly struct{ pastCache }

func (topologyOnly) PhysicalDisks(names.Filesystem, *MountEntry, string) ([]string, error) {
	return []string{"sda"}, nil
}
func (topologyOnly) MountPointImmutable(string) (bool, error) { return false, nil }

func TestAMachineThatTellsHalfOfWhatADiskIsTellsNothing(t *testing.T) {
	d := &config.Disk{ID: "t1", UUID: "id", Mount: "/m", FS: names.Ext4, Root: "media"}
	for name, m := range map[string]Machine{"no whole disk": &spinOnly{}, "no spindle": &topologyOnly{}} {
		if ReadsKinds(m) || KindOf(m, d) != KindRotational {
			t.Errorf("%s: reads kinds %v, %s", name, ReadsKinds(m), KindOf(m, d))
		}
		if got := CopyLimit(m, d, config.CopyLimits{SSD: 4, HDD: 1}); got != 1 {
			t.Errorf("%s: %d copies at once", name, got)
		}
		if got := CopyLimit(m, d, config.CopyLimits{PerDisk: 3, SSD: 4, HDD: 1}); got != 3 {
			t.Errorf("%s: %d copies at once, 3 set", name, got)
		}
		if _, err := ReadSmart(t.Context(), m, d); err != ErrNoSmart { //nolint:errorlint // the very error
			t.Errorf("%s: %v", name, err)
		}
	}
	solid := &kinds{whole: []string{"sda"}, spindle: map[string]bool{"sda": false}}
	if got := CopyLimit(solid, d, config.CopyLimits{SSD: 4, HDD: 1}); !ReadsKinds(solid) || got != 4 {
		t.Errorf("an SSD: %d copies at once", got)
	}
}

func TestAFieldOfTheCountersIsNamedFromOne(t *testing.T) {
	if _, err := ParseBlockStat("1 2 x 4 5 6 7 8 9 10 11"); err == nil || !strings.Contains(err.Error(), `field 3 is "x"`) {
		t.Errorf("%v", err)
	}
}

func TestAMarkerIsReadAsFarAsItsLimitAndOneByteMore(t *testing.T) {
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, "Atoll"), 0o755); err != nil {
		t.Fatal(err)
	}
	for size, want := range map[int]int{MarkerLimit: MarkerLimit, MarkerLimit + 1: MarkerLimit + 1, MarkerLimit + 9: MarkerLimit + 1} {
		if err := os.WriteFile(filepath.Join(top, "Atoll", layout.MarkerName), bytes.Repeat([]byte("#"), size), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := ReadMarkerAt(top, "Atoll"); got.File != MarkerFile || len(got.Text) != want {
			t.Errorf("%d bytes: %s, %d read, want %d", size, got.File, len(got.Text), want)
		}
	}
}

type marked struct {
	pastCache
	text    string
	unmount bool
	reads   int
}

func (m *marked) Mount(mount string) MountSeen {
	if m.unmount {
		return MountSeen{Path: PathOK}
	}
	return m.pastCache.Mount(mount)
}

func (m *marked) Device(names.Filesystem, *MountEntry) DeviceSeen { return m.past }

func (m *marked) Marker(string, string, *MountEntry, bool) MarkerSeen {
	m.reads++
	return MarkerSeen{File: MarkerFile, Text: []byte(m.text)}
}

func TestADiskWhoseMarkerIsAnothersSaysWhose(t *testing.T) {
	const own, other = "0A1B2C3D4E5F6071", "0A1B2C3D4E5F6072"
	d := &config.Disk{ID: "t1", UUID: own, Mount: "/m", FS: names.Ext4, Root: "media", Workdir: "Atoll"}
	marker := func(pool, disk, uuid string) string {
		text, err := layout.MarkerText(layout.Marker{PoolID: pool, DiskID: disk, FSUUID: uuid})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	past := pastCache{past: DeviceSeen{Device: DeviceOK, Identity: &Identity{ID: own}}, mode: "rw"}
	for _, c := range []struct{ text, why string }{
		{marker("p", "t1", own), ""},
		{"not a marker", "is not a marker this version reads"},
		{marker("q", "t2", other), `a disk of the pool "q"`},
		{marker("p", "t2", other), `the disk "t2" of this pool`},
		{marker("p", "t1", other), "names the filesystem " + other},
	} {
		m := &marked{pastCache: past, text: c.text}
		for _, got := range []Verdict{CheckKnown(m, d, "p", true), ConfirmKnown(m, d, "p", true)} {
			if (got.State == Online) != (c.why == "") || !strings.Contains(got.Message, c.why) {
				t.Errorf("%q: %+v, want %q", c.text, got, c.why)
			}
		}
		if m.reads != 2 {
			t.Errorf("%d reads of the marker, want 2", m.reads)
		}
	}
	failed := *d
	failed.State = config.DiskFailed
	m := &marked{pastCache: past, text: "not a marker"}
	CheckKnown(m, &failed, "p", true)
	m.unmount = true
	for _, got := range []Verdict{CheckKnown(m, d, "p", true), ConfirmKnown(m, d, "p", true)} {
		if got.State != Missing || m.reads != 0 {
			t.Errorf("not mounted: %+v, %d reads", got, m.reads)
		}
	}
}

func TestADiskHeldLeavesTheOthersToTheirChecks(t *testing.T) {
	m := &counted{pastCache: pastCache{past: DeviceSeen{Device: DeviceOK, Identity: &Identity{ID: "id"}}, mode: "rw"}}
	disk := func(id string) config.Disk {
		return config.Disk{ID: id, UUID: "id", Mount: "/" + id, FS: names.Ext4, Root: "media"}
	}
	got, err := CheckAllKnown(t.Context(), m, []config.Disk{disk("t1"), disk("t2"), disk("t3")}, "p", nil, Held{"t1": true, "t2": true})
	if err != nil || len(got) != 3 || m.reads != 2 {
		t.Errorf("%d verdicts, %d reads past the cache, %v", len(got), m.reads, err)
	}
}

func TestAMarkerSeenOnAnotherFilesystemIsNotTheDisks(t *testing.T) {
	seen := Seen{"t1": "id", "t2": ""}
	for _, c := range []struct {
		id, uuid string
		want     bool
	}{{"t1", "id", true}, {"t1", "other", false}, {"t3", "", false}, {"t3", "id", false}} {
		if got := seen.Of(&config.Disk{ID: c.id, UUID: c.uuid}); got != c.want {
			t.Errorf("%s on %q: %v", c.id, c.uuid, got)
		}
	}
}

type leaves struct {
	marked
	then *MountEntry
	at   int
}

func (l *leaves) Mount(mount string) MountSeen {
	l.at++
	if l.at > 1 {
		return MountSeen{Path: PathOK, Entry: l.then}
	}
	return l.marked.Mount(mount)
}

func TestAMarkerIsNotReadOnAMountThatChangedMeanwhile(t *testing.T) {
	d := &config.Disk{ID: "t1", UUID: "id", Mount: "/m", FS: names.Ext4, Root: "media", Workdir: "Atoll"}
	for name, then := range map[string]*MountEntry{"no mount any more": nil, "the mount above it": {MountPoint: "/"}} {
		m := &leaves{marked: marked{text: "not a marker"}, then: then, at: 1}
		if got := markerOn(m, d, true); got.File != MarkerUnreadable || m.reads != 0 || got.Note != "the mount changed while it was looked at" {
			t.Errorf("%s: %+v, %d reads", name, got, m.reads)
		}
	}
	m := &leaves{marked: marked{text: "x"}, then: &MountEntry{MountPoint: "/m"}, at: 1}
	if got := markerOn(m, d, true); got.File != MarkerFile || m.reads != 1 {
		t.Errorf("the same mount: %+v, %d reads", got, m.reads)
	}
	if got := ReadMarkerAt(t.TempDir()+"/absent", "Atoll"); got.File == MarkerFile {
		t.Errorf("a mount path that is not there: %+v", got)
	}
}

func TestOnlyWhatFUSEServesOfNTFSLacksNoReplace(t *testing.T) {
	for fstype, want := range map[string]bool{"fuseblk": true, "ntfs": false, "ntfs3": false, "ext4": false, "": false} {
		if LacksNoReplace(fstype) != want {
			t.Errorf("%q: %v", fstype, !want)
		}
	}
}
