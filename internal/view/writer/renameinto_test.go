package writer

import (
	"errors"
	"testing"
)

// A rename through the view goes into a folder the view presents, or to the root: into a folder it does not present it
// answers ENOENT, and into a file ENOTDIR, nothing moved (specs.md §21.2).
func TestARenameGoesIntoAFolderThePathPresents(t *testing.T) {
	for _, tc := range []struct {
		name, to string
		want     error
	}{
		{"into a folder missing", "Nope/a.mkv", ErrNotFound},
		{"into a file", "Films/a.mkv/b.mkv", ErrNotFolder},
		{"to the root", "a.mkv", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			err := b.w.Rename(t.Context(), "Films/a.mkv", tc.to, false, root)
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("the rename to %s: %v, want %v", tc.to, err, tc.want)
			}
			moved := b.lookup("Films/a.mkv") == nil
			if moved != (tc.want == nil) {
				t.Errorf("the rename to %s: Films/a.mkv still presented %v", tc.to, !moved)
			}
		})
	}
}
