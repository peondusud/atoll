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
	"testing"
)

// TestTopologyAndImmutable: two filesystems on device-mapper targets of one loop device live on that one disk, and
// one on a loop device of its own on another, as atoll disk add reads them to refuse two filesystems of a pool on
// one disk (R-06); and the folder under a mount point reads immutable, or not, through the clone of its parent's
// mount, whatever the disk mounted over it holds (specs.md §10).
func TestTopologyAndImmutable(t *testing.T) {
	needRoot(t)
	img := filepath.Join(t.TempDir(), "two.img")
	mustDo(t, os.WriteFile(img, nil, 0o600))
	const mb = 256
	mustDo(t, os.Truncate(img, mb<<20))
	loop := must(t, "losetup", "-f", "--show", img)
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "losetup", "-d", loop).Run() })
	half := int64(mb<<20) / 512 / 2
	var mapped []string
	for i := range 2 {
		name := fmt.Sprintf("atoll-topology-%d-%d", os.Getpid(), i)
		// No udev here: the node comes from mknodes, as newMapped does.
		must(t, "dmsetup", "create", "--noudevsync", "--noudevrules", name, "--table", fmt.Sprintf("0 %d linear %s %d", half, loop, int64(i)*half))
		must(t, "dmsetup", "mknodes")
		t.Cleanup(func() {
			_ = exec.CommandContext(context.Background(), "dmsetup", "remove", "-f", "--noudevsync", name).Run()
		})
		must(t, "mkfs.ext4", "-q", "/dev/mapper/"+name)
		mapped = append(mapped, "/dev/mapper/"+name)
	}
	other := newVolume(t, fsExt4)
	at := []string{mountPoint(t), mountPoint(t), mountPoint(t)}
	for _, p := range at {
		mustDo(t, os.MkdirAll(p, 0o755))
	}
	// Immutable before the mount, and mutable again before the folders go.
	must(t, "chattr", "+i", at[0])
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "chattr", "-i", at[0]).Run() })
	mount(t, at[0], "mount", mapped[0])
	mount(t, at[1], "mount", mapped[1])
	mountVolume(t, other, "", at[2])

	uuidOf := func(device string) string { return must(t, "blkid", "-p", "-s", "UUID", "-o", "value", device) }
	added := []*lookedDisk{{ID: "t1", UUID: uuidOf(mapped[0]), Mount: at[0], FS: fsExt4, Root: "media"},
		{ID: "t2", UUID: uuidOf(mapped[1]), Mount: at[1], FS: fsExt4, Root: "media"}, diskOf(other, at[2])}
	added[2].ID = "t3"
	for _, d := range added {
		mustDo(t, os.MkdirAll(filepath.Join(d.Mount, "media"), 0o755))
	}
	type said struct {
		Physical []string `json:"physical_disks"`
		Warnings []string `json:"warnings"`
	}
	add := func(in, d *lookedDisk) (int, []byte, string) {
		file, _ := newCatalog(t, in.toml())
		return runAtoll(t.Context(), t, file, nil, "disk", "add", d.Mount, "--id", d.ID, "--dry-run", "--json")
	}
	look := func(in, d *lookedDisk) said {
		t.Helper()
		code, stdout, stderr := add(in, d)
		var out said
		if err := json.Unmarshal(stdout, &out); code != exitDone || err != nil {
			t.Fatalf("disk add %s: exit %d, %v: %s%s", d.ID, code, err, stdout, stderr)
		}
		return out
	}
	base := filepath.Base(loop)
	for i, want := range []string{base, base, filepath.Base(other.device)} {
		beside := added[2]
		if i == 2 {
			beside = added[0]
		}
		got := look(beside, added[i])
		if !slices.Equal(got.Physical, []string{want}) {
			t.Errorf("%s: on %v, want %s", added[i].Mount, got.Physical, want)
		}
		if slices.Contains(got.Warnings, "not-immutable") != (i != 0) || slices.Contains(got.Warnings, "immutable-unchecked") {
			t.Errorf("%s: %+v", added[i].Mount, got.Warnings)
		}
	}
	if code, stdout, stderr := add(added[0], added[1]); code == exitDone {
		t.Errorf("two filesystems of %s in one pool: %s%s", loop, stdout, stderr)
	}
}
