package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
)

// TestReadingFilesAllocatesLittleForEachFile: every pass reads each file of the catalog with its copies, a page at a
// time (FileReader), and lets go of what it read once that page is planned, so what it allocates there is what the
// runtime collects. A pass with nothing to do on 200,000 files a disk is bound by that collection, which holds the
// runtime at its soft limit, at times past it (specs.md §26): its reads allocated some 2.9 kB for each file of two
// copies, two thirds of it not the driver's. A file's row and each copy's escaped to the heap row after row, as
// their addresses went to Scan; each file's list of copies grew one copy at a time; and each page's list of files
// grew from one. Now the rows are scanned into the same variables, a page is given room at once for as many files
// as the page before it held, and a file's copies are a list of their own count, the copies of no other file behind
// it, as what a page gives is the caller's and holds nothing the caller does not keep. 3,044 bytes a file before,
// 1,615 since.
func TestReadingFilesAllocatesLittleForEachFile(t *testing.T) {
	const files = 3000
	db := filesOfTwoCopies(t, files)
	read := func() int {
		r := NewFileReader(db)
		n := 0
		for {
			page, err := r.Next(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(page) == 0 {
				return n
			}
			for i := range page {
				if len(page[i].Copies) != 2 || cap(page[i].Copies) != 2 {
					t.Fatalf("%s: %d copies in room for %d", page[i].Path, len(page[i].Copies), cap(page[i].Copies))
				}
			}
			n += len(page)
		}
	}
	read() // the statements and the driver's own state, once
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	n := read()
	runtime.ReadMemStats(&after)
	if n != files {
		t.Fatalf("%d files read, for %d", n, files)
	}
	per := (after.TotalAlloc - before.TotalAlloc) / files
	t.Logf("%d bytes allocated for each file", per)
	// The race detector allocates on its own: 1,838 bytes a file with it, still far from 3,044 before.
	most := uint64(1700)
	if raceBuild {
		most = 2100
	}
	if per > most {
		t.Errorf("%d bytes allocated for each file of two copies, for %d at most", per, most)
	}
}

// TestReadingOneFileTakesNoRoomForAPage: a file read alone, by its path or its id, and the first page of a reader, are
// given room for one file and grow, not for a full page at once (a page is given the room the page before it held): a
// pass reads thousands of files one at a time, as when the mass-modification guard holds every file a tool rewrote,
// and a plan with one file to place reads a page of one. Given room for a full page, each such read allocated some
// 200 kB, and 6 kB since (TestPlacingAFileHoldsNoNameOfItsDisk, internal/jobs, found it).
func TestReadingOneFileTakesNoRoomForAPage(t *testing.T) {
	db := filesOfTwoCopies(t, 10)
	ctx := t.Context()
	finder, err := NewFileFinder(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = finder.Close() })
	for _, tc := range []struct {
		name string
		read func() error
	}{
		{"FileAt", func() error {
			f, err := FileAt(ctx, db, "set/003/3.mkv")
			if err == nil && (f == nil || len(f.Copies) != 2) {
				err = fmt.Errorf("%+v", f)
			}
			return err
		}},
		{"FileByID", func() error {
			f, err := FileByID(ctx, db, 4)
			if err == nil && (f == nil || len(f.Copies) != 2) {
				err = fmt.Errorf("%+v", f)
			}
			return err
		}},
		{"FileFinder.ByID", func() error {
			f, err := finder.ByID(ctx, 4)
			if err == nil && (f == nil || len(f.Copies) != 2) {
				err = fmt.Errorf("%+v", f)
			}
			return err
		}},
		{"a first page", func() error {
			page, err := NewFileReader(db).Next(ctx)
			if err == nil && len(page) != 10 {
				err = fmt.Errorf("%d files", len(page))
			}
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.read(); err != nil { // the statements and the driver's own state, once
				t.Fatal(err)
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := tc.read()
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			got := after.TotalAlloc - before.TotalAlloc
			t.Logf("%d bytes allocated", got)
			if most := uint64(40_000); got > most {
				t.Errorf("%d bytes allocated, for %d at most", got, most)
			}
		})
	}
}

// filesOfTwoCopies gives a catalog of that many files, each with a copy on two disks.
func filesOfTwoCopies(t *testing.T, files int) *sql.DB {
	t.Helper()
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "catalog.db")
	if _, err := Create(ctx, file, "p"); err != nil {
		t.Fatal(err)
	}
	db, err := OpenPool(ctx, file, "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	err = inTransaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
			('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online'),
			('u2', 'b', 'ext4', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`); err != nil {
			return err
		}
		for i := range files {
			if _, err := tx.ExecContext(ctx, `INSERT INTO files(id, lpath, size, mtime_ns, blake3, replicas_target, mode, state, original_disk, first_seen_ns, updated_ns)
				VALUES (?, ?, 1, 1, zeroblob(32), 2, 'deferred', 'ok', 'u1', 1, 1)`, i+1, fmt.Appendf(nil, "set/%03d/%d.mkv", i%100, i)); err != nil {
				return err
			}
			for j, disk := range []string{"u1", "u2"} {
				if _, err := tx.ExecContext(ctx, `INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, btime_ns, created_by, first_seen_ns,
					verified_ns, state, mode, uid, gid, verify_began_ns) VALUES (?, ?, ?, 1, 1, 1, 2, 1, ?, 1, 3, 'ok', 420, 1000, 1000, 3)`,
					i+1, disk, fmt.Sprint(1000+i), []string{"user", "atoll"}[j]); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return db
}
