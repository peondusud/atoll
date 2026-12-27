package ops

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

func TestWhatIsNoFileAtAName(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "media/Films/a.mkv", "film")
	at := func(name string) string { return filepath.Join(mount, "media", filepath.FromSlash(name)) }
	if err := os.Mkdir(at("Films/folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"Films/link": "a.mkv", "Shows": "Films"} {
		if err := os.Symlink(to, at(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(at("Films/pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := openAt(t, mount, nil)
	for name, want := range map[string]bool{
		"Films/a.mkv": false, "Films/folder": true, "Films/link": true, "Films/pipe": true, "Films/none": false, "None/a.mkv": false,
		"Shows/a.mkv": true, "Shows/folder/deep": true, "Films/a.mkv/below": false, "Films/pipe/below": false, "Films/link/below": true,
	} {
		if got, err := d.NoFileAt(name); err != nil || got != want {
			t.Errorf("%s: %v, %v, want %v", name, got, err, want)
		}
	}
	for _, name := range []string{"Films", "folder"} {
		fails := openAt(t, mount, func(call, of string) error {
			if call == "stat" && of == name {
				return syscall.EIO
			}
			return nil
		})
		if got, err := fails.NoFileAt("Films/folder"); err == nil || got {
			t.Errorf("a look at %s that fails: %v, %v, want its error", name, got, err)
		}
	}
	if err := errors.Join(os.Rename(mount, mount+".gone"), os.Mkdir(mount, 0o755)); err != nil {
		t.Fatal(err)
	}
	if got, err := d.NoFileAt("Films/none"); !errors.Is(err, ErrDiskLost) || got {
		t.Errorf("another folder at its mount point: %v, %v, want the disk lost", got, err)
	}
}

func TestAFileTheViewPutAtANameJustExchangedStays(t *testing.T) {
	const saved = "a file saved since"
	for _, tc := range []struct {
		name, at string
		view     bool
		link     bool
		stays    bool
	}{
		{"by the view, at the first", "a", true, false, true},
		{"by the view, at the second", "Films/b", true, false, true},
		{"by a program, at the first", "a", false, false, false},
		{"by a program, at the second", "Films/b", false, false, false},
		{"a link, whatever put it there", "a", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mount := newMount(t)
			put(t, mount, "media/a", "A")
			put(t, mount, "media/Films/b", "B")
			rowA, rowB := rowAt(t, mount, "a"), rowAt(t, mount, "Films/b")
			a := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "Films/b", FileKey: rowA.FileKey.String}
			b := &Op{ID: 8, Disk: "t1", Kind: catalog.OpRename, Path: "Films/b", Path2: "a", FileKey: rowB.FileKey.String}
			exchanged, done := false, false
			d := openAt(t, mount, func(call, _ string) error {
				if exchanged && !done {
					done = true
					if tc.link {
						if err := errors.Join(os.Remove(filepath.Join(mount, "media", "a")), os.Symlink("nowhere", filepath.Join(mount, "media", "a"))); err != nil {
							t.Error(err)
						}
					} else {
						save(t, mount, "media/"+tc.at, saved)
					}
				}
				exchanged = exchanged || call == "exchange"
				return nil
			})
			d.LeaveWhatIsPutBy(func(path, _ string) bool { return tc.view && path == tc.at })
			_, _, _, _, err := d.ExchangeFiles(a, b, rowA, rowB)
			if !errors.Is(err, ErrGone) && !errors.Is(err, ErrExchangedBack) || errors.Is(err, ErrExchangedBack) == tc.stays {
				t.Errorf("the exchange gave %v, want it exchanged back %v", err, !tc.stays)
			}
			other := map[string]string{"a": "Films/b", "Films/b": "a"}[tc.at]
			if !tc.link && holding(mount, "media/"+tc.at, saved) != tc.stays || !tc.link && holding(mount, "media/"+other, saved) == tc.stays {
				t.Errorf("the file saved is not where it was put %v", tc.stays)
			}
		})
	}
}

func TestAnExchangeSaysWhatItMoved(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "media/a", "A")
	put(t, mount, "media/Films/b", "BB")
	rowA, rowB := rowAt(t, mount, "a"), rowAt(t, mount, "Films/b")
	a := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "Films/b", FileKey: rowA.FileKey.String}
	b := &Op{ID: 8, Disk: "t1", Kind: catalog.OpRename, Path: "Films/b", Path2: "a", FileKey: rowB.FileKey.String}
	movedA, movedB, seenA, seenB, err := openAt(t, mount, nil).ExchangeFiles(a, b, rowA, rowB)
	if err != nil || movedA == nil || movedB == nil || seenA == nil || seenB == nil {
		t.Fatalf("%+v, %+v, %+v, %+v, %v, want both moved and both seen", movedA, movedB, seenA, seenB, err)
	}
	if keyOf(&movedA.Stat) != rowA.FileKey.String || keyOf(&movedB.Stat) != rowB.FileKey.String || movedA.Stat.Size != 1 || movedB.Stat.Size != 2 {
		t.Errorf("moved %+v and %+v", movedA.Stat, movedB.Stat)
	}
	if !holding(mount, "media/a", "BB") || !holding(mount, "media/Films/b", "A") {
		t.Error("the names are not exchanged")
	}
}
