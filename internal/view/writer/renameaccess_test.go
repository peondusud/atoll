package writer

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A file's rename asks what Linux asks, the right to change the folders it leaves and goes to, never the right to
// write the file, within its folder or to another: another account renames a file it may not write, 0600 on its disks,
// in and to folders anyone may change (mayRename; specs.md §21.2).
func TestAFileRenameNeedsNoRightToWriteIt(t *testing.T) {
	for _, to := range []string{"Films/b.mkv", "Shows/b.mkv"} {
		b := newBench(t, "ext4")
		b.presentAs(0o644, 0o777, me, myGroup)
		for _, disk := range []string{"t1", "t2"} {
			b.chmod(disk, "Films", 0o777)
			b.chmod(disk, "Films/a.mkv", 0o600)
			shows := filepath.Join(b.mount[disk], "media", "Shows")
			if err := os.Mkdir(shows, 0o777); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(shows, 0o777); err != nil {
				t.Fatal(err)
			}
			b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, uid, gid) VALUES (CAST('Shows' AS BLOB), ?, 'dir', 511, 5, 'user', ?, ?)`, disk, me, myGroup)
		}
		if err := b.w.Rename(t.Context(), "Films/a.mkv", to, false, another); err != nil {
			t.Fatalf("the rename to %s: %v", to, err)
		}
		if b.lookup(to) == nil {
			t.Errorf("%s not presented after the rename", to)
		}
	}
}

// A folder's rename to another folder asks the right to write the folder itself, whose entry ".." changes, as Linux
// does; within its folder it does not: another account renames Box/Films, 0755 and not its own on its disks though the
// catalog presents it 0777, within Box, but not to Shows, though both folders are 0777 (mayRename; specs.md §21.2).
func TestAFolderRenameToAnotherFolderNeedsTheRightToWriteIt(t *testing.T) {
	for _, tc := range []struct {
		to   string
		want error
	}{
		{"Box/Movies", nil},
		{"Shows/Films", syscall.EACCES},
	} {
		b := newBench(t, "ext4")
		for _, disk := range []string{"t1", "t2"} {
			media := filepath.Join(b.mount[disk], "media")
			for _, dir := range []string{"Box", "Shows"} {
				if err := os.Mkdir(filepath.Join(media, dir), 0o777); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(media, dir), 0o777); err != nil {
					t.Fatal(err)
				}
				b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, uid, gid) VALUES (CAST(? AS BLOB), ?, 'dir', 511, 5, 'user', ?, ?)`, dir, disk, me, myGroup)
			}
			if err := os.Mkdir(filepath.Join(media, "Box", "Films"), 0o755); err != nil {
				t.Fatal(err)
			}
			b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, uid, gid) VALUES (CAST('Box/Films' AS BLOB), ?, 'dir', 511, 5, 'user', ?, ?)`, disk, me, myGroup)
		}
		err := b.w.Rename(t.Context(), "Box/Films", tc.to, false, another)
		if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
			t.Fatalf("the rename to %s: %v, want %v", tc.to, err, tc.want)
		}
		if moved := b.lookup(tc.to) != nil; moved != (tc.want == nil) {
			t.Errorf("the rename to %s: presented there %v", tc.to, moved)
		}
	}
}
