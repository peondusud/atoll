package fusefs

import (
	"io"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/view/writer"
)

// shortRead is a file being written whose read gives the bytes of data from the offset, then err: a disk that fails
// partway through a read, or the end of the file.
type shortRead struct {
	fsx.WritableFile
	data string
	err  error
}

func (s shortRead) ReadAt(p []byte, off int64) (int, error) {
	return copy(p, s.data[off:]), s.err
}

// A read of a file being written gives the bytes it got before its disk failed it, as Linux gives a short read, and
// the failure alone when it got none; the end of the file is no failure (specs.md §21.2).
func TestAReadOfAFileBeingWrittenGivesWhatItGot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		data   string
		err    error
		want   string
		failed bool
	}{
		{"bytes, then a failure", "abc", syscall.EIO, "abc", false},
		{"a failure alone", "", syscall.EIO, "", true},
		{"bytes, then the end", "ab", io.EOF, "ab", false},
	} {
		f := &wfile{f: &writer.File{WritableFile: shortRead{data: tc.data, err: tc.err}, Disk: "t1", Path: "Films/a.mkv"}}
		res, errno := f.Read(t.Context(), make([]byte, 8), 0)
		if (errno != 0) != tc.failed {
			t.Errorf("%s: errno %v", tc.name, errno)
			continue
		}
		if errno != 0 {
			continue
		}
		got, status := res.Bytes(nil)
		if !status.Ok() || string(got) != tc.want {
			t.Errorf("%s: read %q, %v", tc.name, got, status)
		}
	}
}
