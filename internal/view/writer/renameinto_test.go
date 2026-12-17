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

// A new file through the view is made in a folder the view presents, or at the root: in a folder it does not present
// it answers ENOENT, and in a file ENOTDIR, nothing made (free; specs.md §21.2).
func TestANewFileIsMadeInAFolderThePathPresents(t *testing.T) {
	for _, tc := range []struct {
		name, at string
		want     error
	}{
		{"in a folder missing", "Nope/b.mkv", ErrNotFound},
		{"in a file", "Films/a.mkv/b.mkv", ErrNotFolder},
		{"at the root", "b.mkv", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			f, _, err := b.w.Create(t.Context(), tc.at, 0o644, root)
			if f != nil {
				_ = f.Close()
			}
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("a new file at %s: %v, want %v", tc.at, err, tc.want)
			}
			if made := b.lookup(tc.at) != nil; made != (tc.want == nil) {
				t.Errorf("a new file at %s: presented %v", tc.at, made)
			}
		})
	}
}

// A hard link, a folder or a symbolic link made through the view goes in a folder the view presents: in one it does not
// present it answers ENOENT, and in a file ENOTDIR, nothing made (free; specs.md §21.2).
func TestANameIsMadeInAFolderThePathPresents(t *testing.T) {
	makes := map[string]func(b *bench, at string) error{
		"a hard link": func(b *bench, at string) error {
			_, err := b.w.Link(b.t.Context(), "Films/a.mkv", at, root)
			return err
		},
		"a folder": func(b *bench, at string) error {
			_, err := b.w.Mkdir(b.t.Context(), at, 0o755, root)
			return err
		},
		"a symbolic link": func(b *bench, at string) error {
			_, err := b.w.Symlink(b.t.Context(), at, "a.mkv", root)
			return err
		},
	}
	for _, what := range []string{"a folder", "a hard link", "a symbolic link"} {
		for _, tc := range []struct {
			name, at string
			want     error
		}{
			{"in a folder missing", "Nope/b", ErrNotFound},
			{"in a file", "Films/a.mkv/b", ErrNotFolder},
		} {
			t.Run(what+", "+tc.name, func(t *testing.T) {
				b := newBench(t, "ext4")
				if err := makes[what](b, tc.at); !errors.Is(err, tc.want) {
					t.Fatalf("%s at %s: %v, want %v", what, tc.at, err, tc.want)
				}
				if b.lookup(tc.at) != nil {
					t.Errorf("%s at %s: presented", what, tc.at)
				}
			})
		}
	}
}
