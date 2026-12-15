package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
)

// A folder's job finds a file at its old name: no folder to carry, even one whose inode number the disk's entry there
// records, as a file made in place of the folder may reuse it on a disk that gives no creation time (folderReady;
// specs.md §15.12).
func TestAFolderJobIsNotReadyWithAFileAtItsOldName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	if err := os.RemoveAll(filepath.Join(b.dirs["t2"], "media", "Shows/D")); err != nil {
		t.Fatal(err)
	}
	b.write("t2", "Shows/D", "a file")
	b.exec("UPDATE entries SET file_key = ?, btime_ns = NULL WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)",
		strconv.FormatUint(b.inode("t2", "Shows/D"), 10))
	p := unitPass(t, b, nil)
	handle, err := p.session.Handle(t.Context(), "t2")
	if err != nil || handle == nil {
		t.Fatalf("t2's handle: %v", err)
	}
	at := slices.IndexFunc(b.config.Disks, func(d config.Disk) bool { return d.ID == "t2" })
	ready, _, err := p.folderReady(t.Context(), &b.config.Disks[at], handle,
		&catalog.FolderJob{Src: "t1", Dst: "t2", From: "Shows/D", To: "Shows/E"})
	if err != nil {
		t.Fatal(err)
	}
	if ready {
		t.Error("the job is ready to carry a file as a folder")
	}
}
