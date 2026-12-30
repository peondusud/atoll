//go:build conformance

package disks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/names"
)

// controlEnv names the control file of a conformance build (specs.md §29.4). This file holds the
// only code that reads it, and the delivered binary has none of it.
const controlEnv = "ATOLL_CONFORMANCE"

// control is the file conformance/scenarios/README.md describes.
type control struct {
	Now string `json:"now"`
	// Running makes the clock run as the machine's from Now, its time when the control file was last written: for a
	// daemon that runs for good, which test/integration starts, and for the scenarios whose clock is "real".
	Running bool            `json:"running"`
	Disks   []controlDisk   `json:"disks"`
	CrashAt string          `json:"crash_at"`
	Machine *controlMachine `json:"machine"`
}

type controlDisk struct {
	ID       string           `json:"id"`
	UUID     string           `json:"uuid"`
	FS       names.Filesystem `json:"fs"`
	Path     string           `json:"path"`
	Capacity int64            `json:"capacity"`
	// Renameat2, Refuses and Driver are said of a disk by a scenario, so that a folder can behave as a
	// driver does: see conformance/scenarios/README.md.
	Renameat2 *bool    `json:"renameat2"`
	Refuses   []string `json:"refuses"`
	Driver    string   `json:"driver"`
	// Device names the whole disk the folder stands for, its id when left out; Immutable says that the folder
	// under its mount point has the immutable flag (specs.md §10).
	Device    string `json:"device"`
	Immutable bool   `json:"immutable"`
	// Full says that an atoll step of the scenario said the disk has no room left, for that run; Unread that it said
	// the disk's device fails every read, while its mount still answers the check (specs.md §10).
	Full   bool `json:"full"`
	Unread bool `json:"unread"`
}

// NewMachine gives what a conformance build sees: the folders listed in the control file as
// mounted disks, and its clock.
func NewMachine() (Machine, error) {
	c, err := readControl()
	if err != nil {
		return nil, err
	}
	if c.Machine != nil {
		return newStaged(c.Machine)
	}
	now, err := time.Parse(time.RFC3339, c.Now)
	if err != nil {
		return nil, fmt.Errorf("control file: %w", err)
	}
	f := folders{disks: c.Disks, now: now.UnixNano(), crashAt: c.CrashAt}
	if c.Running {
		info, err := fsx.StatPath(os.Getenv(controlEnv))
		if err != nil {
			return nil, fmt.Errorf("control file: %w", err)
		}
		f.started = time.Now()
		f.now += f.started.Sub(time.Unix(info.Mtime.Sec, info.Mtime.Nsec)).Nanoseconds()
	}
	return f, nil
}

