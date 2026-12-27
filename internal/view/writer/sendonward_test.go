package writer

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

func lateBench(t *testing.T, name string, ntfs bool) *bench {
	t.Helper()
	b := newBenchEdited(t, "ext4", "", 500, 400, func(_ *bench, text string) string {
		if !ntfs {
			return text
		}
		text = strings.Replace(text, "3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c30", "0123456789ABCDE0", 1)
		return strings.Replace(text, `fs = "ext4"`, `fs = "ntfs"`, 1)
	})
	if filepath.Dir(name) == "Shows" {
		if err := os.MkdirAll(filepath.Join(b.mount["t2"], "media", "Shows"), 0o755); err != nil {
			t.Fatal(err)
		}
		b.exec("INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Shows' AS BLOB), 't2', 'dir', 493, 5, 'user')")
	}
	b.create("Films/new.mkv", "new")
	if got := b.lookup("Films/a.mkv").Disk; got != "t2" {
		t.Fatalf("a.mkv is presented from %s, want t2", got)
	}
	if err := b.w.Rename(t.Context(), "Films/a.mkv", name, false, root); err != nil {
		t.Fatal(err)
	}
	b.exec("UPDATE copies SET file_key = ?, btime_ns = NULL WHERE disk_id = 't1' AND file_id = 1", b.keyOn("t1", "Films/a.mkv"))
	b.create("Films/a.mkv", "made again")
	if got := b.lookup("Films/a.mkv").Disk; got != "t2" {
		t.Fatalf("the new a.mkv is presented from %s, want t2", got)
	}
	if got := b.lookup("Films/new.mkv").Disk; got != "t1" || b.on("t1", "Films/a.mkv") != "from t1" {
		t.Fatalf("new.mkv is presented from %s, and t1 holds %q at a.mkv", got, b.on("t1", "Films/a.mkv"))
	}
	return b
}

func (b *bench) keyOn(disk, path string) string {
	b.t.Helper()
	st, err := os.Stat(filepath.Join(b.mount[disk], "media", filepath.FromSlash(path)))
	if err != nil {
		b.t.Fatal(err)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		b.t.Fatal("no inode")
	}
	return strconv.FormatUint(sys.Ino, 10)
}

