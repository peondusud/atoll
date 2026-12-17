package writer

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/view"
)

// boxFilms makes Box and Shows, 0777, on both disks, and Box/Films, 0777 too, on t1 alone, though the catalog records
// it on both: t2's was removed by another program since its last pass.
func boxFilms(t *testing.T) *bench {
	t.Helper()
	b := newBench(t, "ext4")
	for _, disk := range []string{"t1", "t2"} {
		media := filepath.Join(b.mount[disk], "media")
		for _, dir := range []string{"Box", "Shows", "Box/Films"} {
			if disk == "t2" && dir == "Box/Films" {
				b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, uid, gid) VALUES (CAST(? AS BLOB), ?, 'dir', 511, 5, 'user', ?, ?)`, dir, disk, me, myGroup)
				continue
			}
			if err := os.Mkdir(filepath.Join(media, dir), 0o777); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(media, dir), 0o777); err != nil {
				t.Fatal(err)
			}
			b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, uid, gid) VALUES (CAST(? AS BLOB), ?, 'dir', 511, 5, 'user', ?, ?)`, dir, disk, me, myGroup)
		}
	}
	return b
}

// A folder's rename to another folder checks the right to write the folder on each disk that holds it, and asks
// nothing of a disk the catalog names that no longer holds it: another account renames Box/Films, 0777 on t1 and gone
// from t2, to Shows (mayRename, mayOn; specs.md §21.2).
func TestAFolderRenameAsksNothingOfADiskItIsGoneFrom(t *testing.T) {
	b := boxFilms(t)
	if err := b.w.Rename(t.Context(), "Box/Films", "Shows/Films", false, another); err != nil {
		t.Fatalf("the rename: %v", err)
	}
	if b.lookup("Shows/Films") == nil {
		t.Error("Shows/Films not presented after the rename")
	}
}

// A change of a folder's attributes checks the change on each disk that holds it, and asks nothing of a disk the
// catalog names that no longer holds it: its owner changes the mode of Box/Films, gone from t2 (mayChange; specs.md
// §21.2).
func TestAFoldersChangeAsksNothingOfADiskItIsGoneFrom(t *testing.T) {
	b := boxFilms(t)
	// Its owner, on t1 and in the catalog, is never root, which owns what no disk holds: the account that runs the
	// tests, or, where that is root, another it gives the folder to.
	uid := me
	if uid == 0 {
		uid = 1
		if err := os.Lchown(filepath.Join(b.mount["t1"], "media", "Box", "Films"), int(uid), int(myGroup)); err != nil {
			t.Fatal(err)
		}
		b.exec(`UPDATE entries SET uid = ? WHERE CAST(lpath AS TEXT) = 'Box/Films'`, uid)
	}
	n := b.lookup("Box/Films")
	if n == nil || n.UID != uid {
		t.Fatalf("Box/Films presented as %+v", n)
	}
	owner := Caller{Owner: Owner{UID: uid, GID: myGroup}, Creds: &view.Credentials{Groups: []uint32{myGroup}}}
	if _, err := b.w.Setattr(t.Context(), "Box/Films", n, &ops.UserAttrs{Mode: ptr(uint32(0o750))}, Asked{Caller: owner}); err != nil {
		t.Fatalf("the change: %v", err)
	}
	if got := modeOn(t, b, "t1", "Box/Films"); got.Perm() != 0o750 {
		t.Errorf("t1's Box/Films: %v", got)
	}
}

// A hard link whose new name's folder the view presents, from another disk, where the file's own disk holds a file at
// that folder's name, asks nothing of that file: it is no folder to make a name in, and the link cannot be made there,
// as for a disk that cannot hold the new name (mayLink; specs.md §21.2).
func TestALinkIntoAFolderItsDiskHoldsAsAFileAsksNothingOfIt(t *testing.T) {
	b := newBench(t, "ext4")
	b.chmod("t1", "Films", 0o777)
	b.chmod("t2", "Films", 0o777)
	disk := b.lookup("Films/a.mkv").Disk
	other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
	if err := os.Mkdir(filepath.Join(b.mount[other], "media", "Shows"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(b.mount[other], "media", "Shows"), 0o777); err != nil {
		t.Fatal(err)
	}
	b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, uid, gid) VALUES (CAST('Shows' AS BLOB), ?, 'dir', 511, 5, 'user', ?, ?)`, other, me, myGroup)
	mustWrite(t, filepath.Join(b.mount[disk], "media", "Shows"), "a file")
	if _, err := b.w.Link(t.Context(), "Films/a.mkv", "Shows/b.mkv", another); !errors.Is(err, ErrCrossDisk) || errors.Is(err, syscall.EACCES) {
		t.Errorf("the link: %v, want ErrCrossDisk", err)
	}
	if got := b.on(disk, "Shows"); got != "a file" {
		t.Errorf("%s's Shows: %q", disk, got)
	}
}

// A deletion asks the right to change the folder of the name on the disk that holds them, and nothing of a folder
// that disk no longer holds when it looks, never a refusal for want of a right there: another account deletes
// Films/a.mkv, its folder 0777, which the disk says is gone the moment it is looked at, and there the next moment;
// the deletion then finds what it was not checked against, and nothing goes (mayDelete; specs.md §21.2).
func TestADeletionAsksNothingOfAFolderGoneWhenLookedAt(t *testing.T) {
	b := newBench(t, "ext4")
	b.chmod("t1", "Films", 0o777)
	b.chmod("t2", "Films", 0o777)
	disk := b.lookup("Films/a.mkv").Disk
	gone := false
	b.machine.setFail(b.mount[disk], func(c, n string) error {
		if c == "stat" && n == "Films" && !gone {
			gone = true
			return syscall.ENOENT
		}
		return nil
	})
	err := b.w.Unlink(t.Context(), "Films/a.mkv", another)
	b.machine.setFail(b.mount[disk], nil)
	if !gone {
		t.Fatal("the folder was never looked at")
	}
	if !errors.Is(err, ops.ErrChanged) || errors.Is(err, syscall.EACCES) {
		t.Fatalf("the deletion: %v, want ops.ErrChanged", err)
	}
	if b.lookup("Films/a.mkv") == nil || b.on(disk, "Films/a.mkv") == "absent" {
		t.Error("Films/a.mkv went")
	}
}
