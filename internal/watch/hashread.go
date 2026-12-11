package watch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
)

// What reading a copy for its hashes gave (beginCopy, goOn).
const (
	// copyNothing is no hash to use, and nothing to say of the copy: its name, its disk or a change says why.
	copyNothing = iota
	// copyRead is its hashes.
	copyRead
	// copyUnreadable is a copy a part of which cannot be read, on a disk that confirms.
	copyUnreadable
	// copyPaused is a copy whose read the end of a slice left, open, for the next slice to go on with.
	copyPaused
)

// What a part of a copy that could not be read is (unread).
const (
	// partRead is a part that was read.
	partRead = iota
	// partLost is its disk's fault: the disk stops.
	partLost
	// partAgain is a part to read once more, past the cache.
	partAgain
	// partMoved is a part of a copy that changed since its read began.
	partMoved
	// partBad is the copy's fault: read twice, on a disk that confirmed each time.
	partBad
)

// confirms says whether the disk still answers as the one the reader reads, after a read that failed: its mount check
// and the read of its head past the cache pass (specs.md §10), and the path of its root still leads to the folder the
// reader holds, on its mount and its device, as a session's handle is verified. A mount put back at the same path
// passes the check while every read through a handle of the mount it replaces fails: that is the disk's fault, never
// its files'. It keeps how finely the disk holds a time, as the head read then says.
func (r *diskReader) confirms() bool {
	if r.disk == nil || r.machine == nil || r.root == nil {
		return false
	}
	verdict := disks.Confirm(r.machine, r.disk)
	if verdict.State == disks.Missing {
		return false
	}
	held, err := r.root.Info()
	if err != nil {
		return false
	}
	now, err := r.machine.OpenRoot(r.disk.Mount, r.disk.Root)
	if err != nil {
		return false
	}
	// A folder only looked at, whose close failing changes nothing of what the look gave.
	defer func() { _ = now.Close() }()
	at, err := now.Info()
	if err != nil || at.MountID != held.MountID || at.Dev != held.Dev || at.Ino != held.Ino {
		return false
	}
	r.precision = verdict.TimePrecisionNS
	return true
}

// unread says what a part of a copy that cannot be read is, at its first read and at the one after (try 1): its
// disk's fault unless the disk confirms right after (invariant 4); then a part to read once more, past the cache,
// while the copy is still what it was when its read began, as a cable or a controller fails a read once; and the
// copy's own fault when that read fails too, on a disk that confirms again (specs.md §15.10, §16). An error that is
// no I/O error, a look at the file that fails and a cache that cannot be dropped stop the disk, as they did.
func (r *diskReader) unread(file fsx.File, before *fsx.Stat, path string, try int, cause error) int {
	switch {
	case !fsx.IsDiskLost(cause) || !r.confirms():
		return partLost
	case try > 0:
		return partBad
	}
	now, err := file.Info()
	switch {
	case err != nil:
		return partLost
	case !sameVersion(before, &now):
		return partMoved
	}
	if err := file.DropCache(); err != nil {
		return partLost
	}
	slog.Warn("a part of a copy cannot be read: it is read once more, past the cache", "disk", r.report.ID, "path", path, "error", cause)
	return partAgain
}

// copyReader reads a copy from its start, as HashReader asks, by position: a part that cannot be read is asked of
// its reader, and read once more where that says so.
type copyReader struct {
	reader *diskReader
	file   fsx.File
	before *fsx.Stat
	path   string
	off    int64
	// unread says what the part Read gave an error for is.
	unread int
}

func (r *copyReader) Read(p []byte) (int, error) {
	n, err := r.file.ReadAt(p, r.off)
	for try := 0; err != nil && !errors.Is(err, io.EOF); try++ {
		if r.unread = r.reader.unread(r.file, r.before, r.path, try, err); r.unread != partAgain {
			return 0, err //nolint:wrapcheck // the caller says which disk and which copy
		}
		n, err = r.file.ReadAt(p, r.off)
	}
	r.unread = partRead
	r.off += int64(n)
	return n, err //nolint:wrapcheck // io.EOF, as a reader gives it
}

// unreadable records a copy a part of which cannot be read on a disk that confirms, as the scrub records one that
// does not hold its file's content (specs.md §16; the maintainer, 2026-12-09). The copy of a file that has no hash yet
// is corrupt, as nothing but that read says what it holds (the maintainer, 2026-12-10): its event first, and a last
// copy stays where it is. The copy of a file that has one is corrupt when a read verified it and its times tell every
// change since that read began, on a disk that holds a time to precisionNS; otherwise nothing tells rot from another
// version of the file, and the file is a conflict, every version kept, which write takes.
func (w *hashWriter) unreadable(ctx context.Context, f *catalog.FileRow, cp *catalog.CopyRow, precisionNS int64, write *catalog.HashWrite) error {
	w.found = true
	place := cp.Place(f)
	if f.Hash != nil && integrity.ScrubMismatch(cp.VerifiedNS.Valid, beganOf(cp.VerifyBeganNS), cp.CtimeNS.Int64, precisionNS) == integrity.MismatchConflict {
		slog.Warn("a copy that cannot be read, which nothing tells from another version of its file: a conflict", "disk", cp.Disk, "path", place,
			"verified", cp.VerifiedNS.Valid, "verify_began_ns", beganOf(cp.VerifyBeganNS), "ctime_ns", cp.CtimeNS.Int64, "time_precision_ns", precisionNS)
		write.Conflict = true
		return nil
	}
	slog.Warn("a copy that cannot be read is corrupt", "disk", cp.Disk, "path", place)
	if err := catalog.MarkCopyCorrupt(ctx, w.db, f.ID, cp.Disk, place, w.machine.Now()); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	return nil
}

// beganOf gives when the read that last verified a copy began, nil for a row that does not say (specs.md §9).
func beganOf(began sql.NullInt64) *int64 {
	if !began.Valid {
		return nil
	}
	return &began.Int64
}
