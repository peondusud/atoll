package ops

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/watch"
)

// A chunk repair's look right before it writes, how it ends when someone else wrote into its copy, and its reprise once
// a chunk of the copy cannot be read (specs.md §16.1, invariant 4).

// rotted makes the copy at Films/a of a pool, whose good bytes a full scan hashed, hold bad instead, its modification
// time kept and its row's change time following, as a rot leaves it; then journals a repair of the chunks at indexes
// badChunks. It gives the operation and the copy's row.
func (p *pool) rotted(bad []byte, badChunks []int64) (*Op, *catalog.KnownCopy) {
	p.t.Helper()
	if _, err := watch.Scan(p.t.Context(), p.db, p.config, p.machine, watch.Options{Full: true}); err != nil {
		p.t.Fatal(err)
	}
	full := filepath.Join(p.mount, "media", "Films", "a")
	at := mtimeAt(p.t, full)
	writeInPlace(p.t, full, string(bad))
	setMtimeAt(p.t, full, at)
	if _, err := p.db.ExecContext(p.t.Context(), "UPDATE copies SET ctime_ns = ?", TimeOf(statAt(p.t, p.mount, "media/Films/a").Ctime).Int64); err != nil {
		p.t.Fatal(err)
	}
	row := p.copyRow("Films/a")
	op, err := catalog.BeginRepair(p.t.Context(), p.db, &catalog.RepairStart{Disk: "t1", Path: "Films/a", FileKey: row.FileKey.String, Bad: badChunks,
		Size: int64(len(bad)), MtimeNS: row.MtimeNS.Int64, NowNS: repriseNow, ExpiresNS: AddRetention(repriseNow, retention)})
	if err != nil {
		p.t.Fatal(err)
	}
	return op, row
}

// stopped says why the repair-stopped event of an operation says it stopped, "" for none.
func (p *pool) stopped(op *Op) string {
	p.t.Helper()
	var reason string
	err := p.db.QueryRowContext(p.t.Context(), "SELECT json_extract(data, '$.reason') FROM events WHERE kind = ? AND json_extract(data, '$.op') = ?",
		catalog.EventRepairStopped, op.ID).Scan(&reason)
	if err != nil {
		return ""
	}
	return reason
}

// The look at a bad chunk right before the repair writes it: still the bytes whose hash it found, or, for a chunk it
// could not read, a read that still fails; anything else is someone's write, and a read that fails where bytes were
// found is said. The chunk is read from its own offset, past the first.
func TestChunkStill(t *testing.T) {
	mount := newMount(t)
	data := append(bytes.Repeat([]byte("a"), integrity.ChunkSize), "xyz"...)
	put(t, mount, "media/Films/a", string(data))
	row := rowAt(t, mount, "Films/a")
	d := openAt(t, mount, nil)
	f, _, err := d.OpenRepair(row)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	found := integrity.ChunkSum([]byte("xyz"))
	other := integrity.ChunkSum([]byte("xyw"))
	for _, tc := range []struct {
		name  string
		file  fsx.WritableFile
		found *[integrity.HashSize]byte
		still bool
		err   error
	}{
		{"its bytes", f, &found, true, nil},
		{"other bytes", f, &other, false, nil},
		{"short, at its end", &shortBack{WritableFile: f, err: io.EOF}, &found, false, nil},
		{"short, nothing said", &shortBack{WritableFile: f}, &found, false, nil},
		{"short, a read that fails", &shortBack{WritableFile: f, err: syscall.EIO}, &found, false, syscall.EIO},
		{"unreadable, read whole now", f, nil, false, nil},
		{"unreadable, at its end now", &shortBack{WritableFile: f, err: io.EOF}, nil, false, nil},
		{"unreadable, short with nothing said", &shortBack{WritableFile: f}, nil, false, nil},
		{"unreadable still", &shortBack{WritableFile: f, err: syscall.EIO}, nil, true, nil},
	} {
		still, err := d.ChunkStill(tc.file, 1, make([]byte, 3), tc.found)
		if still != tc.still || !errors.Is(err, tc.err) || (tc.err == nil) != (err == nil) {
			t.Errorf("%s: %v, %v", tc.name, still, err)
		}
	}
}

