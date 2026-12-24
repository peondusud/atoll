//go:build loopdev

package loopdev

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheMarkerOnEachDriver: the marker disk add and disk mark write, ops.(*Disk).WriteMarker through a handle held to
// the mount, by way of disk.toml.new moved without replacing anything, a link then the removal of the first name on a
// driver that refuses such a rename, is there as its four lines, and nothing is left beside it. The check of what runs
// for long, the daemon's and the view's, reads it once per mount (specs.md §10): a disk whose marker no one saw is
// online without one, and one whose marker was seen missing, no-marker; its own marker written, online, an absence
// being read again; the marker removed while the same mount holds it, kept; mounted again, missing, no-marker. Another
// pool's marker is readonly, other-marker, and so is a symbolic link at its name, never followed.
func TestTheMarkerOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range []struct {
		name    string
		fs      fsKind
		driver  func(t *testing.T) string
		options func(t *testing.T) []string
	}{
		{"ext4", fsExt4, func(*testing.T) string { return "" }, func(*testing.T) []string { return nil }},
		{"ntfs3", fsNTFS, ntfs3Type, ntfs3Options},
		{"ntfs", fsNTFS, ntfsType, func(*testing.T) []string { return ntfsOptions }},
		{"ntfs-3g", fsNTFS, func(*testing.T) string { return "ntfs-3g" }, func(*testing.T) []string { return nil }},
		{"lowntfs-3g", fsNTFS, func(*testing.T) string { return "lowntfs-3g" }, func(*testing.T) []string { return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			driver := tc.driver(t)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, driver, at, tc.options(t)...)
			mustDo(t, os.MkdirAll(filepath.Join(at, "media"), 0o755))
			d := diskOf(v, at)
			file, _ := newCatalog(t, d.toml())
			look := func() verdict { return checkIn(t, file, d.ID) }
			want(t, look(), stateOnline, "")

			if code, stdout, stderr := runAtoll(t.Context(), t, file, nil, "disk", "mark", d.ID, "--yes"); code != exitDone {
				t.Fatalf("disk mark: exit %d: %s%s", code, stdout, stderr)
			}
			marker := filepath.Join(at, "Atoll", markerName)
			data, err := os.ReadFile(marker)
			mustDo(t, err)
			text := string(data)
			for _, part := range []string{"p", d.ID, d.UUID} {
				if !strings.Contains(text, part) {
					t.Errorf("the marker does not say %s: %s", part, text)
				}
			}
			if names, err := os.ReadDir(filepath.Join(at, "Atoll")); err != nil || len(names) != 1 {
				t.Errorf("beside the marker: %v, %v", names, err)
			}
			want(t, look(), stateOnline, "")

			mustDo(t, os.Remove(marker))
			want(t, look(), stateMissing, reasonNoMarker)
			unmountFor(t, driver, at)
			want(t, look(), stateMissing, reasonNotMounted)
			mustDo(t, remount(t, v, driver, at, tc.options(t)))
			letGo(t, at)
			want(t, look(), stateMissing, reasonNoMarker)

			other := strings.Replace(text, "\"p\"", "\"q\"", 1)
			if other == text {
				t.Fatalf("no pool id to change in %s", text)
			}
			mustDo(t, os.WriteFile(marker, []byte(other), 0o644))
			want(t, look(), stateReadonly, reasonOtherMarker)
			mustDo(t, os.Remove(marker))
			if err := os.Symlink("/etc/hostname", marker); err != nil {
				t.Logf("no symbolic link on %s: %v", tc.name, err)
				return
			}
			want(t, look(), stateReadonly, reasonOtherMarker)
		})
	}
}