func TestALateCopyGoesToItsFilmsNameWhereAFileTakesItsOwn(t *testing.T) {
	for _, tc := range []struct {
		name, to  string
		before    func(b *bench)
		late      string
		trash1    []string
		renames   []string
		fromTrash string
	}{
		{name: "in its folder", to: "Films/z.mkv", late: "from t1", renames: []string{"t1:planned"}, fromTrash: "made again"},
		{name: "in a folder its disk lacks", to: "Shows/z.mkv", late: "from t1", renames: []string{"t1:planned"}, fromTrash: "made again"},
		{name: "a file there already", to: "Films/z.mkv", late: "theirs", trash1: []string{"from t1"}, renames: []string{"t1:undone"},
			before: func(b *bench) { mustWrite(b.t, filepath.Join(b.mount["t1"], "media", "Films", "z.mkv"), "theirs") }},
		{name: "the disk refuses", to: "Films/z.mkv", late: "absent", trash1: []string{"from t1"}, renames: []string{"t1:undone"},
			before: func(b *bench) {
				b.machine.setFail(b.mount["t1"], func(call, name string) error {
					if call == "rename" && name == "z.mkv" {
						return syscall.EACCES
					}
					return nil
				})
			}},
		{name: "a copy the catalog does not know", to: "Films/z.mkv", late: "absent", trash1: []string{"from t1"},
			before: func(b *bench) { b.exec("DELETE FROM copies WHERE disk_id = 't1' AND file_id = 1") }},
		{name: "a film its user moved there", to: "Films/z.mkv", late: "absent", trash1: []string{"from t1"}, fromTrash: "",
			before: func(b *bench) {
				b.exec("UPDATE copies SET old_lpath = CAST('Films/theirs.mkv' AS BLOB) WHERE disk_id = 't1' AND file_id = 1")
			}},
		{name: "a film deleted since", to: "Films/z.mkv", late: "absent", trash1: []string{"from t1"}, fromTrash: "from t2",
			before: func(b *bench) {
				if err := b.w.Unlink(b.t.Context(), "Films/z.mkv", root); err != nil {
					b.t.Fatal(err)
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := lateBench(t, tc.to, false)
			if tc.before != nil {
				tc.before(b)
			}
			if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err != nil {
				t.Fatal(err)
			}
			b.machine.setFail(b.mount["t1"], nil)
			if got := b.on("t1", "Films/a.mkv"); got != "new" {
				t.Errorf("t1 holds %q at the name", got)
			}
			if got := b.on("t1", tc.to); got != tc.late {
				t.Errorf("t1 holds %q at %s, want %q", got, tc.to, tc.late)
			}
			if got := texts(b.trashed("t1")); !slices.Equal(got, orNone(tc.trash1)) {
				t.Errorf("the trash of t1: %q, want %q", got, tc.trash1)
			}
			want := []string{}
			if tc.fromTrash != "" {
				want = append(want, tc.fromTrash)
			}
			if got := texts(b.trashed("t2")); !slices.Equal(got, want) {
				t.Errorf("the trash of t2: %q, want %q", got, want)
			}
			if got, named := b.renameOps(); !slices.Equal(got, tc.renames) || named != 0 {
				t.Errorf("the renames: %v, %d of them the view's; want %v", got, named, tc.renames)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND file_id = 1 AND old_lpath <> CAST('Films/theirs.mkv' AS BLOB)"); got != 0 {
				t.Error("the view wrote where the copy is")
			}
			if n := b.lookup("Films/a.mkv"); n == nil || n.Disk != "t1" {
				t.Errorf("the name is presented as %+v", n)
			}
		})
	}
}

func orNone(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func TestALateCopyOnADiskLostLeavesTheNameAsItWas(t *testing.T) {
	b := lateBench(t, "Films/z.mkv", false)
	b.machine.setFail(b.mount["t1"], func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	})
	err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root)
	b.machine.setFail(b.mount["t1"], nil)
	if !errors.Is(err, ops.ErrDiskLost) {
		t.Errorf("the rename: %v, want the disk lost", err)
	}
	if got, _ := b.renameOps(); !slices.Equal(got, []string{"t1:planned"}) {
		t.Errorf("the renames: %v", got)
	}
	if got := b.count("SELECT count(*) FROM view_ops WHERE kind = 'replace'"); got != 0 {
		t.Errorf("%d replacements journaled", got)
	}
	if b.on("t1", "Films/a.mkv") != "from t1" || b.on("t1", "Films/new.mkv") != "new" || b.on("t2", "Films/a.mkv") != "made again" {
		t.Errorf("t1 holds a.mkv %q and new.mkv %q, t2 a.mkv %q", b.on("t1", "Films/a.mkv"), b.on("t1", "Films/new.mkv"), b.on("t2", "Films/a.mkv"))
	}
}

func TestALateCopyGoesThroughTmpWhereItsDriverNeedsIt(t *testing.T) {
	b := lateBench(t, "Films/z.mkv", true)
	b.asNTFS3G("t1", nil)
	if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	if b.on("t1", "Films/z.mkv") != "from t1" || b.on("t1", "Films/a.mkv") != "new" {
		t.Errorf("t1 holds z.mkv %q and a.mkv %q", b.on("t1", "Films/z.mkv"), b.on("t1", "Films/a.mkv"))
	}
	if got, named := b.renameOps(); !slices.Equal(got, []string{"t1:planned", "t1:done"}) || named != 1 {
		t.Errorf("the renames: %v, %d of them the view's", got, named)
	}
	if left := b.inTmp("t1"); len(left) != 0 {
		t.Errorf("left in tmp/: %v", left)
	}
}
