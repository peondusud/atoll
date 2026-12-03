package jobs

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/trash"
)

// A copy found corrupt that is no longer by its turn, as one set right meanwhile, gives no item, and nothing is read or
// written of it: the run goes on with the others (specs.md §16.1).
func TestACopyNoLongerCorruptByItsTurnGivesNoItem(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2")
	data := film()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", string(data))
		b.write(id, "b.mkv", string(data))
	}
	b.scan(true)
	b.now += int64(month)
	b.rotChunks("t2", "a.mkv", data, 1)
	rotten := b.rotChunks("t2", "b.mkv", data, 1)
	b.scrub(ScrubOptions{Apply: true})
	if got := b.count("SELECT count(*) FROM copies WHERE state = 'corrupt'"); got != 2 {
		t.Fatalf("%d corrupt copies", got)
	}
	armed := true
	b.at["chunks-saved"] = func() {
		if armed {
			armed = false
			b.exec("UPDATE copies SET state = 'ok' WHERE disk_id = 't2' AND file_id = (SELECT id FROM files WHERE lpath = CAST('b.mkv' AS BLOB))")
		}
	}
	out := b.repair(RepairOptions{Apply: true})
	if armed {
		t.Fatal("the repair of a.mkv saved no chunk")
	}
	if len(out.Items) != 1 || out.Items[0].Path != "a.mkv" || out.Items[0].Outcome != trash.OutcomeRepaired {
		t.Fatalf("%+v", out)
	}
	if b.read("t2", "a.mkv") != string(data) {
		t.Error("a.mkv not repaired")
	}
	if b.read("t2", "b.mkv") != string(rotten) {
		t.Error("b.mkv, set right meanwhile, was written")
	}
}

// A corrupt copy put right by hand keeps when its copy was first seen, written back in place; replaced by another file,
// as a program that writes a new file and renames it over the old one does, its copy is first seen at that repair, as
// after a change of metadata. Either way its row keeps the creation time the look found (specs.md §15.4, §16.1).
func TestACopyPutRightByHandIsFirstSeenAgainOnlyWhenReplaced(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		b, data, _ := foundCorrupt(t, "")
		const row = "FROM copies WHERE disk_id = 't2'"
		before := b.count("SELECT first_seen_ns " + row)
		hadBtime := b.count("SELECT btime_ns IS NOT NULL "+row) == 1
		if replaced {
			at := filepath.Join(b.dirs["t2"], "media", "a.mkv")
			if err := os.WriteFile(at+".new", data, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(at+".new", at); err != nil {
				t.Fatal(err)
			}
		} else {
			b.changeAgain("t2", "a.mkv", string(data))
		}
		out := b.repair(RepairOptions{Apply: true})
		if len(out.Items) != 1 || out.Items[0].Outcome != OutcomeVerified {
			t.Fatalf("replaced %v: %+v", replaced, out)
		}
		want := before
		if replaced {
			want = int(b.now)
		}
		if got := b.count("SELECT first_seen_ns " + row); got != want {
			t.Errorf("replaced %v: first seen at %d, want %d", replaced, got, want)
		}
		if got := b.count("SELECT btime_ns IS NOT NULL " + row); hadBtime && got != 1 {
			t.Errorf("replaced %v: the creation time the look found is not recorded", replaced)
		}
	}
}

// A corrupt copy that shrinks under the read of its repair is a change, left to the next run: no chunk of it is taken
// for unreadable, and it is not tried again in the run, though another copy of its file was put right by hand and
// verified in it, as only a copy that had no healthy copy is (specs.md §16.1).
func TestACorruptCopyThatShrinksUnderItsRepairIsAChange(t *testing.T) {
	b, data := repairBench(t, "[defaults]\nsettle = \"0s\"\n")
	b.rotChunks("t1", "a.mkv", data, 0)
	b.rotChunks("t2", "a.mkv", data, 1)
	b.scrub(ScrubOptions{Apply: true})
	if got := b.count("SELECT count(*) FROM copies WHERE state = 'corrupt'"); got != 2 {
		t.Fatalf("%d corrupt copies", got)
	}
	b.changeAgain("t1", "a.mkv", string(data))
	armed := true
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if armed && call == "read" && name == "a.mkv" {
			armed = false
			if err := os.Truncate(filepath.Join(b.dirs["t2"], "media", "a.mkv"), 1000); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	// Past the settle of anything written to the disks now: a copy that changed is a conflict once it is read.
	b.now = time.Now().UnixNano() + int64(time.Hour)
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	out := b.repair(RepairOptions{Apply: true})
	slog.SetDefault(old)
	if armed {
		t.Fatal("the copy on t2 was not read")
	}
	if len(out.Items) != 2 || out.Items[0].Disk != "t1" || out.Items[0].Outcome != OutcomeVerified ||
		out.Items[1].Disk != "t2" || out.Items[1].Outcome != trash.OutcomeChanged {
		t.Fatalf("%+v", out)
	}
	if strings.Contains(logged.String(), "cannot be read") {
		t.Errorf("a chunk taken for unreadable:\n%s", logged.String())
	}
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "corrupt" {
		t.Errorf("the copy on t2 is %s", got)
	}
}

// Only a copy ok is a healthy copy: one whose row says another state, surplus here, is never read for a repair, even
// holding what the file's hashes say (specs.md §16).
func TestOnlyACopyOkIsAHealthyCopy(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2", "t3")
	data := film()
	for _, id := range []string{"t2", "t3"} {
		b.write(id, "a.mkv", string(data))
	}
	b.scan(true)
	b.now += int64(month)
	rotten := b.rotChunks("t2", "a.mkv", data, 1)
	b.scrub(ScrubOptions{Apply: true})
	b.exec("UPDATE copies SET state = 'surplus' WHERE disk_id = 't3'")
	out := b.repair(RepairOptions{Apply: true})
	if len(out.Items) != 1 || out.Items[0].Outcome != OutcomeNoHealthyCopy {
		t.Fatalf("%+v", out)
	}
	if b.read("t2", "a.mkv") != string(rotten) {
		t.Error("the corrupt copy was written")
	}
	if n := b.count("SELECT count(*) FROM ops"); n != 0 {
		t.Errorf("%d operations journaled", n)
	}
}