// A repair whose look found someone else's write in its copy leaves it: nothing written, its row as it was, and the
// operation done when a chunk reached the trash, which keeps it, the entry the size of what was saved, and undone when
// none did, its entry gone; the event says it stopped for a change (specs.md §16.1).
func TestARepairLeftForAChange(t *testing.T) {
	// A copy of two chunks, both rotted.
	good, bad := bytes.Repeat([]byte("f"), integrity.ChunkSize+3), bytes.Repeat([]byte("b"), integrity.ChunkSize+3)
	chunks := [][]byte{bad[:integrity.ChunkSize], bad[integrity.ChunkSize:]}
	for saved := range len(chunks) + 1 {
		p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", string(good)) })
		op, row := p.rotted(bad, []int64{0, 1})
		d := p.disk(nil)
		st := statAt(t, p.mount, "media/Films/a")
		size := 0
		for i, chunk := range chunks[:saved] {
			if err := d.SaveChunk(op, int64(i), chunk, &st); err != nil {
				t.Fatal(err)
			}
			size += len(chunk)
		}
		if err := d.LeaveRepair(t.Context(), p.db, op, repriseNow); err != nil {
			t.Fatal(err)
		}
		state, entries := "undone", 0
		if saved > 0 {
			state, entries = "done", 1
		}
		if p.opState(op.ID) != state || p.stopped(op) != stoppedByChange || p.count("SELECT count(*) FROM trash WHERE op_id = ?", op.ID) != entries ||
			saved > 0 && p.count("SELECT size FROM trash WHERE op_id = ?", op.ID) != size {
			t.Errorf("%d saved: the operation %s, stopped for %q, %d entries", saved, p.opState(op.ID), p.stopped(op), p.count("SELECT count(*) FROM trash"))
		}
		if !holding(p.mount, "media/Films/a", string(bad)) || p.recorded("Films/a", "ctime_ns") != row.CtimeNS.Int64 {
			t.Errorf("%d saved: the copy or its row changed", saved)
		}
	}
}

// The reprise of a repair whose copy has a chunk that cannot be read: a bad chunk saved as nothing, as the repair could
// not read it, holds what was saved of it while it still cannot be read, and the repair ends with nothing written;
// any other chunk that cannot be read leaves the repair planned, for the caller to confirm the disk, and once it
// confirms, the chunk's fault, the repair is resolved from what the copy holds: a bad chunk with nothing saved as the
// repair found it, nothing written, and a chunk not found bad as someone else's change (specs.md §16.1, invariant 4;
// flaw 34 of the TLA+ models).
func TestTheRepriseOfARepairWithAChunkThatCannotBeRead(t *testing.T) {
	small := func(mount string) { put(t, mount, "media/Films/a", "film") }
	// reads fails the reads of the copy from the one at a position on, 1 for every one.
	reads := func(from int) func(call, name string) error {
		n := 0
		return func(call, name string) error {
			if call == "readback" && name == "a" {
				if n++; n >= from {
					return syscall.EIO
				}
			}
			return nil
		}
	}
	reprise := func(p *pool, fail func(call, name string) error) (*Recovered, error) {
		planned, err := catalog.PlannedOps(t.Context(), p.db)
		if err != nil {
			t.Fatal(err)
		}
		return p.disk(fail).Recover(t.Context(), p.db, planned, repriseNow, retention)
	}
	t.Run("a bad chunk saved as nothing, still unreadable", func(t *testing.T) {
		p := newPool(t, small)
		op, _ := p.rotted([]byte("fi1m"), []int64{0})
		st := statAt(t, p.mount, "media/Films/a")
		d := p.disk(nil)
		if err := d.SaveChunk(op, 0, nil, &st); err != nil {
			t.Fatal(err)
		}
		out, err := reprise(p, reads(1))
		if err != nil || len(out.Unreadable) != 0 || p.opState(op.ID) != "done" || p.stopped(op) != stoppedByReprise || !holding(p.mount, "media/Films/a", "fi1m") {
			t.Errorf("%v, %d unreadable, the operation %s, stopped for %q", err, len(out.Unreadable), p.opState(op.ID), p.stopped(op))
		}
	})
	for _, tc := range []struct {
		name    string
		prepare func(mount string)
		// good and bad are what the copy held, then holds; reads the read of the copy from which each fails.
		good, bad []byte
		from      int
		// state and why are how the repair ends once the disk confirms.
		state, why string
	}{
		{"a bad chunk, nothing saved", small, []byte("film"), []byte("fi1m"), 1, "undone", stoppedByReprise},
		{"a chunk not found bad", nil, bytes.Repeat([]byte("f"), integrity.ChunkSize+3), append(bytes.Repeat([]byte("b"), integrity.ChunkSize), "fff"...),
			2, "undone", stoppedByChange},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", string(tc.good)) })
			op, _ := p.rotted(tc.bad, []int64{0})
			out, err := reprise(p, reads(tc.from))
			if err != nil || len(out.Unreadable) != 1 || out.Unreadable[0].Op.ID != op.ID || !errors.Is(out.Unreadable[0].Err, ErrChunkUnreadable) ||
				p.opState(op.ID) != "planned" {
				t.Fatalf("%v, %+v, the operation %s", err, out.Unreadable, p.opState(op.ID))
			}
			finished, err := p.disk(reads(tc.from)).ResolveRepairConfirmed(t.Context(), p.db, op, repriseNow, "", false)
			if err != nil || finished || p.opState(op.ID) != tc.state || p.stopped(op) != tc.why || !holding(p.mount, "media/Films/a", string(tc.bad)) {
				t.Errorf("%v, finished %v, the operation %s, stopped for %q", err, finished, p.opState(op.ID), p.stopped(op))
			}
		})
	}
}

