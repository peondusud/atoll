package writer

import (
	"errors"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/names"
)

// A folder's rename through the view is refused when the longest path its disk holds below it would no longer fit in
// its branch, past names.MaxBranchPathBytes with the mount and the root; one that fits to the byte goes through
// (refusedBy; specs.md §15.8, §21.2).
func TestAFolderRenameMustKeepTheLongestPathBelowItInItsBranch(t *testing.T) {
	const name = 100
	for _, extra := range []int{0, 1} {
		b := newBench(t, "ext4")
		if len(b.mount["t1"]) != len(b.mount["t2"]) {
			t.Fatalf("mounts of different lengths: %q, %q", b.mount["t1"], b.mount["t2"])
		}
		// The longest path below Films, in the catalog of both disks, is such that Films renamed to a name of name
		// bytes reaches the limit exactly: mount, "/", media, "/", then the path with that name for Films. Its folders
		// take the bytes left, each with its slash, at most 200 bytes each.
		longest := names.MaxBranchPathBytes - len(b.mount["t1"]) - 1 - len("media") - 1 - name + len("Films")
		left := longest - len("Films/") - len("f.mkv")
		k := (left + 200) / 201
		var parts []string
		for i := range k {
			n := left/k - 1
			if i < left%k {
				n++
			}
			parts = append(parts, strings.Repeat("d", n))
		}
		deep := "Films/" + strings.Join(parts, "/") + "/f.mkv"
		if len(deep) != longest {
			t.Fatalf("the deep path has %d bytes, want %d", len(deep), longest)
		}
		b.exec(`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (2, CAST(? AS BLOB), 7, 9, 1, 'deferred', 'ok', 0, 0)`, deep)
		b.exec(`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink)
			VALUES (2, 't1', 7, 9, 'user', 0, 100, 'ok', 420, 0, 0, 1), (2, 't2', 7, 9, 'user', 0, 100, 'ok', 420, 0, 0, 1)`)
		to := strings.Repeat("n", name+extra)
		err := b.w.Rename(t.Context(), "Films", to, false, root)
		switch {
		case extra == 0 && err != nil:
			t.Errorf("a rename that fits to the byte: %v", err)
		case extra == 1 && !errors.Is(err, ErrRefused):
			t.Errorf("a rename one byte past the branch's limit: %v, want %v", err, ErrRefused)
		}
	}
}
