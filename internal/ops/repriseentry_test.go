package ops

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// The reprise of a restore or of a purge left planned knows the entry's file by its size and modification time too
// (migration 0031; specs.md §17.2): one written since, of the same inode, whether the restore's move had moved it to its
// path or it is still in the trash, is no longer the entry. The operation is undone with a warning, an op-undone event,
// and the file stays where it is: a restore never finishes on it, and a purge never removes it.
func TestTheRepriseKnowsAnEntryWrittenSince(t *testing.T) {
	const trashed = "Atoll/trash/2026-01-01/1/Films/a"
	for _, tc := range []struct {
		name  string
		kind  string
		moved bool
	}{
		{"a restore, its move not made", catalog.OpRestore, false},
		{"a restore, its move made", catalog.OpRestore, true},
		{"a purge", catalog.OpUnlink, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
			entry := p.trashedWithTime("Films/a")
			op, err := catalog.BeginFromTrash(t.Context(), p.db, tc.kind, &entry, repriseNow)
			if err != nil {
				t.Fatal(err)
			}
			at := trashed
			if tc.moved {
				if err := os.Rename(filepath.Join(p.mount, filepath.FromSlash(trashed)), filepath.Join(p.mount, "media", "Films", "a")); err != nil {
					t.Fatal(err)
				}
				at = "media/Films/a"
			}
			f, err := os.OpenFile(filepath.Join(p.mount, filepath.FromSlash(at)), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString(", longer"); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := p.recover(); err != nil {
				t.Fatal(err)
			}
			if got := p.count(fmt.Sprintf("SELECT count(*) FROM ops WHERE id = %d AND state = 'undone'", op.ID)); got != 1 {
				t.Errorf("the operation is not undone")
			}
			if got := p.count("SELECT count(*) FROM events WHERE kind = 'op-undone' AND level = 'warning'"); got != 1 {
				t.Errorf("%d op-undone warnings, want one", got)
			}
			if !holding(p.mount, at, "film, longer") {
				t.Errorf("the file written since is not where it was, as it was")
			}
		})
	}
}