// A repair resolved at once, as its reprise would, after it stopped: the event says why the caller gives, and a run
// that wrote to the copy itself takes a change time that moved for its own doing, so that a write that left what was
// there still has the time set back and the row take the change time; a reprise, which never knows, reads that change
// time as someone else's. A copy whose chunk hashes are unknown stops it, as nothing tells a chunk's bytes then (specs.md
// §16.1).
func TestARepairResolvedAtOnce(t *testing.T) {
	good, bad := []byte("film"), []byte("fi1m")
	// begun is a repair of Films/a that saved its bad chunk, then wrote it again with the bad bytes it held: a write
	// that left what was there, which moved the copy's modification time, and its change time, which its row is made to
	// say a second before, whatever the clock's grain. It gives the change time the row says then.
	begun := func(t *testing.T) (*pool, *Op, *catalog.KnownCopy, int64) {
		p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", string(good)) })
		op, row := p.rotted(bad, []int64{0})
		d := p.disk(nil)
		f, st, err := d.OpenRepair(row)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := d.SaveChunk(op, 0, bad, &st); err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt(bad, 0); err != nil {
			t.Fatal(err)
		}
		ctime := TimeOf(statAt(t, p.mount, "media/Films/a").Ctime).Int64 - int64(1e9)
		if _, err := p.db.ExecContext(t.Context(), "UPDATE copies SET ctime_ns = ?", ctime); err != nil {
			t.Fatal(err)
		}
		return p, op, row, ctime
	}
	t.Run("the run that wrote", func(t *testing.T) {
		p, op, row, _ := begun(t)
		finished, err := p.disk(nil).ResolveRepair(t.Context(), p.db, op, repriseNow, "interrupted", true)
		st := statAt(t, p.mount, "media/Films/a")
		if err != nil || finished || p.opState(op.ID) != "done" || p.stopped(op) != "interrupted" {
			t.Fatalf("%v, finished %v, the operation %s, stopped for %q", err, finished, p.opState(op.ID), p.stopped(op))
		}
		if mtime := TimeOf(st.Mtime).Int64; mtime != row.MtimeNS.Int64 || p.recorded("Films/a", "ctime_ns") != TimeOf(st.Ctime).Int64 {
			t.Errorf("the copy's time %d, its row's %d; the row's change time %d, the copy's %d", mtime, row.MtimeNS.Int64, p.recorded("Films/a", "ctime_ns"),
				TimeOf(st.Ctime).Int64)
		}
	})
	// A chunk the run saved that holds neither what its hash says nor what was saved of it, in as many bytes, is
	// someone else's write, to the run that wrote too: its own doing is a chunk that holds what it found, and no other.
	t.Run("the run that wrote, its chunk written by someone else since", func(t *testing.T) {
		p, op, _, ctime := begun(t)
		writeInPlace(t, filepath.Join(p.mount, "media", "Films", "a"), "f1lm")
		before := statAt(t, p.mount, "media/Films/a")
		finished, err := p.disk(nil).ResolveRepair(t.Context(), p.db, op, repriseNow, "", true)
		if err != nil || finished || p.opState(op.ID) != "done" || p.stopped(op) != stoppedByChange {
			t.Fatalf("%v, finished %v, the operation %s, stopped for %q", err, finished, p.opState(op.ID), p.stopped(op))
		}
		if st := statAt(t, p.mount, "media/Films/a"); st.Mtime != before.Mtime || p.recorded("Films/a", "ctime_ns") != ctime ||
			!holding(p.mount, "media/Films/a", "f1lm") {
			t.Error("the copy's time was set back, its row changed, or its bytes did")
		}
	})
	t.Run("a reprise", func(t *testing.T) {
		p, op, _, ctime := begun(t)
		before := statAt(t, p.mount, "media/Films/a")
		finished, err := p.disk(nil).ResolveRepair(t.Context(), p.db, op, repriseNow, "", false)
		if err != nil || finished || p.opState(op.ID) != "done" || p.stopped(op) != stoppedByChange {
			t.Fatalf("%v, finished %v, the operation %s, stopped for %q", err, finished, p.opState(op.ID), p.stopped(op))
		}
		if st := statAt(t, p.mount, "media/Films/a"); st.Mtime != before.Mtime || p.recorded("Films/a", "ctime_ns") != ctime {
			t.Error("the copy's time was set back, or its row changed")
		}
	})
	t.Run("no chunk hashes", func(t *testing.T) {
		p, op, _, _ := begun(t)
		if _, err := p.db.ExecContext(t.Context(), "DELETE FROM file_chunks"); err != nil {
			t.Fatal(err)
		}
		finished, err := p.disk(nil).ResolveRepair(t.Context(), p.db, op, repriseNow, "", true)
		if err != nil || finished || p.opState(op.ID) != "done" || p.stopped(op) != stoppedByChange {
			t.Errorf("%v, finished %v, the operation %s, stopped for %q", err, finished, p.opState(op.ID), p.stopped(op))
		}
	})
	t.Run("its copy gone from its name", func(t *testing.T) {
		p, op, _, _ := begun(t)
		if err := os.Rename(filepath.Join(p.mount, "media", "Films", "a"), filepath.Join(p.mount, "media", "Films", "b")); err != nil {
			t.Fatal(err)
		}
		finished, err := p.disk(nil).ResolveRepair(t.Context(), p.db, op, repriseNow, "", true)
		if err != nil || finished || p.opState(op.ID) != "done" || p.stopped(op) != stoppedByChange {
			t.Errorf("%v, finished %v, the operation %s, stopped for %q", err, finished, p.opState(op.ID), p.stopped(op))
		}
	})
	// Its entry in the trash is what every chunk saved holds together.
	t.Run("two chunks saved, then edited to another size", func(t *testing.T) {
		bad := bytes.Repeat([]byte("b"), integrity.ChunkSize+3)
		p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", string(bytes.Repeat([]byte("f"), len(bad)))) })
		op, _ := p.rotted(bad, []int64{0, 1})
		d := p.disk(nil)
		st := statAt(t, p.mount, "media/Films/a")
		for i, chunk := range [][]byte{bad[:integrity.ChunkSize], bad[integrity.ChunkSize:]} {
			if err := d.SaveChunk(op, int64(i), chunk, &st); err != nil {
				t.Fatal(err)
			}
		}
		writeInPlace(t, filepath.Join(p.mount, "media", "Films", "a"), "edited")
		finished, err := d.ResolveRepair(t.Context(), p.db, op, repriseNow, "", false)
		if err != nil || finished || p.opState(op.ID) != "done" || p.stopped(op) != stoppedByChange ||
			p.count("SELECT size FROM trash WHERE op_id = ?", op.ID) != len(bad) {
			t.Errorf("%v, finished %v, the operation %s, stopped for %q, the entry of %d bytes", err, finished, p.opState(op.ID), p.stopped(op),
				p.count("SELECT size FROM trash WHERE op_id = ?", op.ID))
		}
	})
	// A repair journaled without what it found and the time to set back, as an earlier version journaled one, says
	// nothing of the copy: one that holds what its hashes say again, someone's write, is left as it is, never finished
	// with a time set back to nothing.
	t.Run("its event without the time to set back", func(t *testing.T) {
		p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", string(good)) })
		op, _ := p.rotted(bad, []int64{0})
		writeInPlace(t, filepath.Join(p.mount, "media", "Films", "a"), string(good))
		if _, err := p.db.ExecContext(t.Context(), "UPDATE events SET data = json_remove(data, '$.mtime_ns') WHERE kind = ?", catalog.EventRepair); err != nil {
			t.Fatal(err)
		}
		written := statAt(t, p.mount, "media/Films/a").Mtime
		finished, err := p.disk(nil).ResolveRepair(t.Context(), p.db, op, repriseNow, "", false)
		if err != nil || finished || p.opState(op.ID) != "undone" || p.stopped(op) != stoppedByChange || statAt(t, p.mount, "media/Films/a").Mtime != written {
			t.Errorf("%v, finished %v, the operation %s, stopped for %q", err, finished, p.opState(op.ID), p.stopped(op))
		}
	})
}

