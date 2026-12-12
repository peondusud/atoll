package watch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
)

// HashKeeper keeps, from one slice of the hashes of new files to the next, the read that passed the end of its slice:
// the copy being read stays open, its hashers as they are, beside the hashes of the copies of its file read before it
// (specs.md §15.13; the maintainer, 2026-12-10). The next slice goes on with it once each of those copies is seen
// unchanged, and reads the file from its start otherwise. Nothing of it is persisted: a daemon that starts again reads
// the file again. Its zero value keeps nothing, and whoever holds one lets go of it with Drop.
type HashKeeper struct {
	kept *keptRead
}

// keptRead is the read of a file's copies a slice left.
type keptRead struct {
	// row is the file as the catalog gave it when its read began, order the disks of its copies in the order they are
	// read, and aside those of them set aside (AsideDisks): the read goes on only for the same.
	row          catalog.FileRow
	order, aside []string
	// done are the copies read to their end, and bad the disks of those a part of which cannot be read, on a disk that
	// confirmed.
	done []keptCopy
	bad  []string
	// cur is the copy the slice ended in.
	cur *copyReading
	// began is the time of the slice the read began in, before any byte of its copies was read: what the catalog
	// records the copies it verifies as read from (racy-conflict, specs.md §16), whatever slice ends the read.
	began int64
}

// keptCopy is a copy read to its end: where it is on its disk, its hashes, and the copy as the end of its read saw it.
type keptCopy struct {
	disk, place string
	file        [integrity.HashSize]byte
	chunks      []byte
	seen        fsx.Stat
}

// copyReading is the read of one copy for its hashes, which a slice may leave and the next go on with: where the copy
// is on its disk, the file open, what it was when its read began, its hashers and how far they are.
type copyReading struct {
	disk, place string
	file        fsx.File
	before      fsx.Stat
	hasher      *integrity.Hasher
	off         int64
}

// sliceEnd is where a slice may leave a file: its time, by the machine's clock, and what keeps the read.
type sliceEnd struct {
	keeper *HashKeeper
	until  int64
	now    func() int64
}

// over says that the slice's time has come.
func (e *sliceEnd) over() bool {
	return e.now() >= e.until
}

// Kept says whether a read waits for the next slice.
func (k *HashKeeper) Kept() bool {
	return k.kept != nil
}

// Drop lets go of the read kept, whose copy it closes: the next slice reads the file from its start.
func (k *HashKeeper) Drop() {
	if k.kept != nil {
		k.kept.close()
		k.kept = nil
	}
}

// HashNew reads the copies of the files that have no hash yet, on the disks that pass their mount check, until
// the time until; it says whether it stopped there with some left, and which files it could not open (specs.md
// §15.13). It walks nothing: a copy that is no longer what its row says is left as it is, for the next pass to look
// at, and so is one on a disk that fails. The slice may end inside a file, the read kept for the next slice, so that
// no slice outlasts its time by the read of a whole file. With startNew false it starts no file, and only goes on
// with the read kept: what a slice past the end of maintenance.window does, of a file whose read began inside.
func (k *HashKeeper) HashNew(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, until int64, startNew bool) (*HashSlice, error) {
	out, err := k.slice(ctx, db, c, m, until, startNew)
	if err != nil {
		// A slice that fails lets go of the read it found, or left: the next reads the file from its start.
		k.Drop()
		return nil, err
	}
	return out, nil
}

func (k *HashKeeper) slice(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, until int64, startNew bool) (*HashSlice, error) {
	w, err := newHashWriter(ctx, db, m, m.Now())
	if err != nil {
		return nil, err
	}
	out, err := hashNew(ctx, db, c, m, until, w, &sliceEnd{keeper: k, until: until, now: m.Now}, startNew)
	if err = w.kept(ctx, err); err != nil {
		return nil, err
	}
	return out, nil
}

// close closes the copy the read was left in, unless a slice took it up.
func (r *keptRead) close() {
	if r.cur != nil {
		// A file only read, whose close failing changes nothing that was read from it.
		_ = r.cur.file.Close()
	}
}

