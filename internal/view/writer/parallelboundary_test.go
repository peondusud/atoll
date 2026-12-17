package writer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/layout"
)

// A part takes the room past min_free of its disk, less what the pending copies there still have to write, to the
// byte: a file that fills it exactly gets its part, one a byte longer has it dropped; and once the last part open on a
// disk closes, the next file's part measures the room again (openPart, mirror, closePart; specs.md §21.2;
// conformance/models/README.md, flaw 12).
func TestAPartTakesTheRoomPastMinFreeToTheByte(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pending bool
		size    int
		want    string
	}{
		// t2: 1000 bytes, 400 free, min_free 5 %: 350 past it.
		{"the room exactly", false, 350, "t2:done:planned"},
		{"a byte past the room", false, 351, "t2:undone:undone"},
		// A pending copy of 350 bytes whose part holds 300 there holds 50 of it.
		{"the room a pending copy leaves exactly", true, 300, "t2:done:planned"},
		{"a byte past the room a pending copy leaves", true, 301, "t2:undone:undone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := parallelBench(t, "", 400)
			if tc.pending {
				part := layout.PartName(99)
				tmp := filepath.Join(b.mount["t2"], "Atoll", "tmp")
				if err := os.MkdirAll(tmp, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(tmp, part), []byte(strings.Repeat("x", 300)), 0o600); err != nil {
					t.Fatal(err)
				}
				b.queuePending(part)
			}
			f := b.writeNew("Films/new.mkv", strings.Repeat("n", tc.size))
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			b.w.Wait()
			if got := b.partRows(); len(got) != 1 || got[0] != tc.want {
				t.Errorf("the parts: %v, want %s", got, tc.want)
			}
		})
	}
}

// Once a file's part closed, no part being open on its disk, the next file's part has the room measured again: the
// first's part, handed to the passes whole, holds none of it (closePart).
func TestTheNextPartMeasuresTheRoomAgain(t *testing.T) {
	b := parallelBench(t, "", 400)
	for _, name := range []string{"Films/one.mkv", "Films/two.mkv"} {
		f := b.writeNew(name, strings.Repeat("n", 200))
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		b.w.Wait()
	}
	if got := b.partRows(); len(got) != 2 || got[0] != "t2:done:planned" || got[1] != "t2:done:planned" {
		t.Errorf("the parts: %v, want both done", got)
	}
}

// A replica's target in standby, or no longer online, gets no part: the ordinary job wakes it, or waits for it, when
// its window comes (startPart, writableNow; specs.md §12.3, §21.2).
func TestATargetNotOnlineGetsNoPart(t *testing.T) {
	for _, state := range []string{"standby", "missing"} {
		b := parallelBench(t, "", 400)
		b.exec("UPDATE disks SET state = ? WHERE id = 't2'", state)
		f := b.writeNew("Films/new.mkv", "a new film")
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		b.w.Wait()
		if got := b.partRows(); len(got) != 0 {
			t.Errorf("t2 %s: parts %v", state, got)
		}
	}
}

// A file truncated by its program, through its descriptor, while it is written in parallel has its parts dropped at
// once: it is no new file written once (File.Truncate; specs.md §12.3).
func TestAFileTruncatedThroughItsDescriptorDropsItsParts(t *testing.T) {
	b := parallelBench(t, "", 400)
	f := b.writeNew("Films/new.mkv", "a new film, written once")
	if err := f.Truncate(3); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
		t.Errorf("the parts once it is truncated: %v, want the one dropped at once", got)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
		t.Errorf("the parts: %v, want the one dropped", got)
	}
	if got := b.parts("t2"); len(got) != 0 {
		t.Errorf("t2's tmp/ holds %v", got)
	}
}