// A repair whose writes were all done finishes at its reprise, each chunk read from its own offset and counted from the
// copy's size: a copy exactly one chunk long, and one of two whose chunks hold different bytes, the first rotted, the
// second as its hash says (specs.md §16.1).
func TestARepairWhoseWritesWereAllDoneFinishes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		good, bad []byte
	}{
		{"one chunk exactly", bytes.Repeat([]byte("a"), integrity.ChunkSize), bytes.Repeat([]byte("b"), integrity.ChunkSize)},
		{"two chunks", append(bytes.Repeat([]byte("a"), integrity.ChunkSize), "xyz"...), append(bytes.Repeat([]byte("b"), integrity.ChunkSize), "xyz"...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", string(tc.good)) })
			op, row := p.rotted(tc.bad, []int64{0})
			d := p.disk(nil)
			f, st, err := d.OpenRepair(row)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.SaveChunk(op, 0, tc.bad[:integrity.ChunkSize], &st); err != nil {
				t.Fatal(err)
			}
			sum := integrity.ChunkSum(tc.good[:integrity.ChunkSize])
			if _, err := d.WriteChunk(f, 0, tc.good[:integrity.ChunkSize], sum[:]); err != nil {
				t.Fatal(err)
			}
			_ = f.Close()
			finished, err := p.disk(nil).ResolveRepair(t.Context(), p.db, op, repriseNow, "", false)
			if err != nil || !finished || p.opState(op.ID) != "done" || !holding(p.mount, "media/Films/a", string(tc.good)) {
				t.Errorf("%v, finished %v, the operation %s", err, finished, p.opState(op.ID))
			}
			if got := TimeOf(statAt(t, p.mount, "media/Films/a").Mtime).Int64; got != row.MtimeNS.Int64 {
				t.Errorf("the copy's time %d, its row's %d", got, row.MtimeNS.Int64)
			}
		})
	}
}

