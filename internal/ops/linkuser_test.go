package ops

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

// A hard link the view asks for is made of the file its look found, by its inode, even at a name the check did not
// pin: another file put at that name since is not linked, and ErrChanged says so (specs.md §21.2).
func TestAHardLinkIsMadeOfTheFileItsLookFoundAlone(t *testing.T) {
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid()) //nolint:gosec // an account's number
	like := func(string) (*fsx.Stat, error) { return &fsx.Stat{Mode: 0o755, Uid: uid, Gid: gid}, nil }
	tr := newPlantedTree(t)
	key := tr.key("Series/e01")
	c := tr.pin("Series")
	tr.swapIn("file", "Series/e01")
	if _, err := openAt(t, tr.mount, nil).LinkUser("Series/e01", "Series/e02", key, like, c); !errors.Is(err, ErrChanged) {
		t.Errorf("%v, want ErrChanged", err)
	}
	tr.plantedFile(t, "Series/e01")
	tr.absent(t, "Series/e02")
}

// The name a link made of another file than the one asked for goes again, and what stops that is said with the
// change: a disk lost as the name goes, or as its folder is synced (specs.md §21.2; scrutineer's finding 9,
// 2026-12-09).
func TestAStrayLinkThatCannotGoSaysSo(t *testing.T) {
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid()) //nolint:gosec // an account's number
	like := func(string) (*fsx.Stat, error) { return &fsx.Stat{Mode: 0o755, Uid: uid, Gid: gid}, nil }
	for _, tc := range []struct{ call, at string }{{"unlink", "e02"}, {"sync", "Series"}} {
		t.Run(tc.call, func(t *testing.T) {
			tr := newPlantedTree(t)
			c := tr.pin("Series", "Series/e01")
			key := tr.key("Series/e01")
			swap := firesAt("link", "e02", func() { tr.swapIn("file", "Series/e01") })
			linked := false
			fail := func(call, at string) error {
				_ = swap(call, at)
				linked = linked || call == "link"
				if linked && call == tc.call && at == tc.at {
					return syscall.EIO
				}
				return nil
			}
			_, err := openAt(t, tr.mount, fail).LinkUser("Series/e01", "Series/e02", key, like, c)
			if !errors.Is(err, ErrChanged) || !errors.Is(err, ErrDiskLost) {
				t.Errorf("%v, want the change and the disk lost", err)
			}
		})
	}
}
