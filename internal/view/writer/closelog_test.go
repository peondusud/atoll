package writer

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// lockedBuffer is a buffer the writer's log writes to from its goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p) //nolint:wrapcheck // a test double
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// A file let go of on a disk found lost says so in the log, and says that its descriptor did not close cleanly only
// when it did not (File.letGo).
func TestAFileLetGoOfSaysSoInTheLog(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fails bool
	}{
		{"its descriptor closed cleanly", false},
		{"its descriptor did not close cleanly", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			var logged lockedBuffer
			b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
			f, err := b.w.Open(t.Context(), "Films/a.mkv", b.lookup("Films/a.mkv"), root)
			if err != nil {
				t.Fatal(err)
			}
			if tc.fails {
				b.machine.setFail(b.mount[f.OnDisk()], func(call, _ string) error {
					if call == "fileclose" {
						return syscall.EIO
					}
					return nil
				})
			}
			b.w.LetGo(f.OnDisk())
			b.w.Wait()
			text := logged.String()
			if !strings.Contains(text, "the view let go of a file open to write on a disk lost") {
				t.Errorf("the log says nothing of the file let go of:\n%s", text)
			}
			if got := strings.Contains(text, "a file the view let go of did not close cleanly"); got != tc.fails {
				t.Errorf("the log says the descriptor did not close cleanly: %v, want %v:\n%s", got, tc.fails, text)
			}
			_ = f.Close()
		})
	}
}

// A file Create made with view.move_on_enospc, which a write that runs out of space may move, is forgotten once
// closed: the writer holds no file its program closed (closed).
func TestANewFileClosedIsForgotten(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.w.mu.Lock()
	held := len(b.w.writing)
	b.w.mu.Unlock()
	if held != 1 {
		t.Fatalf("the writer holds %d new files open", held)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	b.w.mu.Lock()
	left := len(b.w.writing)
	b.w.mu.Unlock()
	if left != 0 {
		t.Errorf("the writer holds %d new files once closed", left)
	}
}

// A new file whose size cannot be told as it is closed has its part dropped, though the part holds what was written:
// nothing says it holds the original whole (Close, finish).
func TestAPartIsDroppedWhenTheOriginalsSizeCannotBeTold(t *testing.T) {
	b := parallelBench(t, "", 400)
	var logged lockedBuffer
	b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
	f := b.writeNew("Films/new.mkv", "n")
	b.machine.setFail(b.mount["t1"], func(call, _ string) error {
		if call == "fileinfo" {
			return syscall.EIO
		}
		return nil
	})
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.machine.setFail(b.mount["t1"], nil)
	b.w.Wait()
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
		t.Errorf("the parts: %v, want the one dropped", got)
	}
	// Dropped for the size it could not tell, not for a seal against no size.
	if text := logged.String(); !strings.Contains(text, "the original's size cannot be told") {
		t.Errorf("the log gives no such reason:\n%s", text)
	}
}
