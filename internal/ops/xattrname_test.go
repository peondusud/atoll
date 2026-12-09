package ops

import (
	"errors"
	"syscall"
	"testing"
)

// An extended attribute of anything but a file or a folder, which Linux keeps on those alone, is refused, EPERM, as the
// filesystem refuses it, with no call by its name: such a call reached what another account put at that name since the
// look, a file of theirs given or stripped of an attribute (specs.md §21.2; the review of 2026-12-09 of scrutineer's
// fixes). Series/latest is a symbolic link the check found; the planted file takes its name as the call by name runs.
func TestAnAttributeOfASymbolicLinkIsRefusedByNoName(t *testing.T) {
	for _, tc := range []struct {
		name string
		call string
		do   func(d *Disk, c Checked) error
	}{
		{"set", "setxattr", func(d *Disk, c Checked) error {
			return d.SetUserXattr("Series/latest", "user.a", []byte("1"), 0, c)
		}},
		{"removed", "removexattr", func(d *Disk, c Checked) error {
			return d.RemoveUserXattr("Series/latest", "user.b", c)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newPlantedTree(t)
			if err := syscall.Setxattr(tr.path("Planted/file"), "user.b", []byte("1"), 0); err != nil {
				t.Fatal(err)
			}
			c := tr.pin("Series/latest")
			planted := "Planted/file"
			fail := firesAt(tc.call, "latest", func() {
				tr.swapIn("file", "Series/latest")
				planted = "Series/latest"
			})
			err := tc.do(openAt(t, tr.mount, fail), c)
			if !errors.Is(err, syscall.EPERM) {
				t.Errorf("%v, want EPERM", err)
			}
			if size, err := syscall.Getxattr(tr.path(planted), "user.a", nil); err == nil || size > 0 {
				t.Errorf("the planted file at %s took user.a: %d, %v", planted, size, err)
			}
			if size, err := syscall.Getxattr(tr.path(planted), "user.b", nil); err != nil || size != 1 {
				t.Errorf("the planted file at %s lost user.b: %d, %v", planted, size, err)
			}
		})
	}
}
