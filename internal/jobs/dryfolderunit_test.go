package jobs

import (
	"testing"
)

// What a dry run says it renames once a user renamed Other/D to Other/E on t1 and on t2 (the dry run's folder jobs;
// specs.md §15.12): t3's folder, once, though the moves of two disks ask it, as a real pass renames it once.
func TestADryRunRenamesAFolderTwoDisksMovedOnce(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "Other/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Other/D", "Other/E")
	b.rename("t2", "Other/D", "Other/E")
	var folders []Operation
	for _, op := range b.dryPass().Operations {
		if op.Kind == KindFolder {
			folders = append(folders, op)
		}
	}
	if len(folders) != 1 || folders[0].Disk != "t3" || folders[0].Path != "Other/D" || folders[0].To != "Other/E" {
		t.Errorf("the dry run renames %+v", folders)
	}
}
