//go:build loopdev

package loopdev

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
)

// TestAWriteThroughTheViewIntoAFilesLastCopyCorrupt: three files of one copy each, the second chunk of each rotted on
// the device below the filesystem, their sizes and times as they were. The scrub finds them corrupt with nothing to
// mend them from, and leaves them in the root, where Atoll's own view presents them, as mergerfs does (specs.md §16,
// §21.2; invariant 14's exception; the maintainer's decision 6 of 2026-12-09). A program writes through the view into
// two, as the view lets it, and the writes go into those copies: one has its chunk written back as the film holds it,
// the other is saved over with another cut; and it saves the third whole, a file of its own renamed over it, whose copy
// replaced the view sends to the trash. A pass decides nothing of a corrupt file (§15.4), and the view's operations
// wait. The next scrub takes the three again, as the view wrote into them or replaced them (§16, flaw 108 of
// conformance/models/README.md and its second form), and settles them (§16.1): the first, read whole, holds its film,
// and stays, verified, its file no longer corrupt, and so does the third; the second is another version, its file a
// conflict, every version kept and nothing written to the disk. Each row takes what the look found, so that the next
// pass takes in what the view journaled, the view presents what each copy holds, and renames the folder above the other
// cut. On each filesystem and driver; on btrfs, which checks its own data, the rotted chunk cannot be read, through the
// view as on the disk.
func TestAWriteThroughTheViewIntoAFilesLastCopyCorrupt(t *testing.T) {
	needRoot(t)
	for _, tc := range repairDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			// colocate makes what the view makes in a folder go where its files are: the copy's own disk, v.
			b := newPassBenchWith(t, v, at, "[defaults]\nreplicas = 0\nsettle = \"0s\"\n[placement]\ncolocate = \"folder\"\n")
			data := make([]byte, 2*integrity.ChunkSize+1000)
			for i := range data {
				data[i] = byte(i*7 + i/4096)
			}
			// The third in a folder, so that what the program saves beside it is made with its files.
			const put, cut, saved = "put.mkv", "Films/new.mkv", "Films/saved.mkv"
			mustDo(t, os.MkdirAll(filepath.Join(at, "media", "Films"), 0o755))
			for _, name := range []string{put, cut, saved} {
				mustDo(t, os.WriteFile(filepath.Join(at, "media", name), data, 0o644))
			}
			b.scan(true)
			if got := b.text("SELECT count(*) FROM copies WHERE disk_id = 'v' AND verified_ns IS NOT NULL") + b.text("SELECT count(*) FROM copies"); got != "33" {
				t.Fatalf("verified copies, and copies: %s", got)
			}

			// The rot: the first byte of each second chunk, on the device, the volume unmounted. ntfs-3g answers no
			// FIEMAP, so ntfs3 reads where they lie.
			look := tc.driver
			if tc.fs == names.NTFS {
				look = "ntfs3"
			}
			unmountWhenFree(t, at)
			mountVolume(t, v, look, at, driverOptions(t, look)...)
			var offsets []int64
			for _, name := range []string{put, cut, saved} {
				offsets = append(offsets, physicalAt(t, filepath.Join(at, "media", name), integrity.ChunkSize))
			}
			unmountWhenFree(t, at)
			dev, err := os.OpenFile(v.device, os.O_RDWR, 0)
			mustDo(t, err)
			for _, offset := range offsets {
				if tc.fs == names.Btrfs {
					// Read once the volume is unmounted: its chunk tree is all on the device then.
					offset = btrfsPhysical(t, v.device, offset)
				}
				_, err = dev.WriteAt([]byte{data[integrity.ChunkSize] ^ 0xff}, offset)
				mustDo(t, err)
			}
			mustDo(t, dev.Sync())
			mustDo(t, dev.Close())
			mountVolume(t, v, tc.driver, at, options...)
			dropCaches(t)
			rotten := func(top, name string) {
				t.Helper()
				got, err := os.ReadFile(filepath.Join(top, name))
				switch {
				case tc.fs == names.Btrfs:
					// Its own checksum refuses the block: nothing of the chunk can be read.
					if !errors.Is(err, syscall.EIO) {
						t.Errorf("%s: btrfs read the rot: %v", name, err)
					}
				case err != nil:
					t.Errorf("%s: %v", name, err)
				case len(got) != len(data) || bytes.Equal(got, data):
					t.Errorf("%s reads %d bytes, as before: %t", name, len(got), bytes.Equal(got, data))
				}
			}
			for _, name := range []string{put, cut, saved} {
				rotten(filepath.Join(at, "media"), name)
			}

			// Due now, as a month would make them: verified long ago, by a read begun long after the copy's last change.
			_, err = b.db.ExecContext(t.Context(), "UPDATE copies SET verified_ns = 1, verify_began_ns = ctime_ns + 3600000000000")
			mustDo(t, err)
			all := []string{cut, saved, put}
			vd := scrubOf(t, b)
			if !slices.Equal(vd.Corrupt, all) || !slices.Equal(vd.Kept, all) || len(vd.Repaired)+len(vd.Quarantined)+len(vd.Conflict) != 0 {
				t.Fatalf("the first scrub: %+v", vd)
			}
			states := func() string {
				return b.text("SELECT group_concat(line, ', ') FROM (SELECT CAST(f.lpath AS TEXT) || ' ' || c.state || ' ' || f.state || ' ' || (c.verified_ns IS NOT NULL AND c.verified_ns > 1) AS line " +
					"FROM files f JOIN copies c ON c.file_id = f.id ORDER BY f.lpath)")
			}
			if got := states(); got != "Films/new.mkv corrupt corrupt 0, Films/saved.mkv corrupt corrupt 0, put.mkv corrupt corrupt 0" {
				t.Fatalf("after the first scrub: %s", got)
			}

			// The view presents each last copy, corrupt, and reads it as its disk gives it.
			_, point := fstabLine(b)
			mustDo(t, os.MkdirAll(point, 0o755))
			_, err = serveView(t, b, point, true)
			mustDo(t, err)
			for _, name := range []string{put, cut, saved} {
				rotten(point, name)
			}

			// The writes go into those copies: the chunk written back as the film holds it, in place; another cut saved
			// over the other; the third saved whole again, as a program saves a file, beside it, then renamed over it.
			f, err := os.OpenFile(filepath.Join(point, put), os.O_WRONLY, 0)
			mustDo(t, err)
			_, err = f.WriteAt(data[integrity.ChunkSize:2*integrity.ChunkSize], integrity.ChunkSize)
			mustDo(t, errors.Join(err, f.Close()))
			const another = "another cut of the film"
			mustDo(t, os.WriteFile(filepath.Join(point, cut), []byte(another), 0o644))
			mustDo(t, os.WriteFile(filepath.Join(point, "Films", ".saved.mkv.part"), data, 0o644))
			mustDo(t, os.Rename(filepath.Join(point, "Films", ".saved.mkv.part"), filepath.Join(point, saved)))
			waitFor(t, "the view to let go of the files", func() bool {
				return b.text("SELECT count(*) FROM view_ops WHERE state = 'open'") == "0"
			})
			dropCaches(t)
			wantContent(t, at, put, string(data))
			wantContent(t, at, cut, another)
			wantContent(t, at, saved, string(data))

			// A pass decides nothing of a corrupt file: the three stay as they are, and what the view journaled waits.
			b.pass()
			if got := states(); got != "Films/new.mkv corrupt corrupt 0, Films/saved.mkv corrupt corrupt 0, put.mkv corrupt corrupt 0" {
				t.Errorf("after a pass: %s", got)
			}
			if got := b.text("SELECT group_concat(kind, ', ') FROM (SELECT kind FROM view_ops WHERE kind IN ('write', 'replace') AND state = 'done' AND taken_ns IS NULL ORDER BY kind)"); got != "replace, write, write" {
				t.Errorf("the view's operations that wait: %s, want its replacement and two writes", got)
			}

			// The next scrub takes the three again, as the view wrote into them or replaced them (§16; flaw 108 of
			// conformance/models/README.md and its second form, the maintainer's remedies of 2026-12-18), and settles each
			// as a corrupt copy that changed (§16.1): the copies put right and saved whole again are kept, verified, the
			// other cut is another version, its file a conflict, every version kept and nothing written to the disk; the
			// copy the save replaced stays in the trash, as the view put it.
			vd = scrubOf(t, b)
			if !slices.Equal(vd.Again, all) || !slices.Equal(vd.Kept, []string{saved, put}) || !slices.Equal(vd.Conflict, []string{cut}) ||
				len(vd.Corrupt)+len(vd.Repaired)+len(vd.Quarantined) != 0 {
				t.Fatalf("the scrub that takes them again: %+v", vd)
			}
			if got := states(); got != "Films/new.mkv ok conflict 0, Films/saved.mkv ok unprotected 1, put.mkv ok unprotected 1" {
				t.Errorf("after the scrub that takes them again: %s", got)
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ', ') FROM trash"); got != saved {
				t.Errorf("the trash holds %q, want the copy the save replaced", got)
			}
			dropCaches(t)
			wantContent(t, at, put, string(data))
			wantContent(t, at, cut, another)
			wantContent(t, at, saved, string(data))

			// Each row holds what its copy is now, so the next pass takes the view's operations in; the view presents the
			// three.
			b.pass()
			if got := b.text("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); got != "0" {
				t.Errorf("%s operations of the view not taken in: %s", got,
					b.text("SELECT group_concat(kind || ' ' || state || ' ' || CAST(lpath AS TEXT), '; ') FROM view_ops WHERE taken_ns IS NULL"))
			}
			time.Sleep(1100 * time.Millisecond) // past the kernel's caches of 1 s
			for name, want := range map[string]string{put: string(data), cut: another, saved: string(data)} {
				if got, err := os.ReadFile(filepath.Join(point, name)); err != nil || string(got) != want {
					t.Errorf("the view reads %d bytes of %s, %v, want %d", len(got), name, err, len(want))
				}
			}
			// Nothing waits below the other cut's folder any more: the view renames it.
			if err := os.Rename(filepath.Join(point, "Films"), filepath.Join(point, "Movies")); err != nil {
				t.Errorf("the folder renamed through the view: %v", err)
			}
		})
	}
}

// scrubOf runs a scrub that may write and gives what it says of the disk v.
func scrubOf(t *testing.T, b *passBench) jobs.ScrubDisk {
	t.Helper()
	out, err := jobs.Scrub(t.Context(), b.db, b.config, b.machine, jobs.ScrubOptions{Apply: true, Quarantine: true})
	mustDo(t, err)
	i := slices.IndexFunc(out.Disks, func(d jobs.ScrubDisk) bool { return d.ID == "v" })
	if i < 0 || out.Partial {
		t.Fatalf("%+v", out)
	}
	return out.Disks[i]
}
