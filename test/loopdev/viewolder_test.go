//go:build loopdev

package loopdev

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestTheViewWritesNothingWithACatalogOlderThanADisk: Atoll's own view, served over FUSE at a point where it writes,
// on a pool one disk of which names, in its trash, an operation past every id the catalog gave, as after a backup of
// the catalog put back (specs.md §9, §21.2; the maintainer, 2026-12-10). The view reads that name before it opens the
// disk to write to it, and writes to no disk, that one, k, or the other, v, which holds each original: a new file, a
// new folder, a deletion and a rename each answer EROFS, nothing is journaled, no operation is given an id, and each
// disk holds what it held; it reads on. Started again once the disk names nothing past the catalog, it writes.
func TestTheViewWritesNothingWithACatalogOlderThanADisk(t *testing.T) {
	needRoot(t)
	v := newVolume(t, "ext4")
	at := mountPoint(t)
	mountVolume(t, v, "ext4", at)
	b := viewedPool(t, v, at, "", "Films/a.mkv", "the film at a")
	named := filepath.Join(b.keep, "Atoll", "trash", "2026-12-10", "999999")
	mustDo(t, os.MkdirAll(named, 0o755))
	given := b.text("SELECT count(*) FROM ops")

	point, s := viewPoint(t, b)
	for what, err := range map[string]error{
		"a new file":   os.WriteFile(filepath.Join(point, "Films", "new.mkv"), []byte("new"), 0o644),
		"a new folder": os.Mkdir(filepath.Join(point, "Series"), 0o755),
		"a deletion":   os.Remove(filepath.Join(point, "Films", "a.mkv")),
		"a rename":     os.Rename(filepath.Join(point, "Films", "a.mkv"), filepath.Join(point, "Films", "b.mkv")),
	} {
		if !errors.Is(err, syscall.EROFS) {
			t.Errorf("%s through the view: %v, want EROFS", what, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(point, "Films", "a.mkv")); err != nil || string(data) != "the film at a" {
		t.Errorf("the view reads %q, %v", data, err)
	}
	s.stop()
	mustDo(t, s.wait())
	if got := b.text("SELECT count(*) FROM view_ops"); got != "0" {
		t.Errorf("%s operations of the view journaled", got)
	}
	if got := b.text("SELECT count(*) FROM ops"); got != given {
		t.Errorf("%s operations given an id, %s before the view", got, given)
	}
	for _, top := range []string{b.keep, at} {
		wantContent(t, top, "Films/a.mkv", "the film at a")
		for _, made := range []string{"Films/new.mkv", "Films/b.mkv", "Series"} {
			if _, err := os.Lstat(filepath.Join(top, "media", filepath.FromSlash(made))); err == nil {
				t.Errorf("%s holds %s", top, made)
			}
		}
	}

	// The name gone, the view started again reads the disk's names again, and writes.
	mustDo(t, os.RemoveAll(filepath.Join(b.keep, "Atoll", "trash", "2026-12-10")))
	point, s = viewPoint(t, b)
	mustDo(t, os.WriteFile(filepath.Join(point, "Films", "new.mkv"), []byte("new"), 0o644))
	if data, err := os.ReadFile(filepath.Join(point, "Films", "new.mkv")); err != nil || string(data) != "new" {
		t.Errorf("the view reads %q at the new file, %v", data, err)
	}
	s.stop()
	mustDo(t, s.wait())
	if got := b.text("SELECT count(*) FROM view_ops WHERE kind = 'create'"); got != "1" {
		t.Errorf("%s files made through the view journaled, want 1", got)
	}
}
