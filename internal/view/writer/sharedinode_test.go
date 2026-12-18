package writer

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
)

// showDir is a folder of a disk that shows the inode number real as shown, below it too: what a disk whose folder has
// the inode number another disk's folder has gives, as two disks made alike give their first folders. The bench's
// disks share one filesystem, whose inodes never meet.
type showDir struct {
	fsx.Dir
	real, shown uint64
}

// Unwrap gives the folder it wraps, as fsx.Fault's does, for the calls that act on two folders.
func (d *showDir) Unwrap() fsx.Dir { return d.Dir }

func (d *showDir) show(st fsx.Stat, err error) (fsx.Stat, error) {
	if err == nil && st.Ino == d.real {
		st.Ino = d.shown
	}
	return st, err
}

func (d *showDir) Info() (fsx.Stat, error) { return d.show(d.Dir.Info()) }

func (d *showDir) Stat(name string) (fsx.Stat, error) { return d.show(d.Dir.Stat(name)) }

func (d *showDir) OpenDir(name string) (fsx.Dir, error) {
	sub, err := d.Dir.OpenDir(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return &showDir{Dir: sub, real: d.real, shown: d.shown}, nil
}

// A folder's rename through the view names in its journal the holder about to make it by its disk and its folder's
// inode, whichever another holder's folder has: on two disks whose folders share an inode number, as two disks made
// alike give them, the holder that made it is named, or the first lost when none made it, never the other because its
// folder has the same number (specs.md §21.2; conformance/models/README.md, flaws 19 and 39's variant).
func TestAFolderRenameNamesItsHolderByItsDiskWhenTwoFoldersShareAnInode(t *testing.T) {
	for _, tc := range []struct {
		name      string
		eio       []string
		lost      bool
		disk      string
		wantState string
	}{
		{"t1 lost, t2 made it", []string{"t1"}, false, "t2", "done"},
		{"both lost", []string{"t1", "t2"}, true, "t1", "planned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			shared := b.inode("t1", "Films")
			b.machine.shown = map[string][2]uint64{b.mount["t2"]: {b.inode("t2", "Films"), shared}}
			b.reopen("t2")
			var logged lockedBuffer
			b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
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
			if got, want := b.viewOpOf("rename"), fmt.Sprintf("%s %d %s", tc.disk, shared, tc.wantState); got != want {
				t.Errorf("the journal names %q, want %q", got, want)
			}
			if tc.lost && !strings.Contains(logged.String(), "an operation of the view stays planned") {
				t.Errorf("the log does not say the rename stays planned:\n%s", logged.String())
			}
		})
	}
}

// A folder's rename whose only holder holding it is lost during its rename leaves the journal naming that holder as it
// named it before the rename ran, written once: a catalog that refuses to write it again then leaves the rename planned
// all the same, the log saying so, the caller told the disk is lost (specs.md §21.2; conformance/models/README.md, flaw
// 39's variant).
func TestAFolderRenameDoesNotNameItsLostHolderTwice(t *testing.T) {
	b := newBench(t, "ext4")
	key := b.inode("t1", "Films")
	// Gone from t2 behind the view's back: t2 holds nothing to rename.
	if err := os.RemoveAll(filepath.Join(b.mount["t2"], "media", "Films")); err != nil {
		t.Fatal(err)
	}
	var logged lockedBuffer
	b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
	b.exec(`CREATE TRIGGER named_again BEFORE UPDATE OF disk_id, file_key ON view_ops
		WHEN NEW.disk_id IS OLD.disk_id AND NEW.file_key IS OLD.file_key BEGIN SELECT RAISE(ABORT, 'named again'); END`)
	b.machine.setFail(b.mount["t1"], func(call, name string) error {
		if call == "rename" && name == "Movies" {
			return syscall.EIO
		}
		return nil
	})
	err := b.w.Rename(t.Context(), "Films", "Movies", false, root)
	if !errors.Is(err, ops.ErrDiskLost) || strings.Contains(err.Error(), "named again") {
		t.Fatalf("the rename: %v, want the disk lost alone", err)
	}
	if got, want := b.viewOpOf("rename"), fmt.Sprintf("t1 %d planned", key); got != want {
		t.Errorf("the journal names %q, want %q", got, want)
	}
	if !strings.Contains(logged.String(), "an operation of the view stays planned") {
		t.Errorf("the log does not say the rename stays planned:\n%s", logged.String())
	}
}

// The disks that hold a folder the view presents are those whose entry the catalog holds and those the view made it or
// something below it on, what it made followed to a folder's new name, never to a file's: a file made on one disk,
// deleted, made again on another and renamed into a folder made there leaves the first disk out of that folder's
// holders, as it holds nothing of it (specs.md §21.2).
func TestAFileRenamedIntoAFolderMakesNoOtherDiskItsHolder(t *testing.T) {
	b := newBenchWith(t, "ext4", "", 500, 400)
	ctx := t.Context()
	made := func(want string) {
		t.Helper()
		f, n, err := b.w.Create(ctx, "n.mkv", 0o644, root)
		if err != nil || n.Disk != want {
			t.Fatalf("made on %+v, %v, want on %s", n, err, want)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	made("t1")
	if err := b.w.Unlink(ctx, "n.mkv", root); err != nil {
		t.Fatal(err)
	}
	b.machine.free[b.mount["t1"]] = 60
	made("t2")
	if n, err := b.w.Mkdir(ctx, "Shows", 0o755, root); err != nil || n.Disk != "t2" {
		t.Fatalf("the folder made on %+v, %v", n, err)
	}
	if err := b.w.Rename(ctx, "n.mkv", "Shows/n.mkv", true, root); err != nil {
		t.Fatal(err)
	}
	if got, err := b.w.folderHolders(ctx, "Shows"); err != nil || !slices.Equal(got, []string{"t2"}) {
		t.Errorf("the folder's holders: %v, %v, want t2 alone", got, err)
	}
}
