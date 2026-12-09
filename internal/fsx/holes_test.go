package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

// NextData says where a file's data goes on past a hole, as lseek's SEEK_DATA does, off itself in its data, and NoData
// in a hole at its end or past its end: what the copy pipeline keeps a source's holes by (specs.md §14).
func TestNextDataFindsTheDataPastAHole(t *testing.T) {
	const block, gap = 4096, 1 << 20
	top := t.TempDir()
	f, err := os.Create(filepath.Join(top, "f"))
	if err != nil {
		t.Fatal(err)
	}
	// A block of data, a hole, a block of data, a hole to the end.
	data := make([]byte, block)
	for i := range data {
		data[i] = 'x'
	}
	if _, err := f.WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(data, block+gap); err != nil {
		t.Fatal(err)
	}
	size := int64(2*block + 2*gap)
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	dir, err := OpenDir(top)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	file, err := dir.OpenFile("f")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if next, err := file.NextData(block); err == nil && next == block {
		t.Skip("the test's filesystem keeps no hole")
	}
	for _, c := range []struct{ off, want int64 }{
		{0, 0},
		{block - 1, block - 1},
		{block, block + gap},
		{block + gap/2, block + gap},
		{block + gap + 10, block + gap + 10},
		{2*block + gap, NoData},
		{size - 1, NoData},
		{size, NoData},
		{size + block, NoData},
	} {
		if next, err := file.NextData(c.off); err != nil || next != c.want {
			t.Errorf("NextData(%d) = %d, %v, want %d", c.off, next, err, c.want)
		}
	}
	// It reads on as before, from where it reads at: it moves no offset ReadAt reads from.
	buf := make([]byte, 3)
	if n, err := file.ReadAt(buf, block+gap); err != nil || n != 3 || string(buf) != "xxx" {
		t.Errorf("read %q, %v", buf[:n], err)
	}
}
