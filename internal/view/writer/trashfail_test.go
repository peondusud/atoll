package writer

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// A deletion through the view moves the copy to its disk's trash and gives its folder the time of the change, saying
// nothing in the log; a move to the trash the disk refuses, the disk there, is undone at once, the copy left where it
// was, and the program gets the disk's answer alone (Unlink, toTrash, afterFailedTrash; specs.md §17.1, §21.2).
func TestADeletionThroughTheViewToTheTrash(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refused bool
	}{
		{"moved", false},
		{"refused by the disk", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			var logged lockedBuffer
			b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
			n := b.lookup("Films/a.mkv")
			if n == nil {
				t.Fatal("not presented")
			}
			if tc.refused {
				b.machine.setFail(b.mount[n.Disk], func(c, name string) error {
					if c == "rename" && name == "a.mkv" {
						return syscall.EACCES
					}
					return nil
				})
			}
			err := b.w.Unlink(t.Context(), "Films/a.mkv", root)
			b.machine.setFail(b.mount[n.Disk], nil)
			if tc.refused {
				if !errors.Is(err, syscall.EACCES) || strings.Contains(err.Error(), "\n") {
					t.Errorf("the deletion: %q, want the disk's answer alone", err)
				}
				if got := b.viewStates("unlink"); !slices.Equal(got, []string{"undone"}) {
					t.Errorf("the operation: %v", got)
				}
				if b.on(n.Disk, "Films/a.mkv") == "absent" {
					t.Errorf("%s no longer holds the copy", n.Disk)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if got := b.viewStates("unlink"); !slices.Equal(got, []string{"done"}) {
					t.Errorf("the operation: %v", got)
				}
				if b.on(n.Disk, "Films/a.mkv") != "absent" {
					t.Errorf("%s still holds the copy", n.Disk)
				}
			}
			if text := logged.String(); strings.Contains(text, "level=WARN") {
				t.Errorf("the log:\n%s", text)
			}
		})
	}
}
