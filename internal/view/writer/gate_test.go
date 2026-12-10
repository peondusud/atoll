package writer

import (
	"encoding/base64"
	"errors"
	"fmt"
	"testing"

	"github.com/peondusud/atoll/internal/vectors"
)

// The gate of a folder's rename through the view (specs.md §21.2; the maintainer, 2026-12-09, "garder l'actuelle et
// simplifier"): the view renames a folder only when every disk that holds it has its handle, and nothing waits at or
// below either name; otherwise nothing changes, and the program copies instead, as across two filesystems.

type gateCopy struct {
	Disk     string `json:"disk"`
	State    string `json:"state"`
	GoneKind string `json:"gone_kind"`
	OldPath  string `json:"old_path"`
}

type gateVector struct {
	Note     string     `json:"note"`
	FilePath string     `json:"file_path"`
	Copies   []gateCopy `json:"copies"`
	Files    []struct {
		Path   string     `json:"path"`
		Copies []gateCopy `json:"copies"`
	} `json:"files"`
	EntriesGone []string `json:"entries_gone"`
	CopiesGone  []string `json:"copies_gone"`
	Jobs        []struct {
		Kind  string `json:"kind"`
		State string `json:"state"`
		File  string `json:"file"`
		From  string `json:"from"`
		To    string `json:"to"`
	} `json:"jobs"`
	ViewOps []struct {
		Kind   string `json:"kind"`
		Disk   string `json:"disk"`
		Path   string `json:"path"`
		Folder bool   `json:"folder"`
		State  string `json:"state"`
		Taken  bool   `json:"taken"`
	} `json:"view_ops"`
	Away []string `json:"away"`
	Want string   `json:"want"`
}

func TestTheGateAsItsVectorsSay(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString
	for i, v := range vectors.Load[gateVector](t, "view_gate.json") {
		t.Run(fmt.Sprintf("%d %s", i, v.Note), func(t *testing.T) {
			b := newBench(t, "ext4")
			if v.FilePath != "" {
				b.exec("UPDATE files SET lpath = CAST(? AS BLOB) WHERE id = 1", v.FilePath)
			}
			b.changeCopies(1, v.Copies)
			for j, f := range v.Files {
				id := 100 + j
				b.exec(`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, CAST(? AS BLOB), 1, 9, 1, 'deferred', 'ok', 0, 0)`, id, f.Path)
				for _, c := range f.Copies {
					b.exec(`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state) VALUES (?, ?, 1, 9, 'user', 0, 'ok')`, id, c.Disk)
				}
				b.changeCopies(id, f.Copies)
			}
			for _, disk := range v.EntriesGone {
				b.exec("DELETE FROM entries WHERE disk_id = ?", disk)
			}
			for _, disk := range v.CopiesGone {
				b.exec("DELETE FROM copies WHERE disk_id = ?", disk)
			}
			for _, j := range v.Jobs {
				if j.File != "" {
					b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) VALUES (?, (SELECT id FROM files WHERE lpath = CAST(? AS BLOB)), 't1', 't2', ?)", j.Kind, j.File, j.State)
					continue
				}
				payload := fmt.Sprintf(`{"from_b64":%q,"to_b64":%q}`, enc([]byte(j.From)), enc([]byte(j.To)))
				b.exec("INSERT INTO jobs(kind, src_disk, dst_disk, payload, state) VALUES (?, 't1', 't2', ?, ?)", j.Kind, payload, j.State)
			}
			for _, o := range v.ViewOps {
				var taken any
				if o.Taken {
					taken = 1
				}
				b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, state, at_ns, taken_ns) VALUES (?, ?, CAST(? AS BLOB), ?, ?, 1, ?)", o.Kind, o.Disk, o.Path, o.Folder, o.State, taken)
			}
			for _, disk := range v.Away {
				b.w.handles.Drop(disk)
			}
			err := b.w.Rename(t.Context(), "Films", "Movies", false, root)
			switch v.Want {
			case "renamed":
				if err != nil {
					t.Fatalf("the rename: %v", err)
				}
			case "waits", "holder-away":
				want := map[string]error{"waits": ErrWaits, "holder-away": ErrHolderAway}[v.Want]
				if !errors.Is(err, want) {
					t.Fatalf("the rename answers %v, want %v", err, want)
				}
				b.nothingRenamed()
			default:
				t.Fatalf("want %q", v.Want)
			}
		})
	}
}

