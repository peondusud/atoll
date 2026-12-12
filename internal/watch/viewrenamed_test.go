package watch

import "testing"

// A copy gone from a name went where the view's renames on its disk took the inode they renamed from that name: at the
// new name of one from it, or of one from a name such a rename took it to on the way, where the walk found that inode
// at a name no row holds or another file's row holds (the index); never at another inode's file, nor at a name a rename
// of another inode reached, and a chain that comes back to a name it passed ends (specs.md §21.2;
// conformance/models/README.md, flaw 78, the maintainer's remedy of 2026-12-12, "the source too").
func TestACopyGoneFromAViewRenamesOldNameWentWhereItTookItsInode(t *testing.T) {
	saved := &FoundFile{Path: "Films/a.mkv", FileKey: "21"}
	other := &FoundFile{Path: "Films/c.mkv", FileKey: "22"}
	twin := &FoundFile{Path: "Films/d.mkv", FileKey: "21"}
	twin.sameInode = saved
	index := map[string]*FoundFile{"21": twin, "22": other}
	for _, tc := range []struct {
		name    string
		renamed []ViewRename
		from    string
		want    *FoundFile
	}{
		{"no rename of the view", nil, "Films/b.mkv", nil},
		{"a rename from that name", []ViewRename{{From: "Films/b.mkv", To: "Films/a.mkv", FileKey: "21"}}, "Films/b.mkv", saved},
		{"a rename from another name", []ViewRename{{From: "Films/x.mkv", To: "Films/a.mkv", FileKey: "21"}}, "Films/b.mkv", nil},
		{"the new name holds another inode", []ViewRename{{From: "Films/b.mkv", To: "Films/c.mkv", FileKey: "21"}}, "Films/b.mkv", nil},
		{"the inode found at another name", []ViewRename{{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "21"}}, "Films/b.mkv", nil},
		{"a chain of two", []ViewRename{
			{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "21"},
			{From: "Films/e.mkv", To: "Films/a.mkv", FileKey: "21"},
		}, "Films/b.mkv", saved},
		{"a chain back to a name it passed", []ViewRename{
			{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "21"},
			{From: "Films/e.mkv", To: "Films/b.mkv", FileKey: "21"},
		}, "Films/b.mkv", nil},
		{"the second of two renames from that name", []ViewRename{
			{From: "Films/b.mkv", To: "Films/e.mkv", FileKey: "22"},
			{From: "Films/b.mkv", To: "Films/c.mkv", FileKey: "22"},
		}, "Films/b.mkv", other},
	} {
		c := &compared{viewRenamed: renamedFrom(tc.renamed)}
		if got := c.viaView(index, tc.from); got != tc.want {
			t.Errorf("%s: went to %+v, want %+v", tc.name, got, tc.want)
		}
	}
	if renamedFrom(nil) != nil {
		t.Errorf("no rename of the view gives a map")
	}
}
