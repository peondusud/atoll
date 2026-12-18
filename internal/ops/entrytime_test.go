package ops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
)

// trashedWithTime moves the copy at a path to the trash as a pass does, its entry recording its file's size and its
// modification time (migration 0031), and gives the entry.
func (p *pool) trashedWithTime(path string) catalog.TrashEntry {
	p.t.Helper()
	row := p.copyRow(path)
	op, err := catalog.BeginTrash(p.t.Context(), p.db, &catalog.TrashStart{Disk: "t1", Path: path, FileKey: row.FileKey.String,
		Size: row.Size, MtimeNS: row.MtimeNS, Reason: "deleted", NowNS: repriseNow, ExpiresNS: AddRetention(repriseNow, retention)})
	if err != nil {
		p.t.Fatal(err)
	}
	moved, err := p.disk(nil).ToTrash(op, row)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := catalog.FinishTrash(p.t.Context(), p.db, op, nil, moved.Links()); err != nil {
		p.t.Fatal(err)
	}
	entry, ok, err := catalog.TrashEntryOfOp(p.t.Context(), p.db, path, op.ID)
	if err != nil || !ok || !entry.Size.Valid || !entry.MtimeNS.Valid {
		p.t.Fatalf("entry %+v, %v, %v", entry, ok, err)
	}
	return entry
}

// An entry of the trash that records its file's size and modification time (migration 0031) knows it by them as well as
// by its inode: a file at its place changed since, though of the same inode, or another file of the same size and time,
// is not the entry, and neither a restore, a restore --to's read of it, nor a purge touches it (specs.md §17.2, §17.4).
func TestAnEntryKnowsItsFileByItsSizeAndTime(t *testing.T) {
	const trashed = "Atoll/trash/2026-01-01/1/Films/a"
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, full string, mtime time.Time)
		entry  bool
	}{
		{"unchanged", func(*testing.T, string, time.Time) {}, true},
		{"its time set, the same size", func(t *testing.T, full string, mtime time.Time) {
			t.Helper()
			if err := os.Chtimes(full, mtime, mtime.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"written to, its time set back", func(t *testing.T, full string, mtime time.Time) {
			t.Helper()
			if err := os.WriteFile(full, []byte("film, longer"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(full, mtime, mtime); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"another file of the same size and time", func(t *testing.T, full string, mtime time.Time) {
			t.Helper()
			other := full + ".new"
			if err := os.WriteFile(other, []byte("film"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(other, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(other, full); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		for _, kind := range []string{catalog.OpRestore, catalog.OpUnlink, "restore --to"} {
			t.Run(tc.name+", "+kind, func(t *testing.T) {
				p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
				entry := p.trashedWithTime("Films/a")
				full := filepath.Join(p.mount, filepath.FromSlash(trashed))
				tc.change(t, full, time.Unix(0, entry.MtimeNS.Int64))
				if kind == "restore --to" {
					f, _, err := p.disk(nil).OpenTrashSource(entry.TrashPath, entry.FileKey, entry.Size, entry.MtimeNS)
					if f != nil {
						_ = f.Close()
					}
					switch {
					case tc.entry && err != nil:
						t.Fatalf("the entry is refused: %v", err)
					case !tc.entry && !errors.Is(err, ErrGone):
						t.Fatalf("what is at the entry's place passes for it: %v", err)
					}
					return
				}
				op, err := catalog.BeginFromTrash(t.Context(), p.db, kind, &entry, repriseNow)
				if err != nil {
					t.Fatal(err)
				}
				d := p.disk(nil)
				if kind == catalog.OpRestore {
					_, err = d.FromTrash(op)
				} else {
					_, err = d.PurgeEntry(op)
				}
				switch {
				case tc.entry && err != nil:
					t.Fatalf("the entry is refused: %v", err)
				case !tc.entry && !errors.Is(err, ErrGone):
					t.Fatalf("what is at the entry's place passes for it: %v", err)
				case !tc.entry:
					if absent(p.mount, trashed) || !absent(p.mount, "media/Films/a") {
						t.Errorf("what is at the entry's place moved")
					}
				case kind == catalog.OpRestore:
					if !holding(p.mount, "media/Films/a", "film") || !absent(p.mount, trashed) {
						t.Errorf("the entry is not restored")
					}
				default:
					if !absent(p.mount, trashed) {
						t.Errorf("the entry is not purged")
					}
				}
			})
		}
	}
}
