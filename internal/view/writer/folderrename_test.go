package writer

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// A folder's rename through the view names in its journal, before each rename runs until one went through, the holder
// about to make it and its folder's inode; once none made it, the first holder lost during its rename is named again,
// as it may have made it, and the operation stays planned of it; a holder that made it stays named, whatever a holder
// before it did (specs.md §21.2; conformance/models/README.md, flaw 19, the maintainer's remedy of 2026-11-24, and flaw
// 39's variant, his remedy (a) of 2026-12-04).
func TestAFolderRenameJournalsTheHolderThatMadeItOrTheFirstLost(t *testing.T) {
	for _, tc := range []struct {
		name      string
		eio       []string
		lost      bool
		disk      string
		wantState string
	}{
		{"both made it", nil, false, "t1", "done"},
		{"t1 lost, t2 made it", []string{"t1"}, false, "t2", "done"},
		{"both lost", []string{"t1", "t2"}, true, "t1", "planned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			keys := map[string]string{}
			for _, id := range []string{"t1", "t2"} {
				keys[id] = fmt.Sprintf("%d", b.inode(id, "Films"))
			}
			for _, id := range tc.eio {
				b.machine.setFail(b.mount[id], func(call, name string) error {
					if call == "rename" && name == "Movies" {
						return syscall.EIO
					}
					return nil
				})
			}
			err := b.w.Rename(t.Context(), "Films", "Movies", false, root)
			if lost := errors.Is(err, ops.ErrDiskLost); lost != tc.lost || !lost && err != nil {
				t.Fatalf("the rename: %v, lost %v, want %v", err, lost, tc.lost)
			}
			got := b.viewOpOf("rename")
			if want := tc.disk + " " + keys[tc.disk] + " " + tc.wantState; got != want {
				t.Errorf("the journal names %q, want %q", got, want)
			}
		})
	}
}

// A folder's rename through the view on holders none of which can be looked at tries nothing: it is undone, and the
// caller told a disk is lost; one holder that can be looked at and makes it makes the rename done (specs.md §21.2;
// conformance/models/README.md, flaw 39, the maintainer's remedy of 2026-12-04).
func TestAFolderRenameWhoseHoldersCannotBeLookedAt(t *testing.T) {
	for _, tc := range []struct {
		name        string
		eio         []string
		lost        bool
		disk, state string
	}{
		{"t1 cannot be looked at, t2 made it", []string{"t1"}, false, "t2", "done"},
		{"none can be looked at", []string{"t1", "t2"}, true, "", "undone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			// The holders fail once the rename is journaled, past its checks: the first time the view asks the time.
			b.machine.atNow = func() {
				for _, id := range tc.eio {
					b.machine.setFail(b.mount[id], func(call, name string) error {
						if call == "stat" && name == "Films" {
							return syscall.EIO
						}
						return nil
					})
				}
			}
			err := b.w.Rename(t.Context(), "Films", "Movies", false, root)
			if lost := errors.Is(err, ops.ErrDiskLost); lost != tc.lost || !lost && err != nil {
				t.Fatalf("the rename: %v, lost %v, want %v", err, lost, tc.lost)
			}
			got := b.viewOpOf("rename")
			if !strings.HasSuffix(got, " "+tc.state) || tc.disk != "" && !strings.HasPrefix(got, tc.disk+" ") {
				t.Errorf("the journal: %q, want it %s, of %q", got, tc.state, tc.disk)
			}
		})
	}
}

// viewOpOf gives the disk, file key and state of the one row of the view of a kind.
func (b *bench) viewOpOf(kind string) string {
	b.t.Helper()
	var disk, key, state string
	if err := b.w.db.QueryRowContext(b.t.Context(), `SELECT disk_id, COALESCE(file_key, ''), state FROM view_ops WHERE kind = ?`, kind).
		Scan(&disk, &key, &state); err != nil {
		b.t.Fatal(err)
	}
	return disk + " " + key + " " + state
}