// The targets of a new file's parts are planned with the room each disk has now, as the view measures it, not the room
// the catalog last recorded: t2, recorded full, has room now and gets the part; recorded with room, it has none now
// past min_free, and gets none (startParallel; specs.md §14).
func TestTheTargetsOfAPartArePlannedWithTheRoomMeasuredNow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		recorded int64
		now      int64
		want     []string
	}{
		{"recorded full, room now", 10, 400, []string{"t2:done:planned"}},
		{"recorded with room, none now", 1000, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := parallelBench(t, "", tc.now)
			// Recorded with its capacity, as a pass records both, so that min_free takes its 50 bytes from what the
			// catalog says it has free.
			b.exec("UPDATE disks SET capacity_bytes = 1000, free_bytes = ? WHERE id = 't2'", tc.recorded)
			f := b.writeNew("Films/new.mkv", "a new film, written once")
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			b.w.Wait()
			if got := b.partRows(); !slices.Equal(got, tc.want) {
				t.Errorf("the parts: %v, want %v", got, tc.want)
			}
		})
	}
}

// What a part waits to have written counts down as it is written: a file written a few bytes at a time, each write
// taken by its part before the next, never waits past a bound of one write, for the part or for the view, however long
// the file (part.write, mirror; specs.md §14).
func TestWhatAPartWaitsForCountsDownAsItIsWritten(t *testing.T) {
	for _, limit := range []string{"part", "view"} {
		t.Run(limit, func(t *testing.T) {
			b := parallelBench(t, "", 400)
			defer func(part, view int64) { partLimit, viewLimit = part, view }(partLimit, viewLimit)
			if limit == "part" {
				partLimit = 4
			} else {
				viewLimit = 4
			}
			f, _, err := b.w.Create(t.Context(), "Films/new.mkv", 0o644, root)
			if err != nil {
				t.Fatal(err)
			}
			text := "a new film, written four bytes at a time"
			for off := 0; off < len(text); off += 4 {
				if _, err := f.WriteAt([]byte(text[off:min(off+4, len(text))]), int64(off)); err != nil {
					t.Fatal(err)
				}
				for waited := 0; ; waited++ {
					b.w.par.mu.Lock()
					waiting := b.w.par.waiting
					b.w.par.mu.Unlock()
					if waiting <= 0 {
						break
					}
					if waited > 2000 {
						t.Fatalf("the part still waits for %d bytes", waiting)
					}
					time.Sleep(time.Millisecond)
				}
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			b.w.Wait()
			if got := b.partRows(); len(got) != 1 || got[0] != "t2:done:planned" {
				t.Errorf("the parts: %v, want the one done", got)
			}
		})
	}
}

// The room a part takes is less what every pending copy of its disk still has to write there, together: one of 350
// bytes whose part holds 300 there, 50, and one of 20 with no part yet, 20, leave 280 of the 350 past min_free (pendingLeft).
func TestAPartTakesTheRoomEveryPendingCopyLeaves(t *testing.T) {
	for _, tc := range []struct {
		size int
		want string
	}{
		{280, "t2:done:planned"},
		{281, "t2:undone:undone"},
	} {
		b := parallelBench(t, "", 400)
		part := layout.PartName(99)
		tmp := filepath.Join(b.mount["t2"], "Atoll", "tmp")
		if err := os.MkdirAll(tmp, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, part), []byte(strings.Repeat("x", 300)), 0o600); err != nil {
			t.Fatal(err)
		}
		b.queuePending(part)
		b.exec(`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (8, CAST('Films/queued2.mkv' AS BLOB), 20, 9, 1, 'immediate', 'pending', 0, 0)`)
		b.exec(`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, mode, uid, gid, nlink) VALUES (8, 't1', 20, 9, 'user', 0, 'ok', 420, 0, 0, 1)`)
		b.exec(`INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (8, 't2', 'atoll', 0, 'pending')`)
		b.exec(`INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, payload) VALUES ('replicate', 8, 't1', 't2', 'queued', NULL)`)
		f := b.writeNew("Films/new.mkv", strings.Repeat("n", tc.size))
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		b.w.Wait()
		if got := b.partRows(); len(got) != 1 || got[0] != tc.want {
			t.Errorf("%d bytes: the parts: %v, want %s", tc.size, got, tc.want)
		}
	}
}

