package writer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// A folder the view renames or removes is told the caller again, ESTALE, when every disk that holds it holds at its
// name another folder than its check found there, put at that name since: nothing was renamed or removed, the other
// folder stays where it is, and the kernel looks the path up again and asks once more (specs.md §21.2; scrutineer's
// finding 9, 2026-12-09, and its review that day). Before, the folder's rename answered that the folder was not
// found, and its removal that it was removed, though it stayed. at is the call, counted from 1 among those of fsx on a
// disk that name the folder, the check's look first, before which the other folder takes the name.
func TestWriterTellsAFolderChangedSinceItsCheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		folder string
		disks  []string
		setup  func(b *bench)
		do     func(b *bench) error
	}{
		{"renamed", "Films", []string{"t1", "t2"}, func(*bench) {}, func(b *bench) error {
			return b.w.Rename(b.t.Context(), "Films", "Movies", false, root)
		}},
		{"removed", "Series", []string{"t2"}, func(b *bench) {
			if _, err := b.w.Mkdir(b.t.Context(), "Series", 0o750, root); err != nil {
				b.t.Fatal(err)
			}
			if n := b.lookup("Series"); n == nil || n.Disk != "t2" {
				b.t.Fatalf("Series made on %+v, want t2", n)
			}
		}, func(b *bench) error {
			return b.w.Rmdir(b.t.Context(), "Series", root)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// t2 has the most room, so that a new folder goes there.
			b := newBenchWith(t, "ext4", "", 50, 500)
			tc.setup(b)
			open := b.journaled()
			var all []func() []string
			for _, disk := range tc.disks {
				media := filepath.Join(b.mount[disk], "media")
				planted := filepath.Join(media, "Planted")
				if err := os.Mkdir(planted, 0o755); err != nil {
					t.Fatal(err)
				}
				all = append(all, b.swapAt(disk, "", tc.folder, 2, func() {
					if err := os.Rename(filepath.Join(media, tc.folder), filepath.Join(media, tc.folder+".old")); err != nil {
						t.Error(err)
					}
					if err := os.Rename(planted, filepath.Join(media, tc.folder)); err != nil {
						t.Error(err)
					}
				}))
			}
			calls := func() (out [][]string) {
				for _, c := range all {
					out = append(out, c())
				}
				return out
			}
			err := tc.do(b)
			if !errors.Is(err, ops.ErrChanged) {
				t.Errorf("%v, want ops.ErrChanged, at the calls %v", err, calls())
			}
			for _, disk := range tc.disks {
				media := filepath.Join(b.mount[disk], "media")
				for _, folder := range []string{tc.folder, tc.folder + ".old"} {
					if info, err := os.Lstat(filepath.Join(media, folder)); err != nil || !info.IsDir() {
						t.Errorf("%s on %s: %v, at the calls %v", folder, disk, err, calls())
					}
				}
				if _, err := os.Lstat(filepath.Join(media, "Movies")); err == nil {
					t.Errorf("Movies made on %s, at the calls %v", disk, calls())
				}
			}
			if got := b.journaled(); got != open {
				t.Errorf("%d operations of the view left open, want %d", got, open)
			}
		})
	}
}
