package ops

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
)

// What a move puts back when it took a file that is no copy of it, as a program's save at the copy's name right before
// the move leaves it: rename(2) and RENAME_EXCHANGE move what a name holds when they run (specs.md §15.12, §17.2;
// conformance/models/README.md, flaw 13).

// save saves a file at a name below a mount as a program does, a new file renamed over it.
func save(t *testing.T, mount, rel, text string) {
	t.Helper()
	put(t, mount, rel+".new", text)
	if err := os.Rename(filepath.Join(mount, filepath.FromSlash(rel+".new")), filepath.Join(mount, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
}

// An exchange that took a file a program saved at one of its names right before it is exchanged back at once, each
// name synced, both folders given their times back, then synced: each name holds what it held before the exchange, and
// ErrExchangedBack says that neither rename happened. A disk that fails any step of that leaves the names for the table
// of §17.2, never said exchanged back, and loses nothing.
func TestAnExchangeThatTookAnotherFileIsExchangedBack(t *testing.T) {
	const saved = "a file saved at b"
	run := func(at int) (string, []string, error) {
		mount := newMount(t)
		put(t, mount, "media/a", "A")
		put(t, mount, "media/Films/b", "B")
		setMtimeAt(t, filepath.Join(mount, "media", "Films"), time.Unix(2000, 0))
		setMtimeAt(t, filepath.Join(mount, "media"), time.Unix(1000, 0))
		rowA, rowB := rowAt(t, mount, "a"), rowAt(t, mount, "Films/b")
		a := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "Films/b", FileKey: rowA.FileKey.String}
		b := &Op{ID: 8, Disk: "t1", Kind: catalog.OpRename, Path: "Films/b", Path2: "a", FileKey: rowB.FileKey.String}
		exchanges := 0
		var back []string
		_, _, _, _, err := openAt(t, mount, func(call, name string) error {
			if call == "exchange" {
				if exchanges++; exchanges == 1 {
					save(t, mount, "media/Films/b", saved)
				}
			}
			if exchanges > 1 {
				if back = append(back, call+" "+name); len(back) == at {
					return syscall.EIO
				}
			}
			return nil
		}).ExchangeFiles(a, b, rowA, rowB)
		return mount, back, err
	}
	mount, back, err := run(0)
	if !errors.Is(err, ErrExchangedBack) {
		t.Fatalf("the exchange gave %v, want it exchanged back", err)
	}
	if !holding(mount, "media/a", "A") || !holding(mount, "media/Films/b", saved) {
		t.Error("the names do not hold what they held before")
	}
	if a, b := statAt(t, mount, "media").Mtime.Sec, statAt(t, mount, "media/Films").Mtime.Sec; a != 1000 || b != 2000 {
		t.Errorf("the folders have the times %d and %d", a, b)
	}
	if len(back) < 2 {
		t.Fatalf("the exchange back made %q", back)
	}
	for i, call := range back {
		// A close that fails says nothing: each name and each folder was synced before it (closes).
		if closing(call) {
			continue
		}
		where := fmt.Sprintf("call %d of %d (%s) of the exchange back failing", i+1, len(back), call)
		mount, _, err := run(i + 1)
		if errors.Is(err, ErrExchangedBack) || !errors.Is(err, ErrGone) {
			t.Errorf("%s: %v, want the look's", where, err)
		}
		for _, text := range []string{"A", saved} {
			if !holding(mount, "media/a", text) && !holding(mount, "media/Films/b", text) {
				t.Errorf("%s: %q is lost", where, text)
			}
		}
	}
}

// A file a program saved at a copy's name right before its rename goes back to that name, from the one the rename gave
// it, while that name is free; when the look at what the rename brought fails, nothing is concluded of it, and it stays
// where the rename put it, for the table of §17.2 (invariant 4).
func TestARenameThatTookAnotherFilePutsItBack(t *testing.T) {
	const saved = "a file saved at a"
	for _, tc := range []struct {
		name string
		// fails says that the look of the put back at what the rename brought fails.
		fails bool
		at    string
	}{{"its look", false, "media/a"}, {"its look failing", true, "media/b"}} {
		t.Run(tc.name, func(t *testing.T) {
			mount := newMount(t)
			put(t, mount, "media/a", "film")
			row := rowAt(t, mount, "a")
			op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
			renamed, looks := false, 0
			_, _, err := openAt(t, mount, func(call, name string) error {
				switch {
				case call == "rename" && name == "b" && !renamed:
					renamed = true
					save(t, mount, "media/a", saved)
				case renamed && call == "stat" && name == "b":
					// The first is the rename's look at its copy, the second the put back's at what it brought.
					if looks++; looks == 2 && tc.fails {
						return syscall.EIO
					}
				}
				return nil
			}).RenameFile(op, row)
			if !errors.Is(err, ErrGone) {
				t.Fatalf("the rename gave %v, want the copy gone", err)
			}
			if !holding(mount, tc.at, saved) || !absent(mount, map[string]string{"media/a": "media/b", "media/b": "media/a"}[tc.at]) {
				t.Errorf("the file saved is not at %s alone", tc.at)
			}
		})
	}
}

// A move without RENAME_NOREPLACE whose source's name took another file once its copy was linked in tmp/ keeps that
// file at its name and moves the copy from the name in tmp/, which holds what the look found: a replacement since the
// look is a file saved after the move, as on a driver whose rename is one step, and the link at the target never is of
// another file than the copy. A disk that fails the unlink of the name in tmp/ is the disk lost, the copy at its new
// name, the name in tmp/ left for the reprise (specs.md §17.1).
func TestALinkedMoveWhoseSourceTookAnotherFileIsMade(t *testing.T) {
	const saved = "a file saved at a"
	for _, fails := range []bool{false, true} {
		mount := newMount(t)
		put(t, mount, "media/a", "film")
		row := rowAt(t, mount, "a")
		op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
		hook := onceAfter("link", "stat", func() { save(t, mount, "media/a", saved) }, asNTFS3G)
		_, _, err := openAt(t, mount, func(call, name string) error {
			if fails && call == "unlink" && name == "7.part" {
				return syscall.EIO
			}
			return hook(call, name)
		}).RenameFile(op, row)
		switch {
		case !holding(mount, "media/a", saved) || !holding(mount, "media/b", "film"):
			t.Errorf("failing %v: the file saved is not at its name, or the copy not at its new one", fails)
		case !fails && (err != nil || !absent(mount, "Atoll/tmp/7.part")):
			t.Errorf("%v; the name in tmp/ there: %v", err, !absent(mount, "Atoll/tmp/7.part"))
		case fails && (!errors.Is(err, ErrDiskLost) || !holding(mount, "Atoll/tmp/7.part", "film")):
			t.Errorf("the unlink failing: %v; the name in tmp/ there: %v", err, !absent(mount, "Atoll/tmp/7.part"))
		}
	}
}

// A copy edited or replaced at its name before its link in tmp/ is not moved: the look at the name in tmp/ finds what
// the link took, the link goes, nothing is at the target, ErrGone (specs.md §17.1).
func TestALinkedMoveOfAnotherFileThanTheCopyMovesNothing(t *testing.T) {
	const saved = "a file saved at a"
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	row := rowAt(t, mount, "a")
	op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
	hook := once("link", func() { save(t, mount, "media/a", saved) }, asNTFS3G)
	_, _, err := openAt(t, mount, hook).RenameFile(op, row)
	if !errors.Is(err, ErrGone) || !holding(mount, "media/a", saved) || !absent(mount, "media/b") || !absent(mount, "Atoll/tmp/7.part") {
		t.Errorf("%v; at b: %v; in tmp/: %v", err, !absent(mount, "media/b"), !absent(mount, "Atoll/tmp/7.part"))
	}
}

// A file found at the target of a move through tmp/ that is not the copy was saved there since, as that move brings
// nothing but the copy it looked at: it stays at that name, where the same on a driver whose rename is one step may be
// what the rename brought, and goes back (specs.md §15.12, step 4, §17.1).
func TestWhatIsSavedAtTheTargetOfALinkedMoveStays(t *testing.T) {
	const saved = "a file saved at b"
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	row := rowAt(t, mount, "a")
	op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
	// The rename's look at its target is the first stat of b once tmp/ is synced for the name that went.
	hook := onceAfter("sync", "stat", func() { save(t, mount, "media/b", saved) }, asNTFS3G)
	synced := false
	_, _, err := openAt(t, mount, func(call, name string) error {
		if call == "sync" && name == "tmp" {
			synced = true
		}
		if !synced {
			return asNTFS3G(call, name)
		}
		return hook(call, name)
	}).RenameFile(op, row)
	if !errors.Is(err, ErrGone) || !holding(mount, "media/b", saved) || !absent(mount, "media/a") {
		t.Errorf("%v; the file saved at b: %v; a name at a: %v", err, holding(mount, "media/b", saved), !absent(mount, "media/a"))
	}
}

// A folder's rename that took what a program put at its name right before it, a folder, as a tool that rotates one makes,
// or a file, puts it back, without replacing anything: synced at its name, both folders given their times back, then
// synced, with nothing said; the folder journaled stays where the program left it (specs.md §15.12, Folders, §17.2;
// conformance/models/README.md, flaw 14). So too on a disk without RENAME_NOREPLACE, where a folder goes back by a look and
// a plain rename, as it has no link.
func TestAFolderRenameThatTookAnotherPutsItBack(t *testing.T) {
	for _, driver := range []struct {
		name string
		fail func(call, name string) error
	}{{"ext4", nil}, {"ntfs-3g", asNTFS3G}} {
		for _, folder := range []bool{true, false} {
			t.Run(driver.name+map[bool]string{true: ", a folder", false: ", a file"}[folder], func(t *testing.T) {
				var logged bytes.Buffer
				old := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
				defer slog.SetDefault(old)
				mount := newMount(t)
				put(t, mount, "media/d/f", "film")
				media := filepath.Join(mount, "media")
				op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "d", Path2: "e", FileKey: keyAt(t, mount, "media/d")}
				setMtimeAt(t, media, time.Unix(1000, 0))
				rotated := false
				var calls []string
				err := openAt(t, mount, func(call, name string) error {
					if !rotated && call == "rename" && name == "e" {
						rotated = true
						if err := os.Rename(filepath.Join(media, "d"), filepath.Join(media, "d.old")); err != nil {
							t.Fatal(err)
						}
						if folder {
							put(t, mount, "media/d/new", "a new folder's")
						} else {
							put(t, mount, "media/d", "a file")
						}
					}
					calls = append(calls, call+" "+name)
					if driver.fail != nil {
						return driver.fail(call, name)
					}
					return nil
				}).RenameFolder(op)
				if !errors.Is(err, ErrGone) {
					t.Fatalf("the rename gave %v, want the folder gone", err)
				}
				back := map[bool]string{true: "media/d/new", false: "media/d"}[folder]
				if !holding(mount, back, map[bool]string{true: "a new folder's", false: "a file"}[folder]) || !absent(mount, "media/e") ||
					!holding(mount, "media/d.old/f", "film") {
					t.Error("what the rename took is not back at its name alone, or the folder journaled moved")
				}
				if got := statAt(t, mount, "media").Mtime.Sec; got != 1000 {
					t.Errorf("the folder has the time %d", got)
				}
				last := max(slices.Index(calls, "rename d"), slices.Index(calls, "plainrename d"), slices.Index(calls, "unlink e"))
				var after []string
				for _, call := range calls[last+1:] {
					switch strings.Fields(call)[0] {
					case "syncentry", "setmtime", "sync":
						after = append(after, call)
					}
				}
				if want := []string{"syncentry d", "setmtime media", "setmtime media", "sync media", "sync media"}; last < 0 || !slices.Equal(after, want) {
					t.Errorf("after the put back: %q, want %q", after, want)
				}
				if logged.Len() != 0 {
					t.Errorf("said: %s", logged.String())
				}
			})
		}
	}
}