// keep takes what a slice read of a file whose read it leaves in the copy cur, a read that began at began.
func (k *HashKeeper) keep(f *catalog.FileRow, order, aside []string, read []copyHash, bad []*catalog.CopyRow, cur *copyReading, began int64) {
	// One read is kept at a time, and none is when this one comes: a slice takes the one it finds before it reads
	// anything (take), and ends at the first it leaves.
	kept := &keptRead{row: cloneRow(f), order: slices.Clone(order), aside: slices.Clone(aside), cur: cur, began: began}
	for i := range read {
		kept.done = append(kept.done, keptCopy{disk: read[i].cp.Disk, place: read[i].cp.Place(f), file: read[i].file, chunks: read[i].chunks, seen: read[i].seen})
	}
	for _, cp := range bad {
		kept.bad = append(kept.bad, cp.Disk)
	}
	k.kept = kept
}

// cloneRow copies a file's row, which belongs to the page of the catalog it was read in.
func cloneRow(f *catalog.FileRow) catalog.FileRow {
	row := *f
	row.Hash = slices.Clone(f.Hash)
	row.Copies = slices.Clone(f.Copies)
	for i := range row.Copies {
		if old := row.Copies[i].OldPath; old != nil {
			path := *old
			row.Copies[i].OldPath = &path
		}
	}
	return row
}

// take gives the read kept of a file to the slice that goes on with it, and nil when none is, or when it cannot go on: the
// file's row, the order its copies are read in or those set aside are no longer what they were, or a copy read, or
// being read, is not seen as its read left it. The read is let go then, and the file read from its start.
func (k *HashKeeper) take(f *catalog.FileRow, order, aside []string, readers map[string]*diskReader) *keptRead {
	kept := k.kept
	if kept == nil {
		return nil
	}
	k.kept = nil
	if !reflect.DeepEqual(&kept.row, f) || !slices.Equal(kept.order, order) || !slices.Equal(kept.aside, aside) || !kept.unchanged(readers) {
		kept.close()
		return nil
	}
	return kept
}

// unchanged says whether each copy read, and the one being read, is still seen as its read left it: at its place on
// its disk, the same file by its device and its inode, of the same size and times.
func (r *keptRead) unchanged(readers map[string]*diskReader) bool {
	for i := range r.done {
		if !seenAt(readers[r.done[i].disk], r.done[i].place, &r.done[i].seen) {
			return false
		}
	}
	// A copy found unreadable was so on a disk that confirmed: on one that no longer answers, nothing is concluded.
	for _, disk := range r.bad {
		if reader := readers[disk]; reader == nil || reader.failed {
			return false
		}
	}
	// The file at the copy's place is the one held open, by its inode, as its read left it.
	return seenAt(readers[r.cur.disk], r.cur.place, &r.cur.before)
}

// seenAt says whether the file at a place of a disk is the one a read saw, unchanged.
func seenAt(reader *diskReader, place string, seen *fsx.Stat) bool {
	// A reader whose root did not open has failed.
	if reader == nil || reader.failed {
		return false
	}
	file, err := fsx.OpenFileAt(reader.root, place)
	if err != nil {
		return false
	}
	// A file only looked at, whose close failing changes nothing of what the look gave.
	defer func() { _ = file.Close() }()
	now, err := file.Info()
	return err == nil && sameCopy(&now, seen)
}

// sameCopy says whether two looks saw one copy, unchanged: the same file by its device and its inode, of the same
// size, modification time and change time.
func sameCopy(a, b *fsx.Stat) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && sameVersion(a, b)
}

// doneOn gives the hashes kept of the copy of a disk read to its end, and whether there are any.
func (r *keptRead) doneOn(disk string) (keptCopy, bool) {
	for i := range r.done {
		if r.done[i].disk == disk {
			return r.done[i], true
		}
	}
	return keptCopy{}, false
}

// hashOn reads a copy on from where its reader is, into its hashers, a megabyte at a time as integrity.HashReader
// does, to its end, or to the end of the slice once a read is past it, which it says: a slice reads something of the
// file it goes on with, however late it comes to it.
func hashOn(ctx context.Context, source *copyReader, h *integrity.Hasher, end *sliceEnd) (bool, error) {
	buffer := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf("integrity: %w", err)
		}
		n, err := source.Read(buffer)
		if n > 0 {
			if _, werr := h.Write(buffer[:n]); werr != nil {
				return false, fmt.Errorf("hash: %w", werr)
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return false, nil
		case err != nil:
			return false, fmt.Errorf("integrity: %w", err)
		case end != nil && end.over():
			return true, nil
		}
	}
}
