package ops

import (
	"errors"
	"fmt"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

type heldFile struct {
	fsx.WritableFile
	did   []string
	fail  string
	looks int
}

func (f *heldFile) do(act string) error {
	f.did = append(f.did, act)
	if f.fail == act {
		return syscall.EIO
	}
	return nil
}

func (f *heldFile) Info() (fsx.Stat, error) {
	f.looks++
	if f.fail == fmt.Sprintf("look %d", f.looks) {
		return fsx.Stat{}, syscall.EIO
	}
	return fsx.Stat{Uid: 7, Gid: 8, Size: int64(f.looks)}, nil
}

func (f *heldFile) SetOwner(uid, gid uint32) error { return f.do(fmt.Sprintf("owner %d %d", uid, gid)) }
func (f *heldFile) SetMode(mode uint32) error      { return f.do(fmt.Sprintf("mode %o", mode)) }
func (f *heldFile) Truncate(size int64) error      { return f.do(fmt.Sprintf("size %d", size)) }
func (f *heldFile) SetTimes(atime, mtime fsx.Time) error {
	return f.do(fmt.Sprintf("times %v %v", atime == fsx.OmitTime, mtime == fsx.OmitTime))
}

func TestSetOpenFileAttrs(t *testing.T) {
	uid, gid, mode, size, at := uint32(1), uint32(2), uint32(0o640), int64(3), fsx.Time{Sec: 4}
	for _, tc := range []struct {
		name string
		a    UserAttrs
		fail string
		did  []string
	}{
		{"nothing", UserAttrs{}, "", nil},
		{"an owner", UserAttrs{UID: &uid}, "", []string{"owner 1 8"}},
		{"a group", UserAttrs{GID: &gid}, "", []string{"owner 7 2"}},
		{"everything, the owner first", UserAttrs{UID: &uid, GID: &gid, Mode: &mode, Size: &size, Mtime: &at}, "",
			[]string{"owner 1 2", "mode 640", "size 3", "times true false"}},
		{"an access time", UserAttrs{Atime: &at}, "", []string{"times false true"}},
		{"the first look fails", UserAttrs{Size: &size}, "look 1", nil},
		{"a change fails", UserAttrs{Mode: &mode, Size: &size}, "mode 640", []string{"mode 640"}},
		{"the last look fails", UserAttrs{Size: &size}, "look 2", []string{"size 3"}},
	} {
		f := &heldFile{fail: tc.fail}
		st, err := SetOpenFileAttrs(f, "a", &tc.a)
		if (err != nil) != (tc.fail != "") || tc.fail != "" && !errors.Is(err, ErrDiskLost) && !errors.Is(err, syscall.EIO) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if err == nil && st.Size != 2 {
			t.Errorf("%s: it gives the look %d, want the one after", tc.name, st.Size)
		}
		if !slices.Equal(f.did, tc.did) {
			t.Errorf("%s: %q, want %q", tc.name, f.did, tc.did)
		}
	}
}