// twoChunks are a copy of two chunks that hold different bytes, as it was and once its first chunk rotted.
var twoChunks = struct{ good, bad []byte }{
	append(bytes.Repeat([]byte("a"), integrity.ChunkSize), "xyz"...),
	append(bytes.Repeat([]byte("b"), integrity.ChunkSize), "xyz"...),
}

// firstReadFails fails the first read of the copy at Films/a, its first chunk, and lets the others through.
func firstReadFails() func(call, name string) error {
	failed := false
	return func(call, name string) error {
		if call == "readback" && name == "a" && !failed {
			failed = true
			return syscall.EIO
		}
		return nil
	}
}

// The reprise reads every chunk of a copy past one that cannot be read, which says nothing of the others: a bad chunk
// saved as nothing still unreadable, the second chunk as its hash says, and the repair ends with nothing written; so
// once the disk confirms, for a bad chunk with nothing saved (specs.md §16.1, invariant 4).
func TestTheRepriseReadsPastAChunkThatCannotBeRead(t *testing.T) {
	for _, saved := range []bool{true, false} {
		p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", string(twoChunks.good)) })
		op, _ := p.rotted(twoChunks.bad, []int64{0})
		if saved {
			st := statAt(t, p.mount, "media/Films/a")
			if err := p.disk(nil).SaveChunk(op, 0, nil, &st); err != nil {
				t.Fatal(err)
			}
		}
		planned, err := catalog.PlannedOps(t.Context(), p.db)
		if err != nil {
			t.Fatal(err)
		}
		out, err := p.disk(firstReadFails()).Recover(t.Context(), p.db, planned, repriseNow, retention)
		if err != nil || len(out.Unreadable) != map[bool]int{true: 0, false: 1}[saved] {
			t.Fatalf("saved %v: %v, %+v", saved, err, out.Unreadable)
		}
		if !saved {
			if _, err := p.disk(firstReadFails()).ResolveRepairConfirmed(t.Context(), p.db, op, repriseNow, "", false); err != nil {
				t.Fatal(err)
			}
		}
		if state := map[bool]string{true: "done", false: "undone"}[saved]; p.opState(op.ID) != state || p.stopped(op) != stoppedByReprise ||
			!holding(p.mount, "media/Films/a", string(twoChunks.bad)) {
			t.Errorf("saved %v: the operation %s, stopped for %q", saved, p.opState(op.ID), p.stopped(op))
		}
	}
}

