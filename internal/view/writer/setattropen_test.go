package writer

import (
	"errors"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
)

func TestSetattrOpenChangesTheFileHeldOpenAlone(t *testing.T) {
	b := newBench(t, "ext4")
	b.create("Films/n.mkv", "the first text")
	f, err := b.w.Open(t.Context(), "Films/n.mkv", b.lookup("Films/n.mkv"), root)
	if err != nil {
		t.Fatal(err)
	}
	b.create("Films/n.tmp", "another file")
	if err := b.w.Rename(t.Context(), "Films/n.tmp", "Films/n.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	disk := b.lookup("Films/n.mkv").Disk

	got, err := b.w.SetattrOpen(f, &ops.UserAttrs{Size: ptr(int64(9)), Mode: ptr(uint32(0o600)), Mtime: &fsx.Time{Sec: 1500000000}}, Asked{Caller: root, Open: true})
	if err != nil || got.Size != 9 || got.Mode != 0o600 || got.MtimeNS != 1500000000*1e9 {
		t.Errorf("through the open file: %+v, %v", got, err)
	}
	if text := b.on(disk, "Films/n.mkv"); text != "another file" {
		t.Errorf("the file at its name holds %q", text)
	}

	other := Caller{Owner: Owner{UID: 1234, GID: 1234}}
	for name, tc := range map[string]struct {
		a    *ops.UserAttrs
		how  Asked
		want error
	}{
		"a size, through a file open to write": {&ops.UserAttrs{Size: ptr(int64(4))}, Asked{Caller: other, Open: true}, nil},
		"a size, with nothing open":            {&ops.UserAttrs{Size: ptr(int64(4))}, Asked{Caller: other}, syscall.EACCES},
		"a mode, by another account":           {&ops.UserAttrs{Mode: ptr(uint32(0o777))}, Asked{Caller: other}, syscall.EPERM},
		"an owner, by another account":         {&ops.UserAttrs{UID: ptr(uint32(1234))}, Asked{Caller: other}, syscall.EPERM},
		"times, by another account":            {&ops.UserAttrs{Mtime: &fsx.Time{Sec: 1}}, Asked{Caller: other}, syscall.EPERM},
	} {
		if _, err := b.w.SetattrOpen(f, tc.a, tc.how); !errors.Is(err, tc.want) && (tc.want != nil || err != nil) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if st, err := f.Info(); err != nil || st.Size != 4 || st.Mode != 0o600 {
		t.Errorf("the open file in the end: %+v, %v", st, err)
	}

	f.letGo(f.OnDisk())
	if _, err := b.w.SetattrOpen(f, &ops.UserAttrs{Size: ptr(int64(1))}, Asked{Caller: root, Open: true}); !errors.Is(err, ErrLetGo) {
		t.Errorf("on a disk lost: %v, want ErrLetGo", err)
	}
	_ = f.Close()
}
