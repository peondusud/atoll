//go:build loopdev

package loopdev

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAFilesRenameThroughTheViewOnEachDriver: a file renamed through Atoll's own view on v, the driver under test,
// which holds its original, then, once a pass took that rename in, renamed again onto another file the view presents
// from v. On ntfs-3g and lowntfs-3g, whose rename refuses RENAME_NOREPLACE, each rename runs under an operation rename
// of ops that its row names, the file's old name going through <workdir>/tmp/ (specs.md §17.1, §21.2; migration 0035;
// the maintainer, 2026-12-10); on every other driver each is one call, and names none. Either way no event is written
// for it, nothing is left in tmp/ nor planned, the passes take both to k, where nothing reads the view's rename as a
// move of Atoll's own, and as a cold cache reads them both disks hold the renamed file at its last name alone. A file
// a program saves at the old name as that name goes, which the old form removed there, takes two calls timed to a few
// microseconds: the tests of internal/ops and of internal/view/writer make it.
func TestAFilesRenameThroughTheViewOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range trashDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := viewedPool(t, v, at, "[deletes]\ndebounce = \"1s\"\ndirect = \"restore\"\n[deletes.mass_guard]\npercent = \"100%\"\n[modifies.mass_guard]\npercent = \"100%\"\n[modifies.day_guard]\npercent = \"100%\"\n",
				"Films/a.mkv", "the film at a", "Films/b.mkv", "the film at b, older")
			through := map[bool]string{false: "0", true: "1"}[tc.driver == "ntfs-3g" || tc.driver == "lowntfs-3g"]
			// named counts the operations rename of ops on v, done, that a row of that kind of the view's journal names.
			named := func(kind string) string {
				return b.text(`SELECT count(*) FROM view_ops v JOIN ops o ON o.id = v.rename_op_id
					WHERE v.kind = ? AND o.kind = 'rename' AND o.disk_id = 'v' AND o.state = 'done'`, kind)
			}

			point, s := viewPoint(t, b)
			mustDo(t, os.Rename(filepath.Join(point, "Films", "a.mkv"), filepath.Join(point, "Films", "c.mkv")))
			wantContent(t, at, "Films/c.mkv", "the film at a")
			if _, err := os.Stat(filepath.Join(at, "media", "Films", "a.mkv")); err == nil {
				t.Errorf("v still holds Films/a.mkv")
			}
			if got := b.text("SELECT group_concat(kind || ':' || disk_id || ':' || state, ' ') FROM view_ops"); got != "rename:v:done" {
				t.Fatalf("the view's journal after the rename: %s", got)
			}
			if got := named("rename"); got != through {
				t.Errorf("%s operations of ops for the rename, want %s", got, through)
			}
			if got := b.text("SELECT count(*) FROM ops WHERE kind = 'rename'"); got != through {
				t.Errorf("%s operations rename before any pass, want %s", got, through)
			}
			if got := b.text("SELECT count(*) FROM events WHERE kind = 'rename'"); got != "0" {
				t.Errorf("%s rename events for a rename through the view", got)
			}
			b.takenIn()
			wantContent(t, b.keep, "Films/c.mkv", "the film at a")

			mustDo(t, os.Rename(filepath.Join(point, "Films", "c.mkv"), filepath.Join(point, "Films", "b.mkv")))
			s.stop()
			mustDo(t, s.wait())
			if got := b.text("SELECT group_concat(kind || ':' || disk_id || ':' || state, ' ') FROM (SELECT * FROM view_ops ORDER BY id)"); got != "rename:v:done replace:v:done" {
				t.Fatalf("the view's journal: %s", got)
			}
			if got := named("replace"); got != through {
				t.Errorf("%s operations of ops for the replacement's rename, want %s", got, through)
			}
			entries, err := os.ReadDir(filepath.Join(at, "Atoll", "tmp"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".part") {
					t.Errorf("tmp/ of v keeps %s", e.Name())
				}
			}

			b.takenIn()
			dropCaches(t)
			for _, top := range []string{b.keep, at} {
				wantContent(t, top, "Films/b.mkv", "the film at a")
				for _, gone := range []string{"a.mkv", "c.mkv"} {
					if _, err := os.Stat(filepath.Join(top, "media", "Films", gone)); err == nil {
						t.Errorf("%s still holds Films/%s", top, gone)
					}
				}
			}
			if got := b.text("SELECT count(DISTINCT disk_id) FROM trash"); got != "2" {
				t.Errorf("the copy replaced is in the trash of %s disks", got)
			}
			if got := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); got != "0" {
				t.Errorf("%s operations left planned", got)
			}
			if got := b.text("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL"); got != "0" {
				t.Errorf("%s copies said to sit at another name than their file's", got)
			}
		})
	}
}