func readControl() (*control, error) {
	file := os.Getenv(controlEnv)
	if file == "" {
		return nil, errors.New("a conformance build needs " + controlEnv)
	}
	data, err := fsx.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("control file: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	c := &control{}
	if err := dec.Decode(c); err != nil {
		return nil, fmt.Errorf("control file: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("control file: trailing data")
	}
	return c, nil
}

type folders struct {
	disks   []controlDisk
	now     int64
	crashAt string
	// started is when the binary read a clock that runs, by the machine's monotonic clock; zero for one that stands
	// still.
	started time.Time
}

func (f folders) find(path string) *controlDisk {
	at := slices.IndexFunc(f.disks, func(d controlDisk) bool { return d.Path == path })
	if at < 0 {
		return nil
	}
	return &f.disks[at]
}

func (f folders) Mount(mount string) MountSeen {
	d := f.find(mount)
	if d == nil {
		return MountSeen{Path: PathOK}
	}
	entry := MountEntry{Root: "/", MountPoint: mount, FSType: string(d.FS), MountOptions: []string{"rw"}, SuperOptions: []string{"rw"}}
	switch {
	case d.FS == names.NTFS && d.Driver == "ntfs":
		entry.FSType = "ntfs"
		entry.SuperOptions = append(entry.SuperOptions, "iocharset=utf8", "errors=remount-ro")
	case d.FS == names.NTFS && d.Renameat2 != nil && !*d.Renameat2:
		// An NTFS disk whose driver has no RENAME_NOREPLACE is one ntfs-3g or lowntfs-3g mounts.
		entry.FSType = "fuseblk"
	case d.FS == names.NTFS:
		entry.FSType = "ntfs3"
		entry.SuperOptions = append(entry.SuperOptions, "iocharset=utf8")
	}
	return MountSeen{Path: PathOK, Entry: &entry}
}

// refused says whether a driver refuses a call with a name of refuses, which is the name the call makes, or for unlink
// and rmdir the one it removes. The type ntfs applies windows_names to unlink and rmdir, and not to link (measured,
// docs/research/ntfs-driver.md); the others refuse the name of a move, a link or a folder made.
func (d *controlDisk) refused(call, name string) bool {
	if !slices.Contains(d.Refuses, name) {
		return false
	}
	switch call {
	case "rename", "plainrename", "mkdir":
		return true
	case "link":
		return d.Driver != "ntfs"
	case "unlink", "rmdir":
		return d.Driver == "ntfs"
	default:
		return false
	}
}

// Device has no head to read either: a folder holds a time as finely as a disk of its kind would.
func (f folders) Device(fs names.Filesystem, entry *MountEntry) DeviceSeen {
	d := f.find(entry.MountPoint)
	return DeviceSeen{Device: DeviceOK, Identity: &Identity{ID: d.UUID, TimePrecisionNS: TimePrecision(fs)}}
}

// PhysicalDisks gives the disk the control file names: two folders on one device share it.
func (f folders) PhysicalDisks(_ names.Filesystem, entry *MountEntry, _ string) ([]string, error) {
	d := f.find(entry.MountPoint)
	switch {
	case d == nil:
		return nil, fmt.Errorf("%s: no disk of the control file", entry.MountPoint)
	case d.Device != "":
		return []string{d.Device}, nil
	default:
		return []string{d.ID}, nil
	}
}

// MountPointImmutable answers as the control file says.
func (f folders) MountPointImmutable(mount string) (bool, error) {
	d := f.find(mount)
	return d != nil && d.Immutable, nil
}

// ReadPastCache has no device to read: a folder answers as the control file says, and one it says unread as a device
// that fails every read does.
func (f folders) ReadPastCache(fs names.Filesystem, entry *MountEntry) DeviceSeen {
	if d := f.find(entry.MountPoint); d != nil && d.Unread {
		return DeviceSeen{Device: DeviceUnreadable, Note: "the control file says its device fails every read"}
	}
	return f.Device(fs, entry)
}

// Checkpoint stops at once at the point the control file names, as kill -9 would: nothing runs
// after it, neither a deferred call nor a flush.
func (f folders) Checkpoint(point string) {
	if point == f.crashAt {
		os.Exit(crashExit)
	}
}

// crashExit is what kill -9 gives in a shell, and what a scenario expects of a crash.
const crashExit = 137

func (f folders) OpenTop(mount string) (fsx.Dir, error) {
	top, err := fsx.OpenDir(mount)
	if err != nil {
		return nil, fmt.Errorf("top: %w", err)
	}
	d := f.find(mount)
	if d == nil {
		return top, nil
	}
	return fsx.Fault(top, func(call, name string) error {
		switch {
		case (call == "rename" || call == "exchange") && d.Renameat2 != nil && !*d.Renameat2:
			return unix.EINVAL
		case d.refused(call, name):
			return unix.EINVAL
		case (call == "mkdir" || call == "create") && d.Full:
			return unix.ENOSPC
		default:
			return nil
		}
	}), nil
}

func (folders) Root(mount, root string) RootSeen {
	return lookAtRoot(mount, root)
}

// Marker reads a disk's marker in the real folder, at each check: a folder is no mount, so there is no mount to read
// it once for (specs.md §10).
func (folders) Marker(mount, workdir string, _ *MountEntry, _ bool) MarkerSeen {
	return ReadMarkerAt(mount, workdir)
}

// Hiberfil reads hiberfil.sys at the top of the real folder, at each check: a folder is no mount, so there is no mount
// to read it once for.
func (folders) Hiberfil(mount string, _ *MountEntry) HiberfilSeen {
	top, err := fsx.OpenDir(mount)
	if err != nil {
		return hiberfilError(err)
	}
	defer func() { _ = top.Close() }()
	return ReadHiberfil(top)
}

// LogFile reads $LogFile at the top of the real folder, at each check. A folder holds none unless a scenario puts one
// there, and one absent reads as the journal every driver of Linux leaves, empty: what a folder holds at that name is
// read as a volume's would be.
func (folders) LogFile(mount string, _ *MountEntry) LogFileSeen {
	top, err := fsx.OpenDir(mount)
	if err != nil {
		return logFileError(err)
	}
	defer func() { _ = top.Close() }()
	seen := ReadLogFile(top)
	if seen.File == LogFileAbsent {
		return LogFileSeen{File: LogFileFile, Journal: JournalEmpty}
	}
	return seen
}

// Now is the control file's now, and, for a clock that runs, the time passed since that file was written on top.
func (f folders) Now() int64 {
	if f.started.IsZero() {
		return f.now
	}
	return f.now + time.Since(f.started).Nanoseconds()
}

// Space says what the control file does: a folder has no capacity of its own.
func (f folders) Space(mount string) (capacity, free int64, err error) {
	d := f.find(mount)
	if d == nil {
		return 0, 0, fmt.Errorf("no disk at %q", mount)
	}
	top, err := fsx.OpenDir(mount)
	if err != nil {
		return 0, 0, fmt.Errorf("space: %w", err)
	}
	used, err := fsx.SumSizes(top)
	if err = errors.Join(err, top.Close()); err != nil {
		return 0, 0, fmt.Errorf("space: %w", err)
	}
	return d.Capacity, max(d.Capacity-used, 0), nil
}

func (folders) OpenRoot(mount, root string) (fsx.Dir, error) {
	dir, err := fsx.OpenDir(path.Join(mount, root))
	if err != nil {
		return nil, fmt.Errorf("root: %w", err)
	}
	return dir, nil
}
