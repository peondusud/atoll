package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