// A reprise goes on past a repair it cannot read a chunk of, which waits for its disk to be confirmed: the operations
// after it are resolved all the same (specs.md §16.1, §17.2).
func TestARepriseGoesPastARepairItCannotRead(t *testing.T) {
	p := newPool(t, func(mount string) {
		put(t, mount, "media/Films/a", "film")
		put(t, mount, "media/Films/b", "another")
	})
	repair, _ := p.rotted([]byte("fi1m"), []int64{0})
	trash := p.beginTrash("Films/b", p.copyRow("Films/b"))
	out, err := p.disk(func(call, name string) error {
		if call == "readback" && name == "a" {
			return syscall.EIO
		}
		return nil
	}).Recover(t.Context(), p.db, []Op{*repair, *trash}, repriseNow, retention)
	if err != nil || len(out.Unreadable) != 1 || p.opState(repair.ID) != "planned" || p.opState(trash.ID) != "undone" {
		t.Errorf("%v, %d unreadable, the repair %s, the move %s", err, len(out.Unreadable), p.opState(repair.ID), p.opState(trash.ID))
	}
}

// To the run that wrote to a copy, a change time that moved is its own doing, but a chunk it did not find bad that
// changed is someone else's write all the same: the copy is left as it is, its time not set back (specs.md §16.1).
func TestARepairThatWroteLeavesAnotherChunkChanged(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", string(twoChunks.good)) })
	op, row := p.rotted(twoChunks.bad, []int64{0})
	d := p.disk(nil)
	f, st, err := d.OpenRepair(row)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SaveChunk(op, 0, twoChunks.bad[:integrity.ChunkSize], &st); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("xyw"), integrity.ChunkSize); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	before := statAt(t, p.mount, "media/Films/a").Mtime
	finished, err := d.ResolveRepair(t.Context(), p.db, op, repriseNow, "", true)
	if err != nil || finished || p.opState(op.ID) != "done" || p.stopped(op) != stoppedByChange || statAt(t, p.mount, "media/Films/a").Mtime != before {
		t.Errorf("%v, finished %v, the operation %s, stopped for %q", err, finished, p.opState(op.ID), p.stopped(op))
	}
}
