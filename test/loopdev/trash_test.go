//go:build loopdev

package loopdev

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// trashBench is a pool of two real filesystems, each file wanted once, so that the copy on the
// second, the driver under test, is surplus.
type trashBench = passBench

func newTrashBench(t *testing.T, v *volume, at string) *trashBench {
	t.Helper()
	return newTrashBenchWith(t, v, at, "")
}

// newTrashBenchWith is newTrashBench with more of the configuration: tables that come after [view].
func newTrashBenchWith(t *testing.T, v *volume, at, extra string) *trashBench {
	t.Helper()
	kept := newVolume(t, fsExt4)
	keep := mountPoint(t)
	mountVolume(t, kept, "", keep)
	if err := os.MkdirAll(filepath.Join(keep, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf("[view]\nmount = %q\n", filepath.Join(t.TempDir(), "pool")) + extra +
		fmt.Sprintf("[[disk]]\nid = \"k\"\nuuid = %q\nmount = %q\nfs = %q\n", kept.uuid, keep, kept.fs) +
		fmt.Sprintf("[[disk]]\nid = \"v\"\nuuid = %q\nmount = %q\nfs = %q\n", v.uuid, at, v.fs) +
		"[[rule]]\nlabel = \"once\"\npath = \"**\"\nreplicas = 0\n"
	file, db := newCatalog(t, text)
	return &trashBench{t: t, db: db, file: file, configText: text, catalog: filepath.Join(filepath.Dir(file), "catalog.db"), keep: keep, at: at,
		disks: []poolDisk{{"k", kept.uuid, keep, kept.fs}, {"v", v.uuid, at, v.fs}}}
}

func outcomesOf(items []copyItem) map[string]string {
	outcomes := map[string]string{}
	for _, i := range items {
		outcomes[i.Path] = i.Outcome
	}
	return outcomes
}

func (b *passBench) pruned() []copyItem {
	b.t.Helper()
	out, _ := readJSON[struct {
		Copies []copyItem `json:"copies"`
	}](b.t, b.file, []int{exitDone, exitError, exitHeld, exitPartial}, "prune", "--yes")
	return out.Copies
}

func (b *passBench) prune() map[string]string {
	b.t.Helper()
	return outcomesOf(b.pruned())
}

func (b *passBench) purge(args ...string) []purgedItem {
	b.t.Helper()
	out, _ := readJSON[struct {
		Entries []purgedItem `json:"entries"`
	}](b.t, b.file, []int{exitDone, exitError, exitPartial}, append([]string{"trash", "purge", "--yes"}, args...)...)
	return out.Entries
}

type purgedItem struct {
	copyItem
	Why string
}

func (p *purgedItem) UnmarshalJSON(data []byte) error {
	var in struct {
		Why string `json:"why"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("an entry: %w", err)
	}
	p.Why = in.Why
	return p.copyItem.UnmarshalJSON(data)
}

func dropCaches(t *testing.T) {
	t.Helper()
	_ = exec.CommandContext(context.Background(), "sync").Run()
	if err := os.WriteFile("/proc/sys/vm/drop_caches", []byte("3"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeBoth(t *testing.T, b *trashBench, logical, text string) {
	t.Helper()
	for _, top := range []string{b.keep, b.at} {
		full := filepath.Join(top, "media", logical)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

var trashDrivers = []struct {
	name   string
	fs     fsKind
	driver string
}{
	{"ext4", fsExt4, ""},
	{"xfs", fsXFS, ""},
	{"btrfs", fsBtrfs, ""},
	{"ntfs3", fsNTFS, "ntfs3"},
	{"ntfs", fsNTFS, "ntfs"},
	{"ntfs-3g", fsNTFS, "ntfs-3g"},
	{"lowntfs-3g", fsNTFS, "lowntfs-3g"},
}

// driverOptions skips where the kernel lacks the driver, and gives what it is mounted with: ads=0 for ntfs3 where the
// kernel knows it, and for the type ntfs what the mount check asks of it (specs.md §10, §22).
func driverOptions(t *testing.T, driver string) []string {
	t.Helper()
	switch driver {
	case "ntfs3":
		ntfs3Type(t)
		return ntfs3Options(t)
	case "ntfs":
		ntfsType(t)
		return slices.Clone(ntfsOptions)
	}
	return nil
}

// mountableAgain gives the options a volume a device failure left dirty needs to be mounted read-write again. ntfs3
// refuses it without force. The type ntfs, with errors=remount-ro, mounts it read-only, which the check reads as
// readonly: its flag is cleared first, as ntfsfix -d does, and as a user does before mounting it again.
func mountableAgain(t *testing.T, device, driver string, options []string) []string {
	t.Helper()
	switch driver {
	case "ntfs3":
		return append(slices.Clone(options), "force")
	case "ntfs":
		if _, err := exec.LookPath("ntfsfix"); err != nil {
			lack(t, "no ntfsfix")
		}
		must(t, "ntfsfix", "-d", device)
	}
	return options
}

// TestPruneOnEachDriver: a copy goes to the trash, comes back and goes for good, on each driver, and
// what was done is still so through a cold cache (specs.md §17.1, §17.4).
func TestPruneOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range trashDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := newTrashBench(t, v, at)
			writeBoth(t, b, "d/a", "content")
			long := strings.Repeat("l", 255)
			writeBoth(t, b, long, "long")
			when := time.Unix(1500000000, 0)
			folder := filepath.Join(at, "media", "d")
			if err := os.Chtimes(folder, when, when); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(folder, "a")
			before, err := os.Stat(source)
			if err != nil {
				t.Fatal(err)
			}
			b.scan(true)
			outcomes := b.prune()
			if outcomes["d/a"] != outcomeTrashed || outcomes[long] != outcomeTrashed {
				t.Fatalf("%v", outcomes)
			}
			dropCaches(t)
			if _, err := os.Lstat(source); !os.IsNotExist(err) {
				t.Errorf("the source: %v", err)
			}
			target := filepath.Join(at, "Atoll", "trash", filepath.FromSlash(b.text("SELECT CAST(path2 AS TEXT) FROM ops WHERE CAST(path AS TEXT) = 'd/a'")))
			after, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
				// SameFile compares device and inode: the move kept them.
				t.Errorf("the file changed on the way: %v, %v", before.ModTime(), after.ModTime())
			}
			folderInfo, err := os.Stat(folder)
			if err != nil {
				t.Fatal(err)
			}
			if !folderInfo.ModTime().Equal(when) {
				t.Errorf("the folder's time: %v", folderInfo.ModTime())
			}

			got := b.restore("d/a")
			if got != outcomeRestored {
				t.Fatalf("restore: %q", got)
			}
			dropCaches(t)
			data, err := os.ReadFile(source)
			if err != nil || string(data) != "content" {
				t.Errorf("back: %q, %v", data, err)
			}
			if folderInfo, err = os.Stat(folder); err != nil || !folderInfo.ModTime().Equal(when) {
				t.Errorf("the folder's time, back: %v, %v", folderInfo.ModTime(), err)
			}

			purged := b.purge("--older-than", "0s")
			if len(purged) != 1 || purged[0].Outcome != outcomePurged {
				t.Errorf("purged %+v", purged)
			}
			dropCaches(t)
			names, err := os.ReadDir(filepath.Join(at, "Atoll", "trash"))
			if err != nil || len(names) != 0 {
				t.Errorf("the trash holds %v, %v", names, err)
			}
		})
	}
}

// TestAPurgeForRoomLooksFirst: on each driver, the surplus copies prune sent there go for room only once a look at the
// copy that stays, on ext4, finds it as its row says: one a user deleted directly since is the deleted file's last
// data, and stays, changed, for its retention (specs.md §17; flaw 28 of conformance/models/README.md). The trash holds
// more than trash.max_size, a few bytes of the volume, at once.
func TestAPurgeForRoomLooksFirst(t *testing.T) {
	needRoot(t)
	for _, tc := range trashDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := newTrashBenchWith(t, v, at, "[trash]\nmax_size = \"0.000001%\"\n")
			writeBoth(t, b, "kept", strings.Repeat("k", 4096))
			writeBoth(t, b, "gone", strings.Repeat("g", 4096))
			b.scan(true)
			if outcomes := b.prune(); outcomes["kept"] != outcomeTrashed || outcomes["gone"] != outcomeTrashed {
				t.Fatalf("%v", outcomes)
			}
			if err := os.Remove(filepath.Join(b.keep, "media", "gone")); err != nil {
				t.Fatal(err)
			}
			dropCaches(t)
			got := map[string]string{}
			for _, i := range b.purge() {
				got[i.Path] = i.Why + " " + i.Outcome
			}
			if got["kept"] != "max-size purged" || got["gone"] != "max-size changed" {
				t.Errorf("%v", got)
			}
			dropCaches(t)
			if left := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM trash"); left != "gone" {
				t.Errorf("the trash holds %q", left)
			}
			data, err := os.ReadFile(filepath.Join(at, "Atoll", "trash", filepath.FromSlash(b.text("SELECT CAST(trash_path AS TEXT) FROM trash"))))
			if err != nil || len(data) != 4096 {
				t.Errorf("the entry that stays: %d bytes, %v", len(data), err)
			}
		})
	}
}

// TestPruneByHandlesPastEveryLimit: 5,025 bytes of path, as §15.8 says the trash needs no check.
// Past the 4095 bytes of a mergerfs branch, a walk goes only with walk.long_paths = "walk" (§15.8, 2026-11-19).
func TestPruneByHandlesPastEveryLimit(t *testing.T) {
	needRoot(t)
	for _, tc := range trashDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := newTrashBenchWith(t, v, at, "[walk]\nlong_paths = \"walk\"\n")
			name := strings.Repeat("n", 200)
			parts := make([]string, 25)
			for i := range parts {
				parts[i] = name
			}
			for _, top := range []string{b.keep, b.at} {
				if err := os.MkdirAll(filepath.Join(top, "media"), 0o755); err != nil {
					t.Fatal(err)
				}
				deepFile(t, filepath.Join(top, "media"), parts)
			}
			b.scan(true)
			logical := strings.Join(parts, "/") + "/deep"
			if got := b.prune()[logical]; got != outcomeTrashed {
				t.Errorf("%q", got)
			}
			if got := b.text("SELECT state FROM ops"); got != "done" {
				t.Errorf("the operation is %q", got)
			}
		})
	}
}

func deepFile(t *testing.T, root string, parts []string) {
	t.Helper()
	dir, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range parts {
		if err := unix.Mkdirat(dir, name, 0o755); err != nil {
			t.Fatal(err)
		}
		next, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_ = unix.Close(dir)
		dir = next
	}
	defer func() { _ = unix.Close(dir) }()
	file, err := unix.Openat(dir, "deep", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_ = unix.Close(file)
}

// TestRestoreStaysOnItsDisk: a folder on the way that is another mount is not entered, as nothing
// confirmed it (specs.md §17.1). The path goes one folder past it, so that a restore that entered it
// would make a folder there, where the kernel's EXDEV would refuse only the move.
func TestRestoreStaysOnItsDisk(t *testing.T) {
	needRoot(t)
	v := newVolume(t, fsExt4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newTrashBench(t, v, at)
	writeBoth(t, b, "d/sub/a", "content")
	b.scan(true)
	if got := b.prune()["d/sub/a"]; got != outcomeTrashed {
		t.Fatalf("%q", got)
	}
	other := filepath.Join(at, "media", "d")
	must(t, "mount", "-t", "tmpfs", "tmpfs", other)
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "umount", "-l", other).Run() })
	got := b.restore("d/sub/a")
	if got != outcomeIOError {
		t.Errorf("%q", got)
	}
	names, err := os.ReadDir(other)
	if err != nil || len(names) != 0 {
		t.Errorf("the other mount holds %v, %v", names, err)
	}
	if n := b.text("SELECT count(*) FROM ops WHERE kind IN ('restore', 'mkdir')"); n != "0" {
		t.Errorf("%s operations journaled", n)
	}
}

// TestATrashOnAnotherMount: the same on the way to the trash. The operation is over at once, so that
// nothing piles up from one run to the next.
func TestATrashOnAnotherMount(t *testing.T) {
	needRoot(t)
	v := newVolume(t, fsExt4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newTrashBench(t, v, at)
	writeBoth(t, b, "a", "content")
	b.scan(true)
	other := filepath.Join(at, "Atoll", "trash")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	must(t, "mount", "-t", "tmpfs", "tmpfs", other)
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "umount", "-l", other).Run() })
	for range 2 {
		if got := b.prune()["a"]; got != outcomeIOError {
			t.Fatalf("%q", got)
		}
	}
	names, err := os.ReadDir(other)
	if err != nil || len(names) != 0 {
		t.Errorf("the other mount holds %v, %v", names, err)
	}
	if n := b.text("SELECT count(*) FROM ops WHERE state = 'undone'"); n != "2" {
		t.Errorf("%s undone", n)
	}
	if n := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); n != "0" {
		t.Errorf("%s left planned", n)
	}
	if _, err := os.Lstat(filepath.Join(at, "media", "a")); err != nil {
		t.Errorf("the copy: %v", err)
	}
}

// TestAnotherFilesystemAtTheMountPath: its top has the inode of the top of any ext4, so only its device
// and mount tell, and the session stops writing through a handle that still answers (specs.md §10).
func TestAnotherFilesystemAtTheMountPath(t *testing.T) {
	needRoot(t)
	v := newVolume(t, fsExt4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newTrashBench(t, v, at)
	writeBoth(t, b, "a", "one")
	writeBoth(t, b, "b", "two")
	b.scan(true)
	other := newVolume(t, fsExt4)
	p := b.startStaged(&stage{Calls: []stagedCall{{Mount: at, Calls: []string{"rename", "link"}, Name: "a", Stop: true}}}, nil, nil, "prune", "--yes", "--json")
	p.actStopped(func() {
		must(t, "umount", "-l", at)
		mountVolume(t, other, "", at)
	})
	var out struct {
		Copies []copyItem `json:"copies"`
	}
	mustDo(t, json.Unmarshal(p.stdout.Bytes(), &out))
	if got := outcomesOf(out.Copies); got["b"] != outcomeIOError {
		t.Errorf("%v", got)
	}
	if _, err := os.Lstat(filepath.Join(at, "Atoll")); !os.IsNotExist(err) {
		t.Errorf("it wrote to what stands at the mount path now: %v", err)
	}
	if n := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); n != "1" {
		t.Errorf("%s left planned", n)
	}
}

// TestPruneOfARefusedName: written before the disk was mounted with windows_names, it cannot reach
// the trash, and stays (specs.md §17, §17.1).
func TestPruneOfARefusedName(t *testing.T) {
	needRoot(t)
	for _, tc := range trashDrivers[3:] {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			first := mountPoint(t)
			mountVolume(t, v, tc.driver, first, options...)
			if err := os.MkdirAll(filepath.Join(first, "media"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(first, "media", "a:b.mkv"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			must(t, "umount", first)
			time.Sleep(time.Second)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, append(options, "windows_names")...)
			b := newTrashBench(t, v, at)
			if err := os.WriteFile(filepath.Join(b.keep, "media", "a:b.mkv"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			b.scan(true)
			if got := b.prune()["a:b.mkv"]; got != outcomeNameRefused {
				t.Fatalf("%q", got)
			}
			if got := b.text("SELECT state FROM ops"); got != "undone" {
				t.Errorf("the operation is %q", got)
			}
			dropCaches(t)
			data, err := os.ReadFile(filepath.Join(at, "media", "a:b.mkv"))
			if err != nil || string(data) != "x" {
				t.Errorf("the copy: %q, %v", data, err)
			}
			names, err := os.ReadDir(filepath.Join(at, "Atoll", "trash"))
			if err != nil || len(names) != 0 {
				t.Errorf("the trash holds %v, %v", names, err)
			}
		})
	}
}

type mappedVolume struct {
	*volume
	name, sectors, real string
}

func newMapped(t *testing.T, fs fsKind, extra ...string) *mappedVolume {
	t.Helper()
	v := newVolume(t, fs, extra...)
	sectors := must(t, "blockdev", "--getsz", v.device)
	name := "atoll-" + strings.NewReplacer("/", "-", " ", "-").Replace(t.Name())
	must(t, "dmsetup", "create", "--noudevsync", "--noudevrules", name, "--table", "0 "+sectors+" linear "+v.device+" 0")
	must(t, "dmsetup", "mknodes")
	t.Cleanup(func() {
		_ = exec.CommandContext(context.Background(), "dmsetup", "remove", "-f", "--noudevsync", name).Run()
	})
	return &mappedVolume{volume: &volume{fs: v.fs, device: "/dev/mapper/" + name, uuid: v.uuid}, name: name, sectors: sectors, real: v.device}
}

func (m *mappedVolume) table(t *testing.T, table string) {
	t.Helper()
	// --nolockfs: the swap otherwise syncs the filesystem first, and a move answered on a live device
	// would always be durable by the time the device dies, which is what this is here to break.
	swapTable(t, m.name, table, "--nolockfs")
}

func (m *mappedVolume) fail(t *testing.T) {
	t.Helper()
	m.table(t, "0 "+m.sectors+" error")
}

func (m *mappedVolume) heal(t *testing.T) {
	t.Helper()
	m.table(t, "0 "+m.sectors+" linear "+m.real+" 0")
}

// failingDrivers are the drivers the tests of a device that fails run on: every kernel filesystem, btrfs among them
// since 2026-12-12 (TODO.md: no operation of Atoll ran on a failing btrfs device), and each NTFS driver.
var failingDrivers = []struct {
	name   string
	fs     fsKind
	driver string
}{
	{"ext4", fsExt4, ""},
	{"xfs", fsXFS, ""},
	{"btrfs", fsBtrfs, ""},
	{"ntfs3", fsNTFS, "ntfs3"},
	{"ntfs", fsNTFS, "ntfs"},
	{"ntfs-3g", fsNTFS, "ntfs-3g"},
}

// TestConfirmationOfAFailingDevice: the mount check still answers from the cache, the read past it
// does not, and nothing is written, not even a line of the journal (specs.md §10).
func TestConfirmationOfAFailingDevice(t *testing.T) {
	needRoot(t)
	for _, tc := range failingDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			m := newMapped(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, m.volume, tc.driver, at, options...)
			b := newTrashBench(t, m.volume, at)
			writeBoth(t, b, "a", "content")
			b.scan(true)
			must(t, "sync")
			if got := b.stateOf("v"); got.State != stateOnline {
				t.Fatalf("healthy: %+v", got)
			}
			m.fail(t)
			if outcome := b.prune()["a"]; outcome != "disk-unavailable" {
				t.Errorf("%q", outcome)
			}
			if got := b.text("SELECT count(*) FROM ops"); got != "0" {
				t.Errorf("%s operations on a dead disk", got)
			}
			// A scan finds it missing too, whether its walk fails or the cache answers the walk and the confirmation
			// does not: nothing it walked is recorded (specs.md §15.10).
			if r := b.scan(false).Disks[1]; r.State != stateMissing || r.Reason != reasonDeviceUnread && r.Reason != reasonIOError {
				t.Errorf("scan: %+v", r)
			}
			if got := b.text("SELECT count(*) FROM copies WHERE disk_id = 'v' AND gone_kind IS NOT NULL"); got != "0" {
				t.Errorf("%s clocks started on a dead disk", got)
			}
			m.heal(t)
		})
	}
}

// TestADeviceThatFailsDuringAnOperation: whatever a driver answered while the device was dead, once
// it is back the reprise finds the file in one place, and the catalog says the same place (specs.md
// §17.1, §17.2). A driver that said done on the strength of the move alone is what this catches: XFS
// answers a move on a dead device with success, so the point that matters is the one where the folders
// are made and the move is still to come.
func TestADeviceThatFailsDuringAnOperation(t *testing.T) {
	needRoot(t)
	for _, tc := range failingDrivers {
		for _, point := range []string{"journaled", "trash-folders", "moved", "target-synced"} {
			t.Run(tc.name+"/"+point, func(t *testing.T) {
				deviceFailure(t, tc.fs, tc.driver, point, 1, func(*trashBench) {}, "prune", "--yes")
			})
		}
	}
}

// TestADeviceThatFailsDuringARestore: the same on the way back.
func TestADeviceThatFailsDuringARestore(t *testing.T) {
	needRoot(t)
	for _, tc := range failingDrivers {
		for _, point := range []string{"journaled", "moved", "target-synced"} {
			t.Run(tc.name+"/"+point, func(t *testing.T) {
				deviceFailure(t, tc.fs, tc.driver, point, 2,
					func(b *trashBench) {
						if got := b.prune()["a"]; got != outcomeTrashed {
							t.Fatalf("%q", got)
						}
					},
					"trash", "restore", "--yes", "a")
			})
		}
	}
}

// deviceFailure kills the device when an operation reaches a point, brings it back, lets a run resolve
// what was left, and requires the disk and the catalog to agree. op is the id of that operation.
func deviceFailure(t *testing.T, fs fsKind, driver, point string, op int, prepare func(*trashBench), command ...string) {
	t.Helper()
	options := driverOptions(t, driver)
	m := newMapped(t, fs)
	at := mountPoint(t)
	mountVolume(t, m.volume, driver, at, options...)
	b := newTrashBench(t, m.volume, at)
	writeBoth(t, b, "a", "content")
	b.scan(true)
	prepare(b)
	must(t, "sync")
	p := b.startStaged(&stage{StopAt: point}, nil, nil, append(slices.Clone(command), "--json")...)
	if p.actStopped(func() { m.fail(t) }) == 0 {
		t.Fatalf("it never reached %s: %s%s", point, p.stdout.String(), p.stderr.String())
	}
	outcome := strings.TrimSpace(p.stdout.String())
	state := b.text("SELECT state FROM ops WHERE id = ?", op)
	t.Logf("while it was dead: %s, %s", outcome, state)
	if state == "done" && (point == "journaled" || point == "trash-folders") {
		t.Error("done, with the device dead before the move")
	}

	_ = exec.CommandContext(context.Background(), "umount", "-l", at).Run()
	time.Sleep(time.Second)
	if strings.HasSuffix(driver, "3g") {
		_ = exec.CommandContext(context.Background(), "pkill", "-9", "-f", driver+" "+m.device+" ").Run()
		time.Sleep(time.Second)
	}
	m.heal(t)
	options = mountableAgain(t, m.device, driver, options)
	if err := remount(t, m.volume, driver, at, options); err != nil {
		skipped(t, "the volume did not mount again: %v", err)
	}
	code, stdout, stderr := runAtoll(t.Context(), t, b.file, nil, append(slices.Clone(command), "--json")...)
	after := fmt.Sprintf("exit %d: %s%s", code, stdout, stderr)

	source := filepath.Join(at, "media", "a")
	dropCaches(t)
	// ntfs3 and the type ntfs keep no journal of their own: writes lost with the device can leave a name
	// and its record that disagree, which ntfs3 answers with ESTALE or EINVAL (measured). Atoll concludes
	// nothing from that, and only a repair can say more.
	if kernelNTFS(driver) {
		inTrash := filepath.Join(at, "Atoll", "trash", filepath.FromSlash(b.text("SELECT CAST(path2 AS TEXT) FROM ops WHERE id = 1")))
		for _, path := range []string{source, inTrash} {
			file, err := os.Open(path)
			if err != nil && !os.IsNotExist(err) {
				skipped(t, "a name and its record disagree (%v), and the operation is %s", err, b.text("SELECT state FROM ops WHERE id = ?", op))
			}
			if err == nil {
				_ = file.Close()
			}
		}
		if concludesNothing(t, b.text("SELECT state FROM ops WHERE id = ?", op), source, inTrash) {
			return
		}
	}
	_, sourceErr := os.Lstat(source)
	entries := b.trashEntries()
	if got := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); got != "0" {
		t.Errorf("%s operations left planned", got)
	}
	copies := b.text("SELECT count(*) FROM copies WHERE disk_id = 'v'")
	switch {
	case sourceErr == nil:
		// It is at its path: the catalog must say so, and hold no entry.
		if copies != "1" || len(entries) != 0 {
			t.Errorf("at its path, with %s rows and %d entries (%q)", copies, len(entries), after)
		}
	case os.IsNotExist(sourceErr):
		// It is in the trash: the entry must lead to it.
		if copies != "0" || len(entries) != 1 {
			t.Fatalf("gone, with %s rows and %d entries (%q)", copies, len(entries), after)
		}
		data, err := os.ReadFile(filepath.Join(at, "Atoll", "trash", filepath.FromSlash(entries[0].TrashPath)))
		if err != nil || string(data) != "content" {
			t.Errorf("the entry leads nowhere: %q, %v", data, err)
		}
	default:
		t.Fatal(sourceErr)
	}
}

func remount(t *testing.T, v *volume, driver, at string, options []string) error {
	t.Helper()
	opts := strings.Join(options, ",")
	var command []string
	switch driver {
	case "ntfs-3g", "lowntfs-3g":
		command = []string{driver}
	case "":
		command = []string{"mount"}
	case "ntfs":
		// No mount.ntfs helper, which would mount ntfs-3g instead.
		command = []string{"mount", "-i", "-t", driver}
	default:
		command = []string{"mount", "-t", driver}
	}
	if opts != "" {
		command = append(command, "-o", opts)
	}
	command = append(command, v.device, at)
	return attempt(t, command[0], command[1:]...)
}