// A new file closed empty gets its part, empty too: its size is known, 0, and the part holds it (finish); closed, the
// file is no longer counted among those written in parallel (forget).
func TestAnEmptyNewFileGetsItsPart(t *testing.T) {
	b := parallelBench(t, "", 400)
	f, _, err := b.w.Create(t.Context(), "Films/new.mkv", 0o644, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:done:planned" {
		t.Errorf("the parts: %v, want the one done", got)
	}
	b.w.par.mu.Lock()
	left := len(b.w.par.files)
	b.w.par.mu.Unlock()
	if left != 0 {
		t.Errorf("%d files still counted as written in parallel once closed", left)
	}
}

// A part its disk cannot make is dropped, its operations undone, and the file is written as ever (startPart, dropPart).
func TestAPartItsDiskCannotMakeIsDropped(t *testing.T) {
	b := parallelBench(t, "", 400)
	b.machine.setFail(b.mount["t2"], func(call, name string) error {
		if call == "create" && strings.HasSuffix(name, ".part") {
			return syscall.EIO
		}
		return nil
	})
	f := b.writeNew("Films/new.mkv", "a new film, written once")
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
		t.Errorf("the parts: %v, want the one dropped", got)
	}
	if b.on("t1", "Films/new.mkv") != "a new film, written once" {
		t.Errorf("the original holds %q", b.on("t1", "Films/new.mkv"))
	}
}

// A part is dropped by the write that would take what waits to be written past a bound: past the part's, by a first
// write longer than the bound, or by writes that pile up while its disk is slow; past the view's, by writes that pile
// up, though each would fit the part's own bound (mirror).
func TestAPartIsDroppedByTheWriteThatPassesABound(t *testing.T) {
	for _, tc := range []struct {
		name  string
		part  int64
		view  int64
		slow  bool
		write string
	}{
		{"one write past the part's bound", 4, 128 << 20, false, "fives"},
		// Three writes of four bytes: the third takes the eight waiting to 12, past 10.
		{"writes that pile up past the part's", 10, 128 << 20, true, "twelve bytes"},
		{"writes that pile up past the view's", 32 << 20, 10, true, "twelve bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := parallelBench(t, "", 400)
			defer func(part, view int64) { partLimit, viewLimit = part, view }(partLimit, viewLimit)
			partLimit, viewLimit = tc.part, tc.view
			held := make(chan struct{})
			if tc.slow {
				b.machine.setFail(b.mount["t2"], func(call, name string) error {
					if call == "write" && strings.HasSuffix(name, ".part") {
						<-held
					}
					return nil
				})
			}
			f, _, err := b.w.Create(t.Context(), "Films/new.mkv", 0o644, root)
			if err != nil {
				t.Fatal(err)
			}
			if tc.slow {
				for off := 0; off < len(tc.write); off += 4 {
					if _, err := f.WriteAt([]byte(tc.write[off:min(off+4, len(tc.write))]), int64(off)); err != nil {
						t.Fatal(err)
					}
				}
			} else if _, err := f.WriteAt([]byte(tc.write), 0); err != nil {
				t.Fatal(err)
			}
			close(held)
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			b.w.Wait()
			if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
				t.Errorf("the parts: %v, want the one dropped", got)
			}
			if b.on("t1", "Films/new.mkv") != tc.write {
				t.Errorf("the original holds %q", b.on("t1", "Films/new.mkv"))
			}
		})
	}
}

// A write over what a part already took takes no room, and the next write past its end takes only what it adds: a
// file of 350 bytes, the room past min_free exactly, rewritten at its start before its end is written, keeps its part;
// one of 351 has it dropped (mirror).
func TestARewriteTakesNoRoomFromAPart(t *testing.T) {
	for _, tc := range []struct {
		tail int
		want string
	}{
		{50, "t2:done:planned"},
		{51, "t2:undone:undone"},
	} {
		b := parallelBench(t, "", 400)
		f, _, err := b.w.Create(t.Context(), "Films/new.mkv", 0o644, root)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range []struct {
			text string
			off  int64
		}{
			{strings.Repeat("a", 300), 0},
			{"head", 0},
			{strings.Repeat("z", tc.tail), 300},
		} {
			if _, err := f.WriteAt([]byte(w.text), w.off); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		b.w.Wait()
		if got := b.partRows(); len(got) != 1 || got[0] != tc.want {
			t.Errorf("%d bytes past the rewrite: the parts: %v, want %s", tc.tail, got, tc.want)
		}
	}
}
