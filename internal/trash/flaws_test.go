//go:build flaws

package trash

import (
	"os"
	"path/filepath"
	"testing"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 91 of conformance/models/README.md, found by TLC on 2026-12-15 in RebuildPutBack: a backup of the catalog, put
// back after a rebuild whose catalog gave an operation an id the backup gave too, takes that operation's part in tmp/
// for its own. The backup journaled operation 2, a copy to t2, done; the rebuilt catalog's ids start past the names
// the disks hold, and its operation 2 is a swap through tmp/ on t2, which leaves the user's file there, at 2.part,
// while neither of its names is free; the user puts the backup back. The first command that opens t2 reads 2.part as
// the part of the backup's operation 2, ended, and removes it (catalog.PartStates names a part by its operation's id
// alone): the user's file is gone.
func TestFlaw91ABackupPutBackRemovesAPartOfACatalogMadeSince(t *testing.T) {
	b := newBench(t)
	if _, err := b.db.ExecContext(t.Context(), `INSERT INTO ops(id, disk_id, kind, path, path2, started_ns, state)
		VALUES (2, 't2', 'create', CAST('a' AS BLOB), CAST('2.part' AS BLOB), 1, 'done')`); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(b.dirs["t2"], "Atoll", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "2.part"), []byte("the user's file a swap left"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := b.opened()
	if h, err := s.Handle(t.Context(), "t2"); h == nil || err != nil {
		t.Fatalf("t2: %v, %v", h, err)
	}
	if got, err := os.ReadFile(filepath.Join(tmp, "2.part")); err != nil || string(got) != "the user's file a swap left" {
		t.Errorf("2.part: %q, %v", got, err)
	}
}