// changeCopies changes the copies of a file as a vector says.
func (b *bench) changeCopies(id int, copies []gateCopy) {
	b.t.Helper()
	for _, c := range copies {
		if c.State != "" {
			b.exec("UPDATE copies SET state = ? WHERE file_id = ? AND disk_id = ?", c.State, id, c.Disk)
		}
		if c.GoneKind != "" {
			b.exec("UPDATE copies SET gone_ns = 5, gone_kind = ? WHERE file_id = ? AND disk_id = ?", c.GoneKind, id, c.Disk)
		}
		if c.OldPath != "" {
			b.exec("UPDATE copies SET old_lpath = CAST(? AS BLOB) WHERE file_id = ? AND disk_id = ?", c.OldPath, id, c.Disk)
		}
	}
}

// nothingRenamed checks that each disk still holds Films/a.mkv, none Movies, and that the view journaled no folder's
// rename.
func (b *bench) nothingRenamed() {
	b.t.Helper()
	for _, disk := range []string{"t1", "t2"} {
		if got := b.on(disk, "Films/a.mkv"); got != "from "+disk {
			b.t.Errorf("%s, Films/a.mkv: %q", disk, got)
		}
		if got := b.on(disk, "Movies/a.mkv"); got != "absent" {
			b.t.Errorf("%s, Movies/a.mkv: %q", disk, got)
		}
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE folder = 1 AND kind = 'rename'"); n != 0 {
		b.t.Errorf("%d folder renames journaled", n)
	}
}

// What the view did below the folder and no pass took in yet holds the rename back; taken in, it lets it through.
func TestAFolderIsNotRenamedWhileAnOperationOfTheViewBelowItIsNotTakenIn(t *testing.T) {
	b := newBench(t, "ext4")
	if err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	if err := b.w.Rename(t.Context(), "Films", "Movies", false, root); !errors.Is(err, ErrWaits) {
		t.Fatalf("a folder's rename while a file's below it is not taken in answers %v", err)
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE folder = 1"); n != 0 {
		t.Errorf("%d folder renames journaled", n)
	}
	b.exec("UPDATE view_ops SET taken_ns = 1")
	b.exec("UPDATE files SET lpath = CAST('Films/b.mkv' AS BLOB)")
	if err := b.w.Rename(t.Context(), "Films", "Movies", false, root); err != nil {
		t.Fatal(err)
	}
	if got := b.on("t2", "Movies/b.mkv"); got != "from t2" {
		t.Errorf("t2, Movies/b.mkv: %q", got)
	}
}

// What the daemon, another process, records of a folder's names while the view renames it comes before the gate's
// look, which then holds the rename back, or after the rename's row of the journal, which the daemon's own
// transaction then reads (catalog.ErrViewHolds): the look and the row are one transaction of the catalog (specs.md
// §21.2, the gate; the review of 2026-12-09). Before, they were two, and the view asked the time between them: a copy
// below the folder a pass found stale then, the rename went all the same, the gate having read nothing of it.
func TestWhatComesToWaitAsAFolderIsRenamedIsReadByItsGate(t *testing.T) {
	b := newBench(t, "ext4")
	b.machine.atNow = func() { b.exec("UPDATE copies SET state = 'stale' WHERE disk_id = 't2'") }
	if err := b.w.Rename(t.Context(), "Films", "Movies", false, root); !errors.Is(err, ErrWaits) {
		t.Fatalf("a folder's rename as a copy below it comes to wait answers %v, want ErrWaits", err)
	}
	if n := b.count("SELECT count(*) FROM copies WHERE state = 'stale'"); n != 1 {
		t.Fatalf("%d stale copies: the catalog was not written as the view asked the time", n)
	}
	b.nothingRenamed()
}

// The writer without its gate renames as before: what the tests of what follows the gate use.
func TestAWriterWithoutItsGateRenamesAsBefore(t *testing.T) {
	b := newBench(t, "ext4")
	b.w.Ungated()
	b.exec("UPDATE copies SET gone_ns = 5, gone_kind = 'moved' WHERE disk_id = 't2'")
	if err := b.w.Rename(t.Context(), "Films", "Movies", false, root); err != nil {
		t.Fatal(err)
	}
	for _, disk := range []string{"t1", "t2"} {
		if got := b.on(disk, "Movies/a.mkv"); got != "from "+disk {
			t.Errorf("%s, Movies/a.mkv: %q", disk, got)
		}
	}
}
