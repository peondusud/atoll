package writer

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A folder's extended attribute is set on every disk that holds it, its first disk's answer the caller's; another
// disk that refuses it keeps the folder as it was, which the log says, as no pass takes a folder's attributes to a disk
// that missed them; one that takes it says nothing (changeXattr; specs.md §21.2).
func TestAFolderXattrSaysOnlyOfADiskThatRefusedIt(t *testing.T) {
	const said = "a folder keeps an extended attribute on a disk"
	for _, tc := range []struct {
		name    string
		refuses bool
	}{
		{"every disk takes it", false},
		{"the other disk refuses it", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			_ = b.xattrsOn("t1", "Films")
			var logged lockedBuffer
			b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
			holders, err := b.w.folderHolders(t.Context(), "Films")
			if err != nil || len(holders) != 2 {
				t.Fatalf("the holders: %v, %v", holders, err)
			}
			other := holders[1]
			if tc.refuses {
				b.machine.setFail(b.mount[other], func(c, _ string) error {
					if c == "setxattr" {
						return syscall.EIO
					}
					return nil
				})
			}
			if err := b.w.SetXattr(t.Context(), "Films", b.lookup("Films"), "user.a", []byte("1"), 0, root); err != nil {
				t.Fatalf("the first disk's answer: %v", err)
			}
			b.machine.setFail(b.mount[other], nil)
			if got := b.xattrsOn(holders[0], "Films"); got["user.a"] != "1" {
				t.Errorf("%s: %v", holders[0], got)
			}
			if got := b.xattrsOn(other, "Films")["user.a"]; (got == "1") == tc.refuses {
				t.Errorf("%s holds %q", other, got)
			}
			if text := logged.String(); strings.Contains(text, said) != tc.refuses || (tc.refuses && !strings.Contains(text, "disk="+other)) {
				t.Errorf("the log:\n%s", text)
			}
		})
	}
}

// A symbolic link removed through the view is gone from its disk, and its operation done (Unlink; specs.md §21.2).
func TestASymbolicLinkRemovedThroughTheViewIsGone(t *testing.T) {
	b := newBench(t, "ext4")
	n, err := b.w.Symlink(t.Context(), "Films/link", "a.mkv", root)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.w.Unlink(t.Context(), "Films/link", root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(b.mount[n.Disk], "media", "Films", "link")); !os.IsNotExist(err) {
		t.Errorf("the link on %s: %v", n.Disk, err)
	}
	open, err := catalog.OpenViewOps(t.Context(), b.w.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range open {
		if v.Path == "Films/link" && v.State != catalog.OpDone {
			t.Errorf("left %s: %+v", v.State, v)
		}
	}
	if b.planned() != 0 {
		t.Errorf("%d operations left planned", b.planned())
	}
}
