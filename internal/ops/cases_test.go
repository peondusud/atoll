package ops

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/watch"
)

// Whatever stands at a path is in its way, a folder as well as a file, and a file where a folder of it should be is in
// the way of everything below it (specs.md §17.4).
func TestLookAtFindsWhatStandsInTheWay(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	d := p.disk(nil)
	for _, path := range []string{"Films", "Films/a", "Films/a/b", "Films/a/b/c"} {
		if taken, missing, err := d.LookAt(path, ""); err != nil || !taken || len(missing) != 0 {
			t.Errorf("%s: taken %v, missing %v, %v", path, taken, missing, err)
		}
	}
}

// A marker of the largest size a marker may have is read; one byte more, and it is no marker (specs.md §10).
func TestReadMarkerAtTakesAMarkerOfTheLargestSize(t *testing.T) {
	mount := t.TempDir()
	if err := os.Mkdir(filepath.Join(mount, "Atoll"), 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(mount, "Atoll", "disk.toml")
	largest := bytes.Repeat([]byte("#"), markerLimit)
	if err := os.WriteFile(marker, largest, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, found, err := ReadMarkerAt(mount, "Atoll"); err != nil || !found || len(got) != markerLimit {
		t.Errorf("%d bytes, found %v, %v", len(got), found, err)
	}
	if err := os.WriteFile(marker, append(largest, '#'), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadMarkerAt(mount, "Atoll"); !errors.Is(err, ErrNoMarker) {
		t.Errorf("one byte more: %v", err)
	}
}

// A row that records no size, or no modification time, says nothing the file can be found to match: it was edited, as
// a file of another size or time was (specs.md §17.2).
func TestARowWithoutASizeOrATimeSaysTheFileWasEdited(t *testing.T) {
	const at = 5 * int64(time.Second)
	known := func(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: true} }
	fiveSeconds := fsx.Stat{Mtime: fsx.Time{Sec: 5}}
	for _, tc := range []struct {
		name string
		row  catalog.KnownCopy
		st   fsx.Stat
		want bool
	}{
		{"as recorded", catalog.KnownCopy{Size: known(0), MtimeNS: known(at)}, fiveSeconds, false},
		{"no size recorded", catalog.KnownCopy{MtimeNS: known(at)}, fiveSeconds, true},
		{"no time recorded", catalog.KnownCopy{Size: known(0)}, fsx.Stat{}, true},
		{"another size", catalog.KnownCopy{Size: known(1), MtimeNS: known(at)}, fiveSeconds, true},
		{"another time", catalog.KnownCopy{Size: known(0), MtimeNS: known(at)}, fsx.Stat{}, true},
	} {
		if got, err := editedInPlace(&tc.row, &tc.st); err != nil || got != tc.want {
			t.Errorf("%s: %v, %v", tc.name, got, err)
		}
	}
}

// A folder made below the root, its inode journaled, then gone, and a file that took its inode number at its name before
// the reprise: no folder of Atoll's, the operation is undone with a warning, and the file is left as it is (specs.md
// §17.2, §17.4).
func TestTheRepriseOfAFolderMadeFindsAFileOfItsInode(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	op, err := catalog.BeginMkdir(t.Context(), p.db, "t1", "Films/New", LikeOf(nil), repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	put(t, p.mount, "media/Films/New", "a file")
	file := statAt(t, p.mount, "media/Films/New")
	if err := catalog.SetCreateKey(t.Context(), p.db, op, keyOf(&file)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.recover(); err != nil || p.opState(op.ID) != "undone" {
		t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
	}
	if !holding(p.mount, "media/Films/New", "a file") {
		t.Error("the file changed")
	}
	if got := p.count("SELECT count(*) FROM events WHERE kind = 'op-undone' AND json_extract(data, '$.op') = ?", op.ID); got != 1 {
		t.Errorf("%d warnings", got)
	}
}

// A folder made below the root that already has the mode and owner of the folder it stands for is finished as it is:
// the reprise writes nothing to it (specs.md §17.2, §17.4).
func TestTheRepriseOfAFolderMadeAsItShouldBeWritesNothing(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	p := newPool(t, func(mount string) {
		put(t, mount, "media/Films/a", "film")
		if err := os.Mkdir(filepath.Join(mount, "media", "Model"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	model := statAt(t, p.mount, "media/Model")
	op, err := catalog.BeginMkdir(t.Context(), p.db, "t1", "Films/New", LikeOf(&model), repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p.mount, "media", "Films", "New"), 0o700); err != nil {
		t.Fatal(err)
	}
	made := statAt(t, p.mount, "media/Films/New")
	if made.Mode != model.Mode || made.Uid != model.Uid || made.Gid != model.Gid {
		t.Fatalf("made %o %d:%d, the model %o %d:%d", made.Mode, made.Uid, made.Gid, model.Mode, model.Uid, model.Gid)
	}
	if err := catalog.SetCreateKey(t.Context(), p.db, op, keyOf(&made)); err != nil {
		t.Fatal(err)
	}
	planned, err := catalog.PlannedOps(t.Context(), p.db)
	if err != nil {
		t.Fatal(err)
	}
	var written []string
	d := p.disk(func(call, name string) error {
		if writes[call] {
			written = append(written, call+" "+name)
		}
		return nil
	})
	if _, err := d.Recover(t.Context(), p.db, planned, repriseNow+int64(time.Hour), retention); err != nil || p.opState(op.ID) != "done" {
		t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
	}
	if len(written) != 0 {
		t.Errorf("written: %v", written)
	}
}

// A copy shorter than its row says, read with no error but its end, is no copy the reprise of a repair can weigh: an
// unexpected end, whether its disk confirmed or not (specs.md §16.1).
func TestTheChunksOfACopyShorterThanItsRow(t *testing.T) {
	dir, err := fsx.OpenDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	f, err := dir.CreateFile("a", 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteAt([]byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	sum := integrity.ChunkSum([]byte("xy"))
	row := &catalog.RepairCopy{Size: 2, Chunks: sum[:]}
	for _, confirmed := range []bool{false, true} {
		if chunks, err := chunksNow(f, row, nil, nil, confirmed); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("confirmed %v: %+v, %v", confirmed, chunks, err)
		}
	}
}

// The journal names where each operation put a file: a place that holds another file now, or a folder that took the
// file's inode number, is not where the file is (specs.md §15.5, invariant 11).
func TestOwnFilesTakeNothingElseAtTheirPlace(t *testing.T) {
	p := newPool(t, func(mount string) {
		put(t, mount, "media/Films/a", "film")
		put(t, mount, "media/Films/b", "another film")
	})
	keyA := p.copyRow("Films/a").FileKey.String
	a := p.trashed("Films/a")
	placeA := filepath.Join(p.mount, "Atoll", "trash", filepath.FromSlash(a.TrashPath))
	// Made before a goes, so that it cannot take a's inode number.
	if err := os.WriteFile(placeA+".new", []byte("someone else's"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(placeA+".new", placeA); err != nil {
		t.Fatal(err)
	}
	b := p.trashed("Films/b")
	placeB := filepath.Join(p.mount, "Atoll", "trash", filepath.FromSlash(b.TrashPath))
	if err := os.Remove(placeB); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(placeB, 0o755); err != nil {
		t.Fatal(err)
	}
	folder := statAt(t, p.mount, "Atoll/trash/"+b.TrashPath)
	keyB := keyOf(&folder)
	if _, err := p.db.ExecContext(t.Context(), "UPDATE ops SET file_key = ? WHERE id = ?", keyB, b.OpID); err != nil {
		t.Fatal(err)
	}
	if other := statAt(t, p.mount, "Atoll/trash/"+a.TrashPath); keyOf(&other) == keyA {
		t.Fatal("the other file has a's inode")
	}
	out, err := p.disk(nil).OwnFiles(t.Context(), p.db, map[string]bool{keyA: true, keyB: true}, watch.Unbounded)
	if err != nil || len(out[keyA]) != 0 || len(out[keyB]) != 0 {
		t.Errorf("found %d and %d, %v", len(out[keyA]), len(out[keyB]), err)
	}
}

// A walk of the trash leaves out what Atoll's own view deleted, and goes on past each: whatever order the disk lists
// the folders in, every file that no operation names is found (specs.md §21.2, invariant 11).
func TestOwnFilesWalkPastWhatTheViewDeletedWhereverItComes(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e"}
	p := newPool(t, func(mount string) {
		for _, name := range names {
			put(t, mount, "media/"+name, "deleted "+name)
		}
	})
	d := p.disk(nil)
	asked := map[string]bool{}
	for _, path := range names {
		row := p.copyRow(path)
		asked[row.FileKey.String] = true
		op, err := catalog.BeginViewTrash(t.Context(), p.db, &catalog.ViewOp{Kind: catalog.ViewUnlink, Disk: "t1", Path: path, FileKey: row.FileKey.String, AtNS: repriseNow},
			&catalog.TrashStart{Disk: "t1", Path: path, FileKey: row.FileKey.String, Size: row.Size, Reason: "deleted", NowNS: repriseNow,
				ExpiresNS: AddRetention(repriseNow, retention)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.ToTrash(op, row); err != nil {
			t.Fatal(err)
		}
	}
	// Folders that no operation names, as many as the view's: each of the view's comes before one of them, in all but
	// one order in 252 the disk may list them in.
	var strangers []string
	for i := range names {
		place := fmt.Sprintf("Atoll/trash/2026-01-01/notes%d/x", i)
		put(t, p.mount, place, "a stranger")
		key := keyAt(t, p.mount, place)
		strangers = append(strangers, key)
		asked[key] = true
	}
	out, err := d.OwnFiles(t.Context(), p.db, asked, watch.Unbounded)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, key := range strangers {
		found += len(out[key])
	}
	if found != len(strangers) || len(out) != len(strangers) {
		t.Errorf("found %d of %d, %d inodes in all", found, len(strangers), len(out))
	}
}

// The reprise of a time, a mode or an owner set that finds neither what was set nor what the copy's row says finds a
// change since: undone with a warning; what the row says is nothing that happened, undone with none. A row that
// records no owner says none of the copy's (specs.md §17.2).
func TestTheRepriseOfMetadataWarnsOfAChangeSinceAlone(t *testing.T) {
	film := func(mount string) { put(t, mount, "media/Films/a", "film") }
	for _, k := range []struct {
		name   string
		begin  func(p *pool, key string) (*Op, error)
		change func(full string) error
		root   bool
	}{
		{"a time", func(p *pool, key string) (*Op, error) {
			return catalog.BeginUtimens(t.Context(), p.db, "t1", "Films/a", key, 1000*int64(time.Second)+5, repriseNow) //nolint:wrapcheck // a test's
		}, func(full string) error { return os.Chtimes(full, time.Unix(2000, 0), time.Unix(2000, 0)) }, false},
		{"a mode", func(p *pool, key string) (*Op, error) {
			return catalog.BeginChmod(t.Context(), p.db, "t1", "Films/a", key, 0o600, repriseNow) //nolint:wrapcheck // a test's
		}, func(full string) error { return os.Chmod(full, 0o640) }, false},
		{"an owner", func(p *pool, key string) (*Op, error) {
			return catalog.BeginChown(t.Context(), p.db, "t1", "Films/a", key, 1000, 1001, repriseNow) //nolint:wrapcheck // a test's
		}, func(full string) error { return os.Lchown(full, 2000, -1) }, true},
	} {
		if k.root && os.Getuid() != 0 {
			continue
		}
		for _, changed := range []bool{false, true} {
			p := newPool(t, film)
			op, err := k.begin(p, p.copyRow("Films/a").FileKey.String)
			if err != nil {
				t.Fatal(err)
			}
			if changed {
				if err := k.change(filepath.Join(p.mount, "media", "Films", "a")); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := p.recover(); err != nil || p.opState(op.ID) != "undone" {
				t.Fatalf("%s, changed %v: %v, the operation %s", k.name, changed, err, p.opState(op.ID))
			}
			warned := p.count("SELECT count(*) FROM events WHERE kind = 'op-undone' AND json_extract(data, '$.op') = ?", op.ID) == 1
			if warned != changed {
				t.Errorf("%s, changed %v: warned %v", k.name, changed, warned)
			}
		}
	}
	if os.Getuid() != 0 {
		return
	}
	p := newPool(t, film)
	key := p.copyRow("Films/a").FileKey.String
	if _, err := p.db.ExecContext(t.Context(), "UPDATE copies SET uid = NULL, gid = NULL"); err != nil {
		t.Fatal(err)
	}
	op, err := catalog.BeginChown(t.Context(), p.db, "t1", "Films/a", key, 1000, 1001, repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.recover(); err != nil || p.opState(op.ID) != "undone" {
		t.Fatalf("no owner recorded: %v, the operation %s", err, p.opState(op.ID))
	}
	if got := p.count("SELECT count(*) FROM events WHERE kind = 'op-undone' AND json_extract(data, '$.op') = ?", op.ID); got != 1 {
		t.Errorf("no owner recorded: %d warnings", got)
	}
}
