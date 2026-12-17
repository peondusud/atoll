package writer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
