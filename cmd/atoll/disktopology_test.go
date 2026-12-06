package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/names"
)

// topoDisk is fakeDisk on a machine that tells which physical disks a filesystem lives on, and whether the folder under
// a mount point is immutable (disks.Topology), with the pool's other disks mounted or not.
type topoDisk struct {
	*fakeDisk
	// others are the mount points of the pool's other disks that are mounted.
	others []string
	// physical gives the physical disks below a filesystem, by its UUID; physErr fails that look instead.
	physical map[string][]string
	physErr  map[string]error
	// immutable is what the look at the folder under the new disk's mount point says; immErr fails it instead.
	immutable bool
	immErr    error
}

func (f *topoDisk) Mount(mount string) disks.MountSeen {
	if slices.Contains(f.others, mount) {
		return disks.MountSeen{Path: disks.PathOK, Entry: &disks.MountEntry{Root: "/", MountPoint: mount, FSType: "ext4",
			MountOptions: []string{"rw"}, SuperOptions: []string{"rw"}}}
	}
	return f.fakeDisk.Mount(mount)
}

func (f *topoDisk) PhysicalDisks(_ names.Filesystem, _ *disks.MountEntry, uuid string) ([]string, error) {
	if err := f.physErr[uuid]; err != nil {
		return nil, err
	}
	return f.physical[uuid], nil
}

func (f *topoDisk) MountPointImmutable(string) (bool, error) { return f.immutable, f.immErr }

// A disk on a physical disk another disk of the pool lives on is refused (R-06, invariant 8); one on its own is taken,
// with the physical disks it lives on in the output. What cannot be told is a warning, never a refusal: a look that
// fails, at the new disk or at another, or another disk not mounted; and so is a folder under the mount point that is
// not immutable, or whose flag cannot be read (specs.md §10).
func TestDiskAddChecksThePhysicalDisks(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.db")
	t1 := filepath.Join(dir, "t1")
	const old, added = "3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3b", "7a2b4c6d-8e0f-4a1b-9c2d-3e4f5a6b7c8d"
	text := []byte("pool_id = \"p\"\ncatalog = " + strconv.Quote(file) + "\n[view]\nmount = " + strconv.Quote(filepath.Join(dir, "pool")) +
		"\n[[disk]]\nid = \"t1\"\nuuid = \"" + old + "\"\nmount = " + strconv.Quote(t1) + "\nfs = \"ext4\"\n")
	c, err := config.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(dir, "u2")
	if err := os.MkdirAll(filepath.Join(mount, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("no sysfs")
	for _, tc := range []struct {
		name     string
		machine  topoDisk
		refused  string
		warnings []string
		physical []string
	}{
		{"on t1's physical disk", topoDisk{others: []string{t1}, immutable: true,
			physical: map[string][]string{old: {"sda", "sdb"}, added: {"sdb"}}}, "lives on sdb, as disk \"t1\" does", nil, nil},
		{"on its own", topoDisk{others: []string{t1}, immutable: true,
			physical: map[string][]string{old: {"sda"}, added: {"sdb"}}}, "", nil, []string{"sdb"}},
		{"not immutable", topoDisk{others: []string{t1},
			physical: map[string][]string{old: {"sda"}, added: {"sdb"}}}, "", []string{warnNotImmutable}, []string{"sdb"}},
		{"its flag unread", topoDisk{others: []string{t1}, immErr: failed,
			physical: map[string][]string{old: {"sda"}, added: {"sdb"}}}, "", []string{warnImmutableUnchecked}, []string{"sdb"}},
		{"its own physical disks unread", topoDisk{others: []string{t1}, immutable: true,
			physical: map[string][]string{old: {"sdb"}}, physErr: map[string]error{added: failed}}, "", []string{warnTopologyUnchecked}, nil},
		{"t1 not mounted", topoDisk{immutable: true,
			physical: map[string][]string{old: {"sdb"}, added: {"sdb"}}}, "", []string{warnTopologyUnchecked}, []string{"sdb"}},
		{"t1's physical disks unread", topoDisk{others: []string{t1}, immutable: true,
			physical: map[string][]string{added: {"sdb"}}, physErr: map[string]error{old: failed}}, "", []string{warnTopologyUnchecked}, []string{"sdb"}},
	} {
		tc.machine.fakeDisk = &fakeDisk{mount: mount, fsType: "ext4", options: []string{"rw"}}
		var stderr bytes.Buffer
		a, err := checkDiskAdd(t.Context(), c, &tc.machine, text, &diskAddArgs{mount: mount}, &stderr)
		if tc.refused != "" {
			if err == nil || !strings.Contains(err.Error(), tc.refused) || !strings.Contains(err.Error(), "R-06") {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !slices.Equal(a.out.Warnings, tc.warnings) || !slices.Equal(a.out.PhysicalDisks, tc.physical) {
			t.Errorf("%s: warnings %v, physical disks %v", tc.name, a.out.Warnings, a.out.PhysicalDisks)
		}
		if (len(tc.warnings) > 0) != (stderr.Len() > 0) {
			t.Errorf("%s: %q", tc.name, stderr.String())
		}
	}
}
