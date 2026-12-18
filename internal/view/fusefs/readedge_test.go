package fusefs

import (
	"syscall"
	"testing"

	"github.com/hanwen/go-fuse/v2/fs"
)

// A read of a copy into room just what is left of it gives those bytes and no error; once the file is let go, a read
// answers EIO, never bytes.
func TestAReadOfACopyAnswersAsItsReadDoes(t *testing.T) {
	b := newBench(t, false)
	fh, _, errno := b.node("Films/a.mkv").Open(as(t), syscall.O_RDONLY)
	if errno != 0 {
		t.Fatalf("open: %v", errno)
	}
	r := fh.(fs.FileReader)
	buf := make([]byte, 5)
	result, errno := r.Read(as(t), buf, 2)
	if errno != 0 {
		t.Fatalf("a read of what is left: %v", errno)
	}
	if data, _ := result.Bytes(buf); string(data) != "om t2" {
		t.Errorf("a read of what is left gives %q", data)
	}
	if errno := fh.(fs.FileReleaser).Release(as(t)); errno != 0 {
		t.Fatalf("release: %v", errno)
	}
	if _, errno := r.Read(as(t), buf, 0); errno != syscall.EIO {
		t.Errorf("a read once let go: %v", errno)
	}
}
