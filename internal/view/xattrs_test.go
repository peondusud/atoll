package view

import (
	"errors"
	"maps"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The attributes a file presents are those of the user. namespace of the copy it presents, read on its disk; with
// view.xattrs_from_catalog, those a look read of that copy, while the catalog vouches for that read: the copy's inode
// and change time those it was read at, the read begun far enough past that change, on a disk whose clock's precision
// is known. Anything else is read on the disk. The root, and a node of no disk, present none (specs.md §21.2).
func TestTheAttributesComeFromTheCatalogWhileItVouchesForTheirRead(t *testing.T) {
	tree, _, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
	at := filepath.Join(top, "t1", "Films", "a.mkv")
	if err := unix.Setxattr(at, "user.a", []byte("disk"), 0); err != nil {
		if errors.Is(err, unix.ENOTSUP) {
			t.Skip("this file system holds no user. attribute")
		}
		t.Fatal(err)
	}
	ctx := t.Context()
	n, err := tree.Lookup(ctx, "Films/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("presents %+v, %v", n, err)
	}
	read := func() map[string][]byte {
		t.Helper()
		got, err := tree.Xattrs(ctx, "Films/a.mkv", n)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	fromDisk := map[string][]byte{"user.a": []byte("disk")}
	if got := read(); !maps.EqualFunc(got, fromDisk, equalBytes) {
		t.Errorf("read on the disk: %q", got)
	}
	for _, p := range []struct {
		path string
		n    *Node
	}{{"", n}, {"Films/a.mkv", &Node{Kind: NodeFile}}} {
		if got, err := tree.Xattrs(ctx, p.path, p.n); err != nil || len(got) != 0 {
			t.Errorf("%q on %q: %q, %v", p.path, p.n.Disk, got, err)
		}
	}
	// A look's read of the copy, as the catalog records it, begun ten seconds past its change.
	ctime := time.Now().UnixNano()
	for _, q := range []string{
		`UPDATE disks SET time_precision_ns = 1`,
		`UPDATE copies SET file_key = '7', ctime_ns = ` + itoa(ctime) + ` WHERE disk_id = 't1'`,
		`INSERT INTO xattr_reads(disk_id, lpath, file_key, ctime_ns, read_ns) VALUES ('t1', CAST('Films/a.mkv' AS BLOB), '7', ` +
			itoa(ctime) + `, ` + itoa(ctime+10*time.Second.Nanoseconds()) + `)`,
		`INSERT INTO xattr_values(disk_id, lpath, name, value) VALUES ('t1', CAST('Films/a.mkv' AS BLOB), CAST('user.a' AS BLOB), CAST('catalog' AS BLOB)),
			('t1', CAST('Films/a.mkv' AS BLOB), CAST('user.' AS BLOB), CAST('none' AS BLOB))`,
	} {
		if _, err := tree.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(); !maps.EqualFunc(got, fromDisk, equalBytes) {
		t.Errorf("view.xattrs_from_catalog off, read on the disk: %q", got)
	}
	tree.WithXattrsFromCatalog(true)
	if got, want := read(), map[string][]byte{"user.a": []byte("catalog")}; !maps.EqualFunc(got, want, equalBytes) {
		t.Errorf("the catalog vouching for its read: %q", got)
	}
	// A node neither a file nor a folder is read on its disk, the catalog's read left aside.
	if got, err := tree.Xattrs(ctx, "Films/a.mkv", &Node{Kind: NodeSymlink, Disk: "t1"}); err != nil || !maps.EqualFunc(got, fromDisk, equalBytes) {
		t.Errorf("a link's: %q, %v", got, err)
	}
	// A read begun at the change itself is no read vouched for: a change in the same tick may have followed it.
	if _, err := tree.db.ExecContext(ctx, `UPDATE xattr_reads SET read_ns = ctime_ns`); err != nil {
		t.Fatal(err)
	}
	if got := read(); !maps.EqualFunc(got, fromDisk, equalBytes) {
		t.Errorf("a read begun at the change, read on the disk: %q", got)
	}
}

func equalBytes(a, b []byte) bool { return string(a) == string(b) }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
