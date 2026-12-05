package ops

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/watch"
)

// What a catalog rebuild finds in a disk's trash: an operation's folder that holds one file, below folders of its
// path; a repair's that holds the chunks of one file. Anything else is no entry, and is told of: a name that is no
// date or no operation's, an empty folder, two files, a link, chunks of two files or what is no chunk (specs.md §9,
// §17).
func TestFoundTrash(t *testing.T) {
	mount := t.TempDir()
	trash := filepath.Join(mount, "Atoll", "trash")
	write := func(path, text string) {
		t.Helper()
		full := filepath.Join(trash, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("2026-01-02/9/a/b.mkv", "four")
	write("2026-01-02/3.chunks/c.mkv/00000000", "abc")
	write("2026-01-02/3.chunks/c.mkv/00000007", "")
	write("2026-01-02/4/x", "1")
	write("2026-01-02/4/y", "2")
	write("2026-01-02/5.chunks/d/00000000", "1")
	write("2026-01-02/5.chunks/e/00000000", "2")
	write("2026-01-02/6.chunks/f/notes", "3")
	write("2026-01-02/07/g", "leading zero")
	write("2026-1-2/8/h", "no date as Atoll writes one")
	write("2026-01-01/2/i", "an earlier date")
	if err := os.MkdirAll(filepath.Join(trash, "2026-01-02", "10"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(trash, "2026-01-02", "11"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", filepath.Join(trash, "2026-01-02", "11", "link")); err != nil {
		t.Fatal(err)
	}
	d, err := Open(&onDisk{}, &config.Disk{ID: "t1", Mount: mount, Workdir: "Atoll"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var left []string
	found, err := d.FoundTrash(func(place, why string) { left = append(left, place+": "+why) }, watch.Unbounded)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range found {
		key := "no inode"
		if e.FileKey != "" {
			key = "inode"
		}
		got = append(got, strings.Join([]string{e.Day.Format("2006-01-02"), e.TrashPath, e.Path, key}, " ")+" "+strconv.FormatInt(e.Size, 10))
		if e.Chunks != strings.Contains(e.TrashPath, ".chunks/") {
			t.Errorf("%+v", e)
		}
		// A file's modification time, as found, which its entry records (migration 0031); none for chunks.
		if e.Chunks {
			if e.MtimeNS.Valid {
				t.Errorf("chunks with a modification time: %+v", e)
			}
		} else if st, err := os.Stat(filepath.Join(trash, filepath.FromSlash(e.TrashPath))); err != nil || !e.MtimeNS.Valid ||
			e.MtimeNS.Int64 != st.ModTime().UnixNano() {
			t.Errorf("%+v: the file's modification time, %v", e, err)
		}
	}
	want := []string{
		"2026-01-01 2026-01-01/2/i i inode 15",
		"2026-01-02 2026-01-02/3.chunks/c.mkv c.mkv no inode 3",
		"2026-01-02 2026-01-02/9/a/b.mkv a/b.mkv inode 4",
	}
	if !slices.Equal(got, want) {
		t.Errorf("found %q", got)
	}
	wantLeft := []string{
		"2026-01-02/07: no operation's",
		"2026-01-02/4: holds 2 files",
		"2026-01-02/5.chunks: holds the chunks of several files",
		"2026-01-02/6.chunks: holds what is no chunk",
		"2026-01-02/10: holds 0 files",
		"2026-01-02/11: holds what is no file or folder",
		"2026-1-2: not a date",
	}
	slices.Sort(left)
	slices.Sort(wantLeft)
	if !slices.Equal(left, wantLeft) {
		t.Errorf("left %q", left)
	}
	// A disk with no trash has none.
	empty, err := Open(&onDisk{}, &config.Disk{ID: "t2", Mount: t.TempDir(), Workdir: "Atoll"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	if none, err := empty.FoundTrash(func(string, string) { t.Error("told of something") }, watch.Unbounded); err != nil || none != nil {
		t.Errorf("%v, %v", none, err)
	}
	// What is past the limits of a walk of the disk's own folders is not read: the entry is told of, and stays.
	left = nil
	found, err = d.FoundTrash(func(place, why string) { left = append(left, place+": "+why) }, watch.Limits{MaxPath: len("2026-01-02/9/a/b.mkv") - 1})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(found, func(e FoundEntry) bool { return e.OpID == 9 }) || !slices.Contains(left, "2026-01-02/9: holds a place past the limit of a mergerfs branch") {
		t.Errorf("past the limit: found %+v, left %q", found, left)
	}
}

// The entries of a date come by operation, as numbers, whatever order the folder lists them in; a name that is no
// date stops nothing after it; and what is no file or folder below a folder of an entry makes it no entry, however deep.
func TestFoundTrashGoesByOperation(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "Atoll/trash/2025-13-01/1/a", "no month 13")
	for _, id := range []string{"12", "9", "100", "31"} {
		put(t, mount, "Atoll/trash/2026-01-02/"+id+"/a", id)
	}
	put(t, mount, "Atoll/trash/2026-01-02/13/Films/b", "b")
	if err := os.Symlink("b", filepath.Join(mount, "Atoll", "trash", "2026-01-02", "13", "Films", "link")); err != nil {
		t.Fatal(err)
	}
	var left []string
	found, err := openAt(t, mount, nil).FoundTrash(func(place, why string) { left = append(left, place+": "+why) }, watch.Unbounded)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, e := range found {
		ids = append(ids, e.OpID)
	}
	if !slices.Equal(ids, []int64{9, 12, 31, 100}) {
		t.Errorf("found %v", ids)
	}
	slices.Sort(left)
	if want := []string{"2025-13-01: not a date", "2026-01-02/13: holds what is no file or folder"}; !slices.Equal(left, want) {
		t.Errorf("left %q", left)
	}
}

// An entry that holds a place past the limits is told of, and what follows it in its folder is looked at still: a name
// there that cannot be looked at stops the listing, as anywhere else in the trash (invariant 4).
func TestFoundTrashLooksPastAPlaceTooLong(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "Atoll/trash/2026-01-02/9/"+strings.Repeat("a", 40), "a")
	put(t, mount, "Atoll/trash/2026-01-02/9/b", "b")
	unread := &failingOn{call: "stat", name: "b"}
	_, err := openAt(t, mount, unread.fail).FoundTrash(func(string, string) {}, watch.Limits{MaxPath: 30})
	if !errors.Is(err, syscall.EIO) || unread.calls != 1 {
		t.Errorf("%d looks at b: %v", unread.calls, err)
	}
}

// A file named like a date, or like an operation's folder, is no entry, and is told of; what comes after it, a date
// later or an operation of a higher id, is looked at still.
func TestFoundTrashGoesPastAFileNamedLikeAFolder(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "Atoll/trash/2026-01-01", "a file named like a date")
	put(t, mount, "Atoll/trash/2026-01-02/3", "a file named like an operation's folder")
	put(t, mount, "Atoll/trash/2026-01-02/9/a", "a")
	var left []string
	found, err := openAt(t, mount, nil).FoundTrash(func(place, why string) { left = append(left, place+": "+why) }, watch.Unbounded)
	if err != nil || len(found) != 1 || found[0].TrashPath != "2026-01-02/9/a" {
		t.Errorf("found %+v: %v", found, err)
	}
	if want := []string{"2026-01-01: not a folder", "2026-01-02/3: not a folder"}; !slices.Equal(left, want) {
		t.Errorf("left %q", left)
	}
}
