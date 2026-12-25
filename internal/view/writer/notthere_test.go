package writer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAFileListedThatIsNotAtItsNameYetIsBusy(t *testing.T) {
	const a, x, z, l = "Films/a.mkv", "Films/x.mkv", "Films/z.mkv", "Films/l"
	aside := func(b *bench, disk, path string) {
		on := filepath.Join(b.mount[disk], "media")
		if err := os.Rename(filepath.Join(on, path), filepath.Join(on, x)); err != nil {
			b.t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name  string
		aside []string
		path  string
		do    func(b *bench) error
		want  error
	}{
		{"deleted", []string{"t2"}, a, func(b *bench) error { return b.w.Unlink(b.t.Context(), a, root) }, ErrNotThere},
		{"renamed", []string{"t2"}, a, func(b *bench) error { return b.w.Rename(b.t.Context(), a, z, false, root) }, ErrNotThere},
		{"renamed, nothing replaced", []string{"t2"}, a, func(b *bench) error { return b.w.Rename(b.t.Context(), a, z, true, root) }, ErrNotThere},
		{"a link deleted", []string{"t2"}, l, func(b *bench) error { return b.w.Unlink(b.t.Context(), l, root) }, ErrNotThere},
		{"a link renamed", []string{"t2"}, l, func(b *bench) error { return b.w.Rename(b.t.Context(), l, z, false, root) }, ErrNotThere},
		{"the copy not presented aside", []string{"t1"}, a, func(b *bench) error { return b.w.Unlink(b.t.Context(), a, root) }, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.linkOn("t2", l, "a.mkv")
			for _, disk := range c.aside {
				aside(b, disk, c.path)
			}
			if err := c.do(b); !errors.Is(err, c.want) || c.want == nil && err != nil {
				t.Fatalf("%v, want %v", err, c.want)
			}
			if c.want == nil {
				return
			}
			if n := b.journaled(); n != 0 {
				t.Errorf("%d operations of the view are open, want none", n)
			}
			n, err := b.tree.Lookup(t.Context(), c.path)
			if err != nil || n == nil {
				t.Errorf("%s is presented no more: %v", c.path, err)
			}
		})
	}
}
