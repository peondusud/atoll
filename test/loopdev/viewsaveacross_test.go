//go:build loopdev

package loopdev

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
)

// TestViewSaveAcrossDisks: an atomic save through Atoll's own view whose temporary file lands on another disk than the
// file it replaces is presented from (specs.md §21.2; the maintainer's decision 8 of 2026-12-09, "the code follows
// §21.2"), on a pool of ext4 and of each driver. The view makes a new file on the disk with the most room, so a
// program that saves by a temporary file and a rename meets it whenever that disk is not its file's: before, the
// rename answered EXDEV. Two saves: of a file both disks hold, where the copy the rename lands on goes to the trash of
// the rename's disk and the original, on the other, goes by the pass; and of a file its own disk alone holds, where the
// copy presented goes to the trash of its disk at once. Each reads at once through the view as saved; the passes take
// it in, the file replaced in the trash of each disk that held it and nowhere else, no conflict, the view presenting
// the same; then break glass, plain mergerfs at the same point presenting the same.
func TestViewSaveAcrossDisks(t *testing.T) {
	needRoot(t)
	needMergerfs(t)
	for _, tc := range []struct {
		name   string
		fs     names.Filesystem
		driver string
	}{{"ext4", names.Ext4, ""}, {"ntfs-3g", names.NTFS, "ntfs-3g"}} {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := newPassBenchWith(t, v, at, "[defaults]\nsettle = \"0s\"\n[[rule]]\nlabel = \"solo\"\npath = \"Solo/**\"\nreplicas = 0\n")
			mounts := map[string]string{"k": b.keep, "v": b.at}
			// In each folder, K.nfo is made on k and T.nfo on v: both disks get each of Films, its original where it
			// was made, and each of Solo stays where it was made, alone.
			for _, folder := range []string{"Films", "Solo"} {
				write(t, b.keep, folder+"/K.nfo", folder+" k v1")
				write(t, b.at, folder+"/T.nfo", folder+" t v1")
			}
			b.scan(false)
			catchUpButSolo(b)
			b.scan(false)
			line, point := fstabLine(b)
			mustDo(t, os.MkdirAll(point, 0o755))
			served, err := serveView(t, b, point, true)
			mustDo(t, err)
			in := func(path string) string { return filepath.Join(point, path) }
			on := func(disk, path string) string {
				data, err := os.ReadFile(filepath.Join(mounts[disk], "media", path))
				switch {
				case errors.Is(err, os.ErrNotExist):
					return "absent"
				case err != nil:
					t.Fatal(err)
				}
				return string(data)
			}

			// save writes a temporary file in a folder through the view, finds the disk it landed on, and renames it
			// onto the file of that folder the view presents from the other disk. It gives the name saved, the
			// rename's disk and the other.
			save := func(folder string) (target, landed, other string) {
				t.Helper()
				tmp := folder + "/save.tmp"
				mustDo(t, os.WriteFile(in(tmp), []byte(folder+" v2"), 0o644))
				switch {
				case on("k", tmp) != "absent":
					target, landed, other = folder+"/T.nfo", "k", "v"
				case on("v", tmp) != "absent":
					target, landed, other = folder+"/K.nfo", "v", "k"
				default:
					t.Fatalf("%s is on neither disk", tmp)
				}
				if err := os.Rename(in(tmp), in(target)); err != nil {
					t.Fatalf("the save of %s, its temporary file on %s: %v", target, landed, err)
				}
				if data, err := os.ReadFile(in(target)); err != nil || string(data) != folder+" v2" {
					t.Errorf("%s through the view once saved: %q, %v", target, data, err)
				}
				if _, err := os.Lstat(in(tmp)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s through the view once renamed: %v", tmp, err)
				}
				if got := on(landed, target); got != folder+" v2" {
					t.Errorf("%s holds %q at %s", landed, got, target)
				}
				return target, landed, other
			}
			journaled := func(target string) string {
				return b.text(`SELECT v.disk_id || ' ' || o.disk_id || ' ' || v.state FROM view_ops v JOIN ops o ON o.id = v.op_id
					WHERE v.kind = 'replace' AND CAST(v.lpath2 AS TEXT) = ?`, target)
			}

			// Both disks hold the file: the copy the rename lands on goes, on the rename's disk; the other disk's,
			// the original, stays where it is until a pass, which takes the file replaced for deleted through the view.
			both, landedBoth, otherBoth := save("Films")
			if got := journaled(both); got != landedBoth+" "+landedBoth+" done" {
				t.Errorf("the replacement of %s is journaled %q, want its rename and its trash on %s", both, got, landedBoth)
			}
			if got := on(otherBoth, both); got == "absent" || got == "Films v2" {
				t.Errorf("%s holds %q at %s before any pass", otherBoth, got, both)
			}
			// Its own disk alone holds the file: the copy presented goes, on its disk, at once.
			alone, landedAlone, otherAlone := save("Solo")
			if got := journaled(alone); got != landedAlone+" "+otherAlone+" done" {
				t.Errorf("the replacement of %s is journaled %q, want its rename on %s and its trash on %s", alone, got, landedAlone, otherAlone)
			}
			if got := on(otherAlone, alone); got != "absent" {
				t.Errorf("%s still holds %q at %s", otherAlone, got, alone)
			}
			before := described(t, point)

			catchUpButSolo(b)
			b.scan(false)
			b.settle()
			open, err := catalog.OpenViewOps(t.Context(), b.db)
			mustDo(t, err)
			if len(open) != 0 {
				t.Errorf("not taken in: %+v", open)
			}
			for _, disk := range []string{"k", "v"} {
				if got := on(disk, both); got != "Films v2" {
					t.Errorf("%s holds %q at %s once the passes ran", disk, got, both)
				}
				for _, tmp := range []string{"Films/save.tmp", "Solo/save.tmp"} {
					if got := on(disk, tmp); got != "absent" {
						t.Errorf("%s holds %q at %s", disk, got, tmp)
					}
				}
			}
			if got := on(landedAlone, alone) + ", " + on(otherAlone, alone); got != "Solo v2, absent" {
				t.Errorf("%s on the rename's disk and on the other: %s", alone, got)
			}
			if got := b.text("SELECT count(DISTINCT disk_id) FROM trash WHERE CAST(lpath AS TEXT) = ?", both); got != "2" {
				t.Errorf("the file replaced at %s is in the trash of %s disks, want 2", both, got)
			}
			if got := b.text("SELECT group_concat(disk_id || ' ' || reason, ', ') FROM trash WHERE CAST(lpath AS TEXT) = ?", alone); got != otherAlone+" overwritten" {
				t.Errorf("the file replaced at %s in the trash: %q, want one copy, on %s", alone, got, otherAlone)
			}
			if got := b.text("SELECT count(*) FROM files WHERE state = 'conflict'"); got != "0" {
				t.Errorf("%s files in conflict", got)
			}
			if got := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); got != "0" {
				t.Errorf("%s operations left planned", got)
			}
			time.Sleep(1100 * time.Millisecond) // past the kernel's caches of the view
			if after := described(t, point); !maps.Equal(after, before) {
				t.Errorf("once taken in, the view presents\n%v\nwhere it presented\n%v", after, before)
			}

			served.stop()
			mustDo(t, served.wait())
			mountView(t, line, point)
			if merged := described(t, point); !maps.Equal(merged, before) {
				t.Errorf("break glass: mergerfs presents\n%v\nwhere the view presented\n%v", merged, before)
			}
		})
	}
}

