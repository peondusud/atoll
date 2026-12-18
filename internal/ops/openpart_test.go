package ops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/names"
)

// A part is opened to be resumed only when it cannot be a file another account put at its name (specs.md §14;
// scrutineer's finding 10, 2026-12-09): its folder, tmp/, is one that no account but those trusted can write in, and
// the file is the inode its operation recorded, a regular file of one name, of an account trusted and that no group
// or other may write to, as Atoll makes it (the review of 2026-12-09 of scrutineer's fixes). Anything else is ErrNotItsPart, a symbolic link or a FIFO never followed or written to; a part gone is
// ErrGone, for the copy to make it again.
func TestOnlyThePartItselfIsOpenedToResume(t *testing.T) {
	none := []uint32{1<<32 - 2} // an account that is none of the test's
	// What the error tells of a part another account may write to: its mode.
	says := map[string]string{"a part the others can write to": "mode 0606", "a part its group can write to": "mode 0620"}
	for _, tc := range []struct {
		what string
		// change changes tmp/ and the part, 0600 in a tmp/ of 0700, and gives the key the operation recorded and the
		// accounts trusted.
		change func(t *testing.T, tmp, key string) (string, []uint32)
		want   error
	}{
		{"the part itself", func(_ *testing.T, _, key string) (string, []uint32) { return key, TrustedOwners("") }, nil},
		{"a folder the others can write in", func(t *testing.T, tmp, key string) (string, []uint32) {
			chmod(t, tmp, 0o703)
			return key, TrustedOwners("")
		}, ErrNotItsPart},
		{"a folder its group can write in", func(t *testing.T, tmp, key string) (string, []uint32) {
			chmod(t, tmp, 0o770)
			return key, TrustedOwners("")
		}, ErrNotItsPart},
		{"a folder of an account not trusted", func(_ *testing.T, _, key string) (string, []uint32) { return key, none }, ErrNotItsPart},
		{"no inode recorded", func(_ *testing.T, _, _ string) (string, []uint32) { return "", TrustedOwners("") }, ErrNotItsPart},
		{"a part the others can write to", func(t *testing.T, tmp, key string) (string, []uint32) {
			chmod(t, filepath.Join(tmp, "5.part"), 0o606)
			return key, TrustedOwners("")
		}, ErrNotItsPart},
		{"a part its group can write to", func(t *testing.T, tmp, key string) (string, []uint32) {
			chmod(t, filepath.Join(tmp, "5.part"), 0o620)
			return key, TrustedOwners("")
		}, ErrNotItsPart},
		{"a part every account can read", func(t *testing.T, tmp, key string) (string, []uint32) {
			chmod(t, filepath.Join(tmp, "5.part"), 0o644)
			return key, TrustedOwners("")
		}, nil},
		{"a part of an account not trusted", func(t *testing.T, tmp, key string) (string, []uint32) {
			if os.Geteuid() != 0 {
				// tmp/ trusted and the part not: two owners, which giving a file to another account takes root for.
				t.Skip("giving a file to another account takes root")
			}
			trusted := TrustedOwners("")
			mustDo(t, os.Lchown(filepath.Join(tmp, "5.part"), 4242, 4242))
			return key, trusted
		}, ErrNotItsPart},
		{"another file at its name", func(t *testing.T, tmp, key string) (string, []uint32) {
			mustDo(t, os.Rename(filepath.Join(tmp, "5.part"), filepath.Join(tmp, "kept")))
			mustDo(t, os.WriteFile(filepath.Join(tmp, "5.part"), []byte("someone else's"), 0o600))
			return key, TrustedOwners("")
		}, ErrNotItsPart},
		{"a part of two names", func(t *testing.T, tmp, key string) (string, []uint32) {
			mustDo(t, os.Link(filepath.Join(tmp, "5.part"), filepath.Join(tmp, "held")))
			return key, TrustedOwners("")
		}, ErrNotItsPart},
		{"a symbolic link at its name", func(t *testing.T, tmp, key string) (string, []uint32) {
			mustDo(t, os.Rename(filepath.Join(tmp, "5.part"), filepath.Join(tmp, "kept")))
			mustDo(t, os.Symlink("kept", filepath.Join(tmp, "5.part")))
			return key, TrustedOwners("")
		}, ErrNotItsPart},
		{"a FIFO at its name", func(t *testing.T, tmp, key string) (string, []uint32) {
			mustDo(t, os.Remove(filepath.Join(tmp, "5.part")))
			mustDo(t, syscall.Mkfifo(filepath.Join(tmp, "5.part"), 0o600))
			return key, TrustedOwners("")
		}, ErrNotItsPart},
		{"the part gone", func(t *testing.T, tmp, key string) (string, []uint32) {
			mustDo(t, os.Remove(filepath.Join(tmp, "5.part")))
			return key, TrustedOwners("")
		}, ErrGone},
	} {
		t.Run(tc.what, func(t *testing.T) {
			mount := newMount(t)
			tmp := filepath.Join(mount, "Atoll", "tmp")
			put(t, mount, "Atoll/tmp/5.part", "half")
			chmod(t, filepath.Join(tmp, "5.part"), 0o600)
			chmod(t, tmp, 0o700)
			key, trusted := tc.change(t, tmp, keyAt(t, mount, "Atoll/tmp/5.part"))
			d := openAs(t, mount, names.Ext4)
			part, err := d.OpenPart(&Op{ID: 5, Disk: "t1", Kind: catalog.OpCreate, Path: "a", Path2: "5.part"}, key, trusted)
			if part != nil {
				defer func() { _ = part.Close() }()
			}
			switch {
			case tc.want == nil && (err != nil || keyOf(&part.Stat) != key):
				t.Fatalf("the part not opened: %v", err)
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("%v, want %v", err, tc.want)
			case tc.want != nil && part != nil:
				t.Fatal("a part given with an error")
			case says[tc.what] != "" && !strings.Contains(err.Error(), says[tc.what]):
				t.Errorf("%v, want it to say %s", err, says[tc.what])
			}
		})
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	mustDo(t, os.Chmod(path, mode))
}

func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