// catchUpButSolo is catchUp for a pool whose files below Solo/ take no replica: each stays unprotected, which is its
// state for good (specs.md §13.4), and every other file is ok once the passes and the copies ran.
func catchUpButSolo(b *passBench) {
	b.t.Helper()
	const behind = "state <> 'ok' AND NOT (state = 'unprotected' AND CAST(lpath AS TEXT) LIKE 'Solo/%')"
	for range 5 {
		b.settle()
		if _, err := jobs.Replicate(b.t.Context(), b.db, b.config, b.machine, jobs.ReplicateOptions{Now: true}, func(*jobs.ReplicateItem) error { return nil }); err != nil {
			b.t.Fatal(err)
		}
		if b.text("SELECT count(*) FROM files WHERE "+behind)+b.text("SELECT count(*) FROM copies WHERE state <> 'ok'") == "00" {
			return
		}
	}
	b.t.Fatalf("files not caught up: %s; copies not ok: %s; jobs: %s",
		b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || state, '; ') FROM files WHERE "+behind),
		b.text("SELECT group_concat(disk_id || ' ' || state, '; ') FROM copies WHERE state <> 'ok'"),
		b.text("SELECT group_concat(kind || ' ' || state || ' ' || COALESCE(src_disk, '-') || '>' || COALESCE(dst_disk, '-'), '; ') FROM jobs"))
}
